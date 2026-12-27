package turbo

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PuerkitoBio/goquery"

	"github.com/Anastylosis/Spolia/site"
)

const (
	defaultBaseURL = "https://turbo.cr"
	userAgent      = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/125.0.0.0 Safari/537.36"
)

var (
	idPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

	filesPattern = regexp.MustCompile(`\bconst\s+FILES\s*=\s*\[\s*(\]|\{)`)
	filePattern  = regexp.MustCompile(`\{\s*id:\s*("(?:[^"\\]|\\.)*")\s*,\s*name:\s*("(?:[^"\\]|\\.)*")\s*,\s*size:\s*(\d*)`)
)

func init() { site.Register(&Turbo{}) }

type Turbo struct {
	HTTPClient *http.Client
	BaseURL    string
}

func (t *Turbo) Name() string { return "turbo" }

func (t *Turbo) Match(rawURL string) bool {
	_, _, err := parseTurboURL(rawURL)
	return err == nil
}

func (t *Turbo) Resolve(ctx context.Context, rawURL string, _ site.Options) (*site.Album, error) {
	kind, id, err := parseTurboURL(rawURL)
	if err != nil {
		return nil, fmt.Errorf("turbo: %w: %s", site.ErrNotFound, rawURL)
	}

	if kind == "a" {
		return t.resolveAlbum(ctx, id)
	}
	return t.resolveFile(ctx, id)
}

func (t *Turbo) resolveAlbum(ctx context.Context, id string) (*site.Album, error) {
	pageURL := t.baseURL() + "/a/" + id
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Referer", t.baseURL()+"/")

	resp, err := t.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, fmt.Errorf("turbo: %w: album %s", site.ErrNotFound, id)
	case http.StatusTooManyRequests:
		return nil, fmt.Errorf("turbo: %w", site.ErrRateLimited)
	default:
		if resp.StatusCode >= 400 {
			return nil, fmt.Errorf("turbo: unexpected album status %d", resp.StatusCode)
		}
	}

	doc, err := goquery.NewDocumentFromReader(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("turbo: parse HTML: %w", err)
	}

	files, err := extractAlbumFiles(doc)
	if err != nil {
		return nil, fmt.Errorf("turbo: album %s: %w", id, err)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("turbo: %w: no files in album %s", site.ErrNotFound, id)
	}

	return &site.Album{
		ID:    id,
		Name:  extractAlbumTitle(doc),
		Files: files,
	}, nil
}

func (t *Turbo) resolveFile(ctx context.Context, id string) (*site.Album, error) {
	signed, err := t.sign(ctx, id)
	if err != nil {
		return nil, err
	}

	name := signed.OriginalFilename
	if name == "" {
		name = signed.Filename
	}
	if name == "" {
		name = id
	}

	return &site.Album{
		ID: id,
		Files: []site.File{{
			ID:   id,
			Name: name,
			Size: -1,
		}},
	}, nil
}

// The page lists its files in an inline script: const FILES = [{ id:"…", name:"…", size: 1 , … }].
func extractAlbumFiles(doc *goquery.Document) ([]site.File, error) {
	script, empty, found := "", false, false
	doc.Find("script").EachWithBreak(func(_ int, s *goquery.Selection) bool {
		text := s.Text()
		loc := filesPattern.FindStringSubmatchIndex(text)
		if loc == nil {
			return true
		}
		script, empty, found = text[loc[0]:], text[loc[2]:loc[3]] == "]", true
		return false
	})
	if !found {
		return nil, errors.New("no file list in the page; the site may have changed")
	}
	if empty {
		return nil, nil
	}

	var files []site.File
	for _, m := range filePattern.FindAllStringSubmatch(script, -1) {
		var id, name string
		if err := json.Unmarshal([]byte(m[1]), &id); err != nil {
			return nil, fmt.Errorf("file ID %s: %w", m[1], err)
		}
		if err := json.Unmarshal([]byte(m[2]), &name); err != nil {
			return nil, fmt.Errorf("file name %s: %w", m[2], err)
		}
		if id == "" {
			continue
		}
		if name == "" {
			name = id
		}
		size, err := strconv.ParseInt(m[3], 10, 64)
		if err != nil {
			size = -1
		}
		files = append(files, site.File{ID: id, Name: name, Size: size})
	}
	if len(files) == 0 {
		return nil, errors.New("could not read the file list; the site may have changed")
	}
	return files, nil
}

func extractAlbumTitle(doc *goquery.Document) string {
	if title := strings.TrimSpace(doc.Find("h1").First().Text()); title != "" {
		return title
	}

	title := strings.TrimSpace(doc.Find("title").First().Text())
	title = strings.TrimSuffix(title, " — turbo.cr")
	return strings.TrimSpace(title)
}

func (t *Turbo) DownloadRequest(ctx context.Context, file site.File) (*site.DownloadRequest, error) {
	signed, err := t.sign(ctx, file.ID)
	if err != nil {
		return nil, err
	}

	downloadURL, err := withDownloadParam(signed.URL)
	if err != nil {
		return nil, fmt.Errorf("turbo: bad signed URL for %s: %w", file.ID, err)
	}

	return &site.DownloadRequest{
		URL: downloadURL,
		Headers: http.Header{
			"User-Agent": {userAgent},
			"Referer":    {t.baseURL() + "/d/" + file.ID},
		},
	}, nil
}

func (t *Turbo) sign(ctx context.Context, id string) (*signResponse, error) {
	signURL, err := url.Parse(t.baseURL() + "/api/sign")
	if err != nil {
		return nil, err
	}
	q := signURL.Query()
	q.Set("v", id)
	signURL.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, signURL.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Referer", t.baseURL()+"/d/"+id)

	resp, err := t.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, fmt.Errorf("turbo: %w: file %s", site.ErrNotFound, id)
	case http.StatusTooManyRequests:
		return nil, fmt.Errorf("turbo: %w", site.ErrRateLimited)
	default:
		if resp.StatusCode >= 400 {
			return nil, fmt.Errorf("turbo: sign API returned %d for %s", resp.StatusCode, id)
		}
	}

	var result signResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("turbo: decode sign response: %w", err)
	}

	if !result.Success || result.URL == "" {
		msg := result.Error
		if msg == "" {
			msg = result.Message
		}
		if looksLikeChallenge(msg) {
			return nil, fmt.Errorf("turbo: %w: %s", site.ErrAuthRequired, msg)
		}
		if msg == "" {
			msg = "missing signed URL"
		}
		return nil, fmt.Errorf("turbo: sign API failed for %s: %s", id, msg)
	}

	return &result, nil
}

type signResponse struct {
	Success          bool   `json:"success"`
	URL              string `json:"url"`
	Filename         string `json:"filename"`
	OriginalFilename string `json:"original_filename"`
	Error            string `json:"error"`
	Message          string `json:"message"`
}

func looksLikeChallenge(msg string) bool {
	msg = strings.ToLower(msg)
	return strings.Contains(msg, "captcha") ||
		strings.Contains(msg, "altcha") ||
		strings.Contains(msg, "challenge") ||
		strings.Contains(msg, "auth")
}

func withDownloadParam(rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("dl", "1")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func (t *Turbo) Limits() site.Limits {
	return site.Limits{Concurrency: 2, ResolveDelay: 5 * time.Second, DownloadDelay: 2 * time.Second}
}

func (t *Turbo) httpClient() *http.Client {
	if t.HTTPClient != nil {
		return t.HTTPClient
	}
	return http.DefaultClient
}

func (t *Turbo) baseURL() string {
	if t.BaseURL != "" {
		return strings.TrimRight(t.BaseURL, "/")
	}
	return defaultBaseURL
}

// Saint became Turbo and kept its IDs, so its old links resolve here.
var saintHosts = []string{"saint2.su", "saint2.cr", "saint.to", "turbovid.cr"}

func parseTurboURL(rawURL string) (string, string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", "", fmt.Errorf("invalid URL")
	}

	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	saint := false
	switch {
	case host == "turbo.cr":
	case isSaintHost(host):
		saint = true
	default:
		return "", "", fmt.Errorf("unsupported host")
	}

	parts := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
	if saint {
		if id := saintFileID(u, parts); id != "" {
			return "d", id, nil
		}
	}
	if len(parts) != 2 {
		return "", "", fmt.Errorf("invalid path")
	}
	kind, id := parts[0], parts[1]
	if kind != "a" && kind != "d" && kind != "v" && kind != "embed" {
		return "", "", fmt.Errorf("unsupported path")
	}
	if saint && kind == "d" {
		id = saintDecodeID(id)
	}
	if !idPattern.MatchString(id) {
		return "", "", fmt.Errorf("invalid ID")
	}
	return kind, id, nil
}

// isSaintHost takes a Saint domain or one of its CDN subdomains.
func isSaintHost(host string) bool {
	for _, h := range saintHosts {
		if host == h || strings.HasSuffix(host, "."+h) {
			return true
		}
	}
	return false
}

// saintFileID reads Saint's direct links, /data/<id>.mp4 or /videos/<id>.mp4,
// and its download page, /download.php?file=<base64 of the file name>.
func saintFileID(u *url.URL, parts []string) string {
	if len(parts) == 2 && (parts[0] == "data" || parts[0] == "videos") {
		return fileStem(parts[1])
	}
	if file := u.Query().Get("file"); file != "" {
		if name, ok := decodeBase64(file); ok {
			return fileStem(name)
		}
	}
	return ""
}

// saintDecodeID turns Saint's /d/<base64 of "<id>.mp4"> into the ID; a plain
// ID is returned as it is.
func saintDecodeID(id string) string {
	name, ok := decodeBase64(id)
	if !ok {
		return id
	}
	if stem := fileStem(name); stem != "" && stem != name {
		return stem
	}
	return id
}

func fileStem(name string) string {
	name = path.Base(name)
	stem := strings.TrimSuffix(name, path.Ext(name))
	if !idPattern.MatchString(stem) {
		return ""
	}
	return stem
}

func decodeBase64(s string) (string, bool) {
	if u, err := url.PathUnescape(s); err == nil {
		s = u
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil && utf8.Valid(b) {
			return string(b), true
		}
	}
	return "", false
}
