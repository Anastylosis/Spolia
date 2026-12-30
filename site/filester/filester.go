package filester

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	neturl "net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/Anastylosis/Spolia/site"
)

const (
	defaultBaseURL = "https://filester.me"
	defaultCDNURL  = "https://cn1.filester.me"
	maxFolders     = 10000
	maxPages       = 1000
	userAgent      = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"
)

// hosts serve the same files; the first is the main one.
var hosts = []string{"filester.me", "filester.sh", "filester.si", "filester.gg"}

// hostWait is how long one host may take to hand out a download link before
// the next is asked.
var hostWait = 20 * time.Second

// albumPattern matches a folder (/f/) or a single file (/d/) on any of
// filester's domains.
var albumPattern = regexp.MustCompile(`^(?:(?i:https?)://)?(?:www\.)?(filester\.(?:me|sh|si|gg))/([fd])/([a-zA-Z0-9_-]+)`)

func init() { site.Register(&Filester{}) }

type Filester struct {
	HTTPClient *http.Client
	BaseURL    string
	CDNURL     string
	delay      time.Duration

	mu sync.Mutex
	// answered is the host that last handed out a link, so that a dead one is
	// not waited for with every file.
	answered string
}

func (f *Filester) Name() string { return "filester" }

func (f *Filester) Match(url string) bool {
	return albumPattern.MatchString(url)
}

func (f *Filester) Resolve(ctx context.Context, url string, _ site.Options) (*site.Album, error) {
	m := albumPattern.FindStringSubmatch(url)
	if m == nil {
		return nil, fmt.Errorf("filester: %w: %s", site.ErrNotFound, url)
	}
	host := m[1]
	kind := m[2]
	slug := m[3]
	baseURL := f.baseURLForHost(host)

	if kind == "d" {
		return f.resolveFile(ctx, baseURL, slug)
	}

	return f.resolveFolder(ctx, baseURL, slug)
}

type folder struct{ slug, name, path string }

// resolveFolder reads a folder and everything below it.
func (f *Filester) resolveFolder(ctx context.Context, baseURL, root string) (*site.Album, error) {
	album := &site.Album{ID: root}
	queue := []folder{{slug: root}}
	queued := map[string]bool{root: true}
	seen := map[string]bool{}
	for i := 0; i < len(queue); i++ {
		if i >= maxFolders {
			return nil, fmt.Errorf("filester: more than %d folders in %s", maxFolders, root)
		}
		at := queue[i]
		for page := 1; ; page++ {
			if page > maxPages {
				return nil, fmt.Errorf("filester: %w: more than %d pages in folder %s", site.ErrSiteChanged, maxPages, at.slug)
			}
			if i > 0 || page > 1 {
				if err := f.wait(ctx); err != nil {
					return nil, err
				}
			}
			doc, err := f.fetchDoc(ctx, fmt.Sprintf("%s/f/%s?page=%d", baseURL, at.slug, page), baseURL)
			if err != nil {
				return nil, err
			}
			if i == 0 && page == 1 {
				album.Name = extractTitle(doc)
			}
			files, hasNext := extractFiles(doc, page)
			for _, file := range files {
				if seen[file.ID] {
					continue
				}
				seen[file.ID] = true
				file.URL = baseURL + "/d/" + file.ID
				file.Folder = at.path
				album.Files = append(album.Files, file)
			}
			for _, sub := range extractFolders(doc) {
				if queued[sub.slug] {
					continue
				}
				queued[sub.slug] = true
				sub.path = path.Join(at.path, sub.name)
				queue = append(queue, sub)
			}
			if !hasNext {
				break
			}
		}
	}
	if len(album.Files) == 0 {
		return nil, fmt.Errorf("filester: %w: no files in folder %s", site.ErrNotFound, root)
	}
	return album, nil
}

func (f *Filester) wait(ctx context.Context) error {
	d := f.delay
	if d == 0 {
		d = 500 * time.Millisecond
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// resolveFile makes a one-file album from a /d/ link. The file page gives
// the name; when it has none the slug stands in, since the download API
// needs only the slug.
func (f *Filester) resolveFile(ctx context.Context, baseURL, slug string) (*site.Album, error) {
	pageURL := baseURL + "/d/" + slug
	doc, err := f.fetchDoc(ctx, pageURL, baseURL)
	if err != nil {
		return nil, err
	}
	name := extractFileName(doc)
	if name == "" {
		name = slug
	}
	return &site.Album{
		ID:   slug,
		Name: name,
		Files: []site.File{{
			ID:   slug,
			Name: name,
			Size: -1,
			URL:  pageURL,
		}},
	}, nil
}

// extractFileName reads a file page's name from og:title, then h1, then
// <title>.
func extractFileName(doc *goquery.Document) string {
	if t, ok := doc.Find(`meta[property="og:title"]`).First().Attr("content"); ok {
		if t = trimSiteSuffix(t); t != "" {
			return t
		}
	}
	if t := strings.TrimSpace(doc.Find("h1").First().Text()); t != "" {
		return t
	}
	return trimSiteSuffix(doc.Find("title").First().Text())
}

func trimSiteSuffix(t string) string {
	t = strings.TrimSpace(t)
	lower := strings.ToLower(t)
	for _, sep := range []string{" | filester", " - filester"} {
		if i := strings.LastIndex(lower, sep); i > 0 {
			t = t[:i]
			break
		}
	}
	if strings.EqualFold(t, "filester") {
		return ""
	}
	return strings.TrimSpace(t)
}

func (f *Filester) fetchDoc(ctx context.Context, pageURL, baseURL string) (*goquery.Document, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Referer", baseURL+"/")

	resp, err := f.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, fmt.Errorf("filester: %w: %s", site.ErrNotFound, pageURL)
	case http.StatusTooManyRequests:
		return nil, fmt.Errorf("filester: %w", site.ErrRateLimited)
	default:
		if resp.StatusCode >= 400 {
			return nil, fmt.Errorf("filester: unexpected status %d", resp.StatusCode)
		}
	}

	doc, err := goquery.NewDocumentFromReader(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("filester: parse HTML: %w", err)
	}
	return doc, nil
}

// extractTitle reads the folder name. The 2026 redesign dropped the
// .folder-title class, so a plain h1 and then <title> are fallbacks.
func extractTitle(doc *goquery.Document) string {
	for _, sel := range []string{".folder-title", "h1"} {
		if t := strings.TrimSpace(doc.Find(sel).First().Text()); t != "" {
			return t
		}
	}
	return trimSiteSuffix(doc.Find("title").First().Text())
}

var slugPattern = regexp.MustCompile(`/d/([a-zA-Z0-9_-]+)`)

var folderPattern = regexp.MustCompile(`/f/([a-zA-Z0-9_-]+)`)

// extractFolders reads the subfolder cards. A name is one folder, whatever
// it contains; without a usable one the slug stands in.
func extractFolders(doc *goquery.Document) []folder {
	var subs []folder
	doc.Find("a.subfolder-item[href]").Each(func(_ int, s *goquery.Selection) {
		m := folderPattern.FindStringSubmatch(s.AttrOr("href", ""))
		if m == nil {
			return
		}
		name := strings.TrimSpace(s.Find(".subfolder-name").First().Text())
		name = strings.NewReplacer("/", "_", `\`, "_").Replace(name)
		if name == "" || name == "." || name == ".." {
			name = m[1]
		}
		subs = append(subs, folder{slug: m[1], name: name})
	})
	return subs
}

func extractFiles(doc *goquery.Document, currentPage int) ([]site.File, bool) {
	var files []site.File

	doc.Find(".file-item[data-name]").Each(func(_ int, s *goquery.Selection) {
		name, _ := s.Attr("data-name")
		if name == "" {
			return
		}

		onclick, _ := s.Attr("onclick")
		slug := extractSlug(onclick)
		if slug == "" {
			return
		}

		var size int64 = -1
		if sizeStr, ok := s.Attr("data-size"); ok {
			if n, err := strconv.ParseInt(sizeStr, 10, 64); err == nil {
				size = n
			}
		}

		files = append(files, site.File{
			ID:   slug,
			Name: name,
			Size: size,
		})
	})

	hasNext := false
	doc.Find("a[href]").Each(func(_ int, s *goquery.Selection) {
		href, _ := s.Attr("href")
		page, ok := pageFromHref(href)
		if ok && page > currentPage {
			hasNext = true
		}
	})

	return files, hasNext
}

func pageFromHref(href string) (int, bool) {
	u, err := neturl.Parse(href)
	if err != nil {
		return 0, false
	}
	page := u.Query().Get("page")
	if page == "" {
		return 0, false
	}
	n, err := strconv.Atoi(page)
	if err != nil {
		return 0, false
	}
	return n, true
}

func extractSlug(s string) string {
	m := slugPattern.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	return m[1]
}

// DownloadRequest asks for a link, starting with the host the file was listed
// on. Another is asked only when one does not answer properly: a missing file
// or a rate limit is the same on all of them.
func (f *Filester) DownloadRequest(ctx context.Context, file site.File) (*site.DownloadRequest, error) {
	if f.BaseURL != "" {
		req, _, err := f.requestFrom(ctx, f.BaseURL, file)
		return req, err
	}
	var first error
	for _, host := range f.hostsFor(file) {
		hctx, cancel := context.WithTimeout(ctx, hostWait)
		req, final, err := f.requestFrom(hctx, "https://"+host, file)
		cancel()
		if err == nil {
			f.mu.Lock()
			f.answered = host
			f.mu.Unlock()
			return req, nil
		}
		if final || ctx.Err() != nil {
			return nil, err
		}
		if errors.Is(err, context.DeadlineExceeded) {
			// The engine takes a deadline for the end of the run, but it
			// tries again after a network error.
			err = &neturl.Error{Op: "Post", URL: "https://" + host, Err: fmt.Errorf("no answer within %s", hostWait)}
		}
		if first == nil {
			first = err
		}
	}
	return nil, fmt.Errorf("%w (no other Filester domain worked either)", first)
}

// hostsFor is every host in the order to ask: the one that answered last, the
// file's own, then the rest.
func (f *Filester) hostsFor(file site.File) []string {
	f.mu.Lock()
	order := []string{f.answered}
	f.mu.Unlock()
	if m := albumPattern.FindStringSubmatch(file.URL); m != nil {
		order = append(order, m[1])
	}
	var out []string
	for _, h := range append(order, hosts...) {
		if h != "" && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out
}

// requestFrom asks one host for a link. final says that no other host would
// answer differently.
func (f *Filester) requestFrom(ctx context.Context, baseURL string, file site.File) (dl *site.DownloadRequest, final bool, err error) {
	body, err := json.Marshal(map[string]string{"file_slug": file.ID})
	if err != nil {
		return nil, true, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/v2/api/public/download", bytes.NewReader(body))
	if err != nil {
		return nil, true, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Referer", baseURL+"/")

	resp, err := f.httpClient().Do(req)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusTooManyRequests:
		return nil, true, fmt.Errorf("filester: %w", site.ErrRateLimited)
	case http.StatusNotFound:
		return nil, true, fmt.Errorf("filester: %w: %s", site.ErrNotFound, file.ID)
	default:
		return nil, false, fmt.Errorf("filester: download API returned %d for %s", resp.StatusCode, file.ID)
	}

	var tok struct {
		Success bool   `json:"success"`
		File    string `json:"file"`
		Token   string `json:"token"`
		Server  string `json:"server"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tok); err != nil {
		return nil, false, fmt.Errorf("filester: decode download response: %w", err)
	}
	if !tok.Success || tok.File == "" || tok.Token == "" {
		return nil, true, fmt.Errorf("filester: failed to get download URL for %s", file.ID)
	}

	server := strings.TrimRight(tok.Server, "/")
	if server == "" {
		server = f.cdnURL()
	}

	return &site.DownloadRequest{
		URL: server + "/v2/" + neturl.PathEscape(tok.File) + "?token=" + neturl.QueryEscape(tok.Token) + "&download=true",
		Headers: http.Header{
			"User-Agent": {userAgent},
			"Referer":    {baseURL + "/"},
		},
	}, false, nil
}

func (f *Filester) Limits() site.Limits {
	return site.Limits{Concurrency: 3, ResolveDelay: 5 * time.Second, DownloadDelay: 0}
}

func (f *Filester) httpClient() *http.Client {
	if f.HTTPClient != nil {
		return f.HTTPClient
	}
	return http.DefaultClient
}

func (f *Filester) baseURLForHost(host string) string {
	if f.BaseURL != "" {
		return f.BaseURL
	}
	if host != "" {
		return "https://" + host
	}
	return defaultBaseURL
}

func (f *Filester) cdnURL() string {
	if f.CDNURL != "" {
		return f.CDNURL
	}
	return defaultCDNURL
}
