package bunkr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	stdhtml "html"
	"io"
	"net/http"
	"net/url"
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
	defaultBaseURL   = "https://bunkr.cr"
	defaultBridgeURL = "https://dl.bunkr.cr/api/_001_v2"
	downloadPageURL  = "https://dl.bunkr.cr/file/"
	defaultSignURL   = "https://sign-1sze5u7f.cdn.cr/sign"
	userAgent        = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/125.0.0.0 Safari/537.36"
)

var (
	// Album IDs are short opaque tokens, but file slugs are filenames and carry
	// an extension ("...-iFmghq5S.mp4"), so dots must be allowed here.
	idPattern           = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)
	albumFilesPattern   = regexp.MustCompile(`(?s)window\.albumFiles\s*=\s*(\[.*?\]);`)
	albumFileObjPattern = regexp.MustCompile(`(?s)\{(.*?)\}`)
	// The signer moves now and then; a file's download page names the current one.
	signURLPattern = regexp.MustCompile(`["'](https://[a-z0-9-]+\.cdn\.cr/sign)["']`)
	fileIDPatterns = []*regexp.Regexp{
		regexp.MustCompile(`data-file-id\s*=\s*["']?(\d+)["']?`),
		regexp.MustCompile(`data-id\s*=\s*["']?(\d+)["']?`),
		regexp.MustCompile(`/file/(\d+)`),
	}
)

// hosts serve the same pages; the first is the main one. Others called bunkr.*
// can belong to anybody, so a link's own host is not asked unless it is here.
var hosts = []string{"bunkr.cr", "bunkr.si", "bunkr.ac", "bunkr.fi", "bunkr.sk", "bunkr.ws"}

// hostWait is how long one host may take to serve a page before the next is
// asked.
var hostWait = 20 * time.Second

func init() { site.Register(&Bunkr{}) }

type Bunkr struct {
	HTTPClient *http.Client
	BaseURL    string
	BridgeURL  string
	SignURL    string

	mu     sync.Mutex
	signer string // the signer read from a download page
	host   string // the host that last served a page
}

func (b *Bunkr) Name() string { return "bunkr" }

func (b *Bunkr) Match(rawURL string) bool {
	_, _, err := parseBunkrURL(rawURL)
	return err == nil
}

func (b *Bunkr) Resolve(ctx context.Context, rawURL string, _ site.Options) (*site.Album, error) {
	kind, id, err := parseBunkrURL(rawURL)
	if err != nil {
		return nil, fmt.Errorf("bunkr: %w: %s", site.ErrNotFound, rawURL)
	}

	if kind == "a" {
		return b.resolveAlbum(ctx, id)
	}
	return b.resolveFile(ctx, kind, id)
}

func (b *Bunkr) resolveAlbum(ctx context.Context, id string) (*site.Album, error) {
	doc, err := b.page(ctx, "/a/"+id+"?advanced=1")
	if err != nil {
		return nil, err
	}

	files := extractAlbumFiles(doc)
	if len(files) == 0 {
		return nil, fmt.Errorf("bunkr: %w: no files in album %s", site.ErrNotFound, id)
	}

	album := &site.Album{
		ID:    id,
		Name:  extractAlbumTitle(doc),
		Files: make([]site.File, 0, len(files)),
	}
	for _, f := range files {
		f.file.URL = b.baseURL() + "/f/" + f.slug
		f.file.Ref = f.slug
		album.Files = append(album.Files, f.file)
	}
	return album, nil
}

// page reads a page of the site. Another host is asked only when one does not
// answer properly: a missing page or a rate limit is the same on all of them.
func (b *Bunkr) page(ctx context.Context, path string) (*goquery.Document, error) {
	if b.BaseURL != "" {
		doc, _, err := b.pageFrom(ctx, b.baseURL(), path)
		return doc, err
	}
	b.mu.Lock()
	order := []string{b.host}
	b.mu.Unlock()
	var asked []string
	var first error
	for _, host := range append(order, hosts...) {
		if host == "" || slices.Contains(asked, host) {
			continue
		}
		asked = append(asked, host)
		hctx, cancel := context.WithTimeout(ctx, hostWait)
		doc, final, err := b.pageFrom(hctx, "https://"+host, path)
		cancel()
		if err == nil {
			b.mu.Lock()
			b.host = host
			b.mu.Unlock()
			return doc, nil
		}
		if final || ctx.Err() != nil {
			return nil, err
		}
		if errors.Is(err, context.DeadlineExceeded) {
			// A deadline would look like the end of the run; a network error
			// can be tried again.
			err = &url.Error{Op: "Get", URL: "https://" + host, Err: fmt.Errorf("no answer within %s", hostWait)}
		}
		if first == nil {
			first = err
		}
	}
	return nil, fmt.Errorf("%w (no other Bunkr domain worked either)", first)
}

// pageFrom reads a page from one host. final says that no other host would
// answer differently.
func (b *Bunkr) pageFrom(ctx context.Context, baseURL, path string) (doc *goquery.Document, final bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+path, nil)
	if err != nil {
		return nil, true, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Referer", baseURL+"/")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")

	resp, err := b.httpClient().Do(req)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = resp.Body.Close() }()

	// A domain that was given up can lead anywhere.
	if at := resp.Request.URL.Hostname(); at != req.URL.Hostname() && !slices.Contains(hosts, at) {
		return nil, false, fmt.Errorf("bunkr: %s leads to another site, %s", req.URL.Hostname(), at)
	}
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, true, fmt.Errorf("bunkr: %w: %s", site.ErrNotFound, path)
	case http.StatusTooManyRequests:
		return nil, true, fmt.Errorf("bunkr: %w", site.ErrRateLimited)
	default:
		if resp.StatusCode >= 400 {
			return nil, false, fmt.Errorf("bunkr: unexpected status %d for %s", resp.StatusCode, path)
		}
	}
	doc, err = goquery.NewDocumentFromReader(resp.Body)
	if err != nil {
		return nil, false, fmt.Errorf("bunkr: read page: %w", err)
	}
	return doc, false, nil
}

func (b *Bunkr) resolveFile(ctx context.Context, kind, slug string) (*site.Album, error) {
	pageURL := b.baseURL() + "/" + kind + "/" + slug
	doc, err := b.page(ctx, "/"+kind+"/"+slug)
	if err != nil {
		return nil, err
	}

	html, err := doc.Html()
	if err != nil {
		return nil, fmt.Errorf("bunkr: serialize file HTML: %w", err)
	}
	fileID := extractFileID(html)
	if fileID == "" {
		return nil, fmt.Errorf("bunkr: %w: missing file id on %s", site.ErrSiteChanged, pageURL)
	}

	name := extractFileTitle(doc)
	if name == "" {
		name = slug
	}

	return &site.Album{
		ID: slug,
		Files: []site.File{{
			ID:   fileID,
			Name: name,
			Size: -1,
			URL:  pageURL,
			Ref:  slug,
		}},
	}, nil
}

type albumFile struct {
	file site.File
	slug string
}

func extractAlbumFiles(doc *goquery.Document) []albumFile {
	html, err := doc.Html()
	if err != nil {
		return nil
	}

	m := albumFilesPattern.FindStringSubmatch(html)
	if m == nil {
		return nil
	}

	var files []albumFile
	for _, obj := range albumFileObjPattern.FindAllStringSubmatch(m[1], -1) {
		if len(obj) < 2 {
			continue
		}
		body := obj[1]
		id := extractNumberField(body, "id")
		slug := extractStringField(body, "slug")
		if id == "" || slug == "" {
			continue
		}

		name := extractStringField(body, "original")
		if name == "" {
			name = extractStringField(body, "name")
		}
		if name == "" {
			name = slug
		}

		var size int64 = -1
		if sizeStr := extractNumberField(body, "size"); sizeStr != "" {
			if n, err := strconv.ParseInt(sizeStr, 10, 64); err == nil {
				size = n
			}
		}

		files = append(files, albumFile{
			file: site.File{
				ID:   id,
				Name: name,
				Size: size,
			},
			slug: slug,
		})
	}

	return files
}

func extractAlbumTitle(doc *goquery.Document) string {
	// Bunkr encodes titles twice ("Tom&amp;#39;s"), so one decode by the
	// parser still leaves an entity behind; it would end up in the folder name.
	if title := strings.TrimSpace(doc.Find(".sm\\:text-lg h1").First().Text()); title != "" {
		return stdhtml.UnescapeString(title)
	}
	if title := strings.TrimSpace(doc.Find("h1").First().Text()); title != "" {
		return stdhtml.UnescapeString(title)
	}

	title := strings.TrimSpace(doc.Find("title").First().Text())
	title = strings.TrimSuffix(title, " | Bunkr")
	return stdhtml.UnescapeString(strings.TrimSpace(title))
}

func extractFileTitle(doc *goquery.Document) string {
	if title := strings.TrimSpace(doc.Find("h1").First().Text()); title != "" {
		return title
	}

	title := strings.TrimSpace(doc.Find("title").First().Text())
	title = strings.TrimPrefix(title, "Download ")
	title = strings.TrimSuffix(title, " | Bunkr")
	return strings.TrimSpace(title)
}

func extractFileID(html string) string {
	for _, pattern := range fileIDPatterns {
		if m := pattern.FindStringSubmatch(html); m != nil {
			return m[1]
		}
	}
	return ""
}

func extractStringField(body, key string) string {
	pattern := regexp.MustCompile(`(?s)\b` + regexp.QuoteMeta(key) + `\s*:\s*("(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*')`)
	m := pattern.FindStringSubmatch(body)
	if m == nil {
		return ""
	}

	raw := m[1]
	if strings.HasPrefix(raw, "'") {
		raw = `"` + strings.ReplaceAll(strings.Trim(raw, "'"), `"`, `\"`) + `"`
	}
	v, err := strconv.Unquote(raw)
	if err != nil {
		return strings.Trim(raw, `"'`)
	}
	return v
}

func extractNumberField(body, key string) string {
	pattern := regexp.MustCompile(`\b` + regexp.QuoteMeta(key) + `\s*:\s*(\d+)`)
	m := pattern.FindStringSubmatch(body)
	if m == nil {
		return ""
	}
	return m[1]
}

func (b *Bunkr) DownloadRequest(ctx context.Context, file site.File) (*site.DownloadRequest, error) {
	bridge, err := b.bridge(ctx, file.ID)
	if err != nil {
		return nil, err
	}

	rawURL, err := bridge.mediaURL()
	if err != nil {
		return nil, fmt.Errorf("bunkr: bad bridge response for %s: %w", file.ID, err)
	}

	name := bridge.Original
	if name == "" {
		name = file.Name
	}
	if name != "" {
		q := rawURL.Query()
		q.Set("n", name)
		rawURL.RawQuery = q.Encode()
	}

	signedURL, err := b.signFile(ctx, rawURL, file.ID)
	if err != nil {
		return nil, err
	}

	referer := b.baseURL() + "/"
	if file.Ref != "" {
		referer = b.baseURL() + "/f/" + file.Ref
	}

	return &site.DownloadRequest{
		URL: signedURL,
		Headers: http.Header{
			"User-Agent": {userAgent},
			"Referer":    {referer},
		},
	}, nil
}

func (b *Bunkr) bridge(ctx context.Context, id string) (*bridgeResponse, error) {
	body, err := json.Marshal(map[string]string{"id": id})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.bridgeURL(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Origin", "https://dl.bunkr.cr")
	req.Header.Set("Referer", downloadPageURL+id)

	resp, err := b.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, fmt.Errorf("bunkr: %w: file %s", site.ErrNotFound, id)
	case http.StatusTooManyRequests:
		return nil, fmt.Errorf("bunkr: %w", site.ErrRateLimited)
	default:
		if resp.StatusCode >= 400 {
			return nil, fmt.Errorf("bunkr: bridge API returned %d for %s", resp.StatusCode, id)
		}
	}

	var result bridgeResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("bunkr: decode bridge response: %w", err)
	}
	if result.MediaFiles == "" || result.Path == "" {
		return nil, fmt.Errorf("bunkr: bridge API failed for %s: missing media URL", id)
	}
	return &result, nil
}

type bridgeResponse struct {
	MediaFiles string `json:"mediafiles"`
	Path       string `json:"path"`
	Original   string `json:"original"`
}

func (r *bridgeResponse) mediaURL() (*url.URL, error) {
	base := strings.TrimRight(r.MediaFiles, "/")
	path := "/" + strings.TrimLeft(r.Path, "/")
	return url.Parse(base + path)
}

// signFile signs a link. When the signer does not, it may have moved, so the
// file's download page is asked for the current one.
func (b *Bunkr) signFile(ctx context.Context, mediaURL *url.URL, id string) (string, error) {
	at := b.signURL()
	signed, err := b.sign(ctx, at, mediaURL)
	if err == nil || b.SignURL != "" || errors.Is(err, site.ErrRateLimited) || ctx.Err() != nil {
		return signed, err
	}
	now, findErr := b.findSigner(ctx, id)
	if findErr != nil {
		return "", fmt.Errorf("%w (and looking for a new signer: %w)", err, findErr)
	}
	if now == at {
		return "", err
	}
	if signed, err = b.sign(ctx, now, mediaURL); err != nil {
		return "", err
	}
	b.mu.Lock()
	b.signer = now
	b.mu.Unlock()
	return signed, nil
}

func (b *Bunkr) findSigner(ctx context.Context, id string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadPageURL+id, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Referer", b.baseURL()+"/")
	resp, err := b.httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the download page returned %d", resp.StatusCode)
	}
	page, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", err
	}
	m := signURLPattern.FindSubmatch(page)
	if m == nil {
		return "", errors.New("the download page names none")
	}
	return string(m[1]), nil
}

func (b *Bunkr) sign(ctx context.Context, signer string, mediaURL *url.URL) (string, error) {
	signURL, err := url.Parse(signer)
	if err != nil {
		return "", err
	}
	q := signURL.Query()
	q.Set("path", mediaURL.Path) // decoded, as the site's own page sends it
	signURL.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, signURL.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Referer", b.baseURL()+"/")

	resp, err := b.httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusTooManyRequests:
		return "", fmt.Errorf("bunkr: %w", site.ErrRateLimited)
	default:
		if resp.StatusCode >= 400 {
			return "", fmt.Errorf("bunkr: signer returned %d for %s", resp.StatusCode, mediaURL.Path)
		}
	}

	var result signResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("bunkr: decode sign response: %w", err)
	}
	if result.Token == "" || result.Ex == 0 {
		return "", fmt.Errorf("bunkr: signer failed for %s", mediaURL.Path)
	}

	q = mediaURL.Query()
	q.Set("token", result.Token)
	q.Set("ex", strconv.FormatInt(result.Ex, 10))
	mediaURL.RawQuery = q.Encode()
	return mediaURL.String(), nil
}

type signResponse struct {
	Token string `json:"token"`
	Ex    int64  `json:"ex"`
}

func (b *Bunkr) Limits() site.Limits {
	return site.Limits{Concurrency: 2, ResolveDelay: 5 * time.Second, DownloadDelay: 2 * time.Second}
}

func (b *Bunkr) httpClient() *http.Client {
	if b.HTTPClient != nil {
		return b.HTTPClient
	}
	return http.DefaultClient
}

func (b *Bunkr) baseURL() string {
	if b.BaseURL != "" {
		return strings.TrimRight(b.BaseURL, "/")
	}
	return defaultBaseURL
}

func (b *Bunkr) bridgeURL() string {
	if b.BridgeURL != "" {
		return b.BridgeURL
	}
	return defaultBridgeURL
}

func (b *Bunkr) signURL() string {
	if b.SignURL != "" {
		return b.SignURL
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.signer != "" {
		return b.signer
	}
	return defaultSignURL
}

func parseBunkrURL(rawURL string) (string, string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", "", fmt.Errorf("invalid URL")
	}

	if !isBunkrHost(strings.ToLower(u.Hostname())) {
		return "", "", fmt.Errorf("unsupported host")
	}

	parts := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
	if len(parts) != 2 {
		return "", "", fmt.Errorf("invalid path")
	}
	kind, id := parts[0], parts[1]
	if kind != "a" && kind != "f" && kind != "i" && kind != "v" {
		return "", "", fmt.Errorf("unsupported path")
	}
	if !idPattern.MatchString(id) {
		return "", "", fmt.Errorf("invalid ID")
	}
	// The ID is interpolated into a request path, so reject anything that could
	// walk out of it. A dot-only ID ("." or "..") is never a real slug.
	if strings.Contains(id, "..") || strings.Trim(id, ".") == "" {
		return "", "", fmt.Errorf("invalid ID")
	}
	return kind, id, nil
}

func isBunkrHost(host string) bool {
	// Bunkr moves between top-level domains: bunkr.<any>, but nothing longer.
	name, tld, _ := strings.Cut(host, ".")
	return (name == "bunkr" || name == "bunkrr") && tld != "" && !strings.Contains(tld, ".") ||
		host == "www.bunkr.cr" ||
		host == "bunkr-albums.io" ||
		host == "www.bunkr-albums.io" ||
		host == "balbums.st" ||
		host == "www.balbums.st"
}
