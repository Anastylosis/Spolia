package filester

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	neturl "net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/Anastylosis/Spolia/site"
)

const (
	defaultBaseURL = "https://filester.me"
	defaultCDNURL  = "https://cn1.filester.me"
	userAgent      = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"
)

var albumPattern = regexp.MustCompile(`(?:https?://)?(?:www\.)?(filester\.(?:me|si))/f/([a-zA-Z0-9_-]+)`)

func init() { site.Register(&Filester{}) }

type Filester struct {
	HTTPClient *http.Client
	BaseURL    string
	CDNURL     string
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
	slug := m[2]
	baseURL := f.baseURLForHost(host)

	album := &site.Album{ID: slug}

	for page := 1; ; page++ {
		pageURL := fmt.Sprintf("%s/f/%s?page=%d", baseURL, slug, page)
		title, files, hasNext, err := f.parsePage(ctx, pageURL, baseURL, page)
		if err != nil {
			return nil, err
		}

		if page == 1 {
			album.Name = title
			if len(files) == 0 {
				return nil, fmt.Errorf("filester: %w: album %s", site.ErrNotFound, slug)
			}
		}

		album.Files = append(album.Files, files...)
		if !hasNext {
			break
		}
	}

	return album, nil
}

func (f *Filester) parsePage(ctx context.Context, pageURL string, baseURL string, page int) (string, []site.File, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return "", nil, false, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Referer", baseURL+"/")

	resp, err := f.httpClient().Do(req)
	if err != nil {
		return "", nil, false, err
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return "", nil, false, fmt.Errorf("filester: %w: %s", site.ErrNotFound, pageURL)
	case http.StatusTooManyRequests:
		return "", nil, false, fmt.Errorf("filester: %w", site.ErrRateLimited)
	default:
		if resp.StatusCode >= 400 {
			return "", nil, false, fmt.Errorf("filester: unexpected status %d", resp.StatusCode)
		}
	}

	doc, err := goquery.NewDocumentFromReader(resp.Body)
	if err != nil {
		return "", nil, false, fmt.Errorf("filester: parse HTML: %w", err)
	}

	title := extractTitle(doc)
	files, hasNext := extractFiles(doc, page)
	for i := range files {
		files[i].URL = baseURL + "/d/" + files[i].ID
	}
	return title, files, hasNext, nil
}

// extractTitle reads the folder name. The 2026 redesign dropped the
// .folder-title class, so a plain h1 and then <title> are fallbacks.
func extractTitle(doc *goquery.Document) string {
	for _, sel := range []string{".folder-title", "h1"} {
		if t := strings.TrimSpace(doc.Find(sel).First().Text()); t != "" {
			return t
		}
	}
	t := strings.TrimSpace(doc.Find("title").First().Text())
	if i := strings.LastIndex(t, " | filester"); i > 0 {
		t = t[:i]
	}
	return strings.TrimSpace(t)
}

var slugPattern = regexp.MustCompile(`/d/([a-zA-Z0-9_-]+)`)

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

func (f *Filester) DownloadRequest(ctx context.Context, file site.File) (*site.DownloadRequest, error) {
	body, err := json.Marshal(map[string]string{"file_slug": file.ID})
	if err != nil {
		return nil, err
	}

	apiURL := f.baseURL() + "/v2/api/public/download"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Referer", f.baseURL()+"/")

	resp, err := f.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, fmt.Errorf("filester: %w", site.ErrRateLimited)
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("filester: %w: %s", site.ErrNotFound, file.ID)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("filester: download API returned %d for %s", resp.StatusCode, file.ID)
	}

	var tok struct {
		Success bool   `json:"success"`
		File    string `json:"file"`
		Token   string `json:"token"`
		Server  string `json:"server"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tok); err != nil {
		return nil, fmt.Errorf("filester: decode download response: %w", err)
	}
	if !tok.Success || tok.File == "" || tok.Token == "" {
		return nil, fmt.Errorf("filester: failed to get download URL for %s", file.ID)
	}

	server := strings.TrimRight(tok.Server, "/")
	if server == "" {
		server = f.cdnURL()
	}

	return &site.DownloadRequest{
		URL: server + "/v2/" + neturl.PathEscape(tok.File) + "?token=" + neturl.QueryEscape(tok.Token) + "&download=true",
		Headers: http.Header{
			"User-Agent": {userAgent},
			"Referer":    {f.baseURL() + "/"},
		},
	}, nil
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

func (f *Filester) baseURL() string {
	if f.BaseURL != "" {
		return f.BaseURL
	}
	return defaultBaseURL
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
