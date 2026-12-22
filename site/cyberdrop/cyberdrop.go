package cyberdrop

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/Spolia/site/kit"
)

const (
	defaultBaseURL = "https://cyberdrop.cr"
	defaultAPIURL  = "https://api.cyberdrop.cr"
	userAgent      = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/125.0.0.0 Safari/537.36"
)

func init() { site.Register(&Cyberdrop{}) }

type Cyberdrop struct {
	HTTPClient *http.Client
	BaseURL    string
	APIURL     string
}

func (c *Cyberdrop) Name() string { return "cyberdrop" }

func (c *Cyberdrop) Match(rawURL string) bool {
	_, _, ok := parseURL(rawURL)
	return ok
}

func (c *Cyberdrop) Resolve(ctx context.Context, rawURL string, _ site.Options) (*site.Album, error) {
	kind, slug, ok := parseURL(rawURL)
	if !ok {
		return nil, fmt.Errorf("cyberdrop: %w: %s", site.ErrNotFound, rawURL)
	}
	if kind == "a" {
		return c.resolveAlbum(ctx, slug)
	}

	file, err := c.fetchFile(ctx, slug)
	if err != nil {
		return nil, err
	}
	return &site.Album{ID: file.ID, Files: []site.File{file}}, nil
}

func (c *Cyberdrop) resolveAlbum(ctx context.Context, id string) (*site.Album, error) {
	client := &kit.Client{Site: c.Name(), HTTP: c.HTTPClient, ForbiddenIsRateLimit: true}
	// "nojs" lists every file in the page itself.
	doc, err := client.HTML(ctx, c.baseURL()+"/a/"+url.PathEscape(id)+"?nojs")
	if err != nil {
		return nil, err
	}

	title := doc.Find("#title").First()
	name := strings.TrimSpace(title.AttrOr("title", ""))
	if name == "" {
		name = strings.TrimSpace(title.Text())
	}
	album := &site.Album{ID: id, Name: name}
	seen := map[string]bool{}
	doc.Find("a#file[href]").Each(func(_ int, s *goquery.Selection) {
		slug, ok := strings.CutPrefix(s.AttrOr("href", ""), "/f/")
		if !ok || slug == "" || seen[slug] {
			return
		}
		seen[slug] = true
		f := site.File{ID: slug, Name: strings.TrimSpace(s.AttrOr("title", s.Text())), Size: -1, URL: c.filePageURL(slug)}
		if f.Name == "" {
			f.Name = slug
		}
		size := strings.TrimSpace(s.Closest(".details").Find(".file-size").First().Text())
		if n, err := strconv.ParseInt(strings.TrimSuffix(size, " B"), 10, 64); err == nil && n > 0 {
			f.Size = n
		}
		album.Files = append(album.Files, f)
	})
	if len(album.Files) == 0 {
		if title.Length() == 0 {
			return nil, fmt.Errorf("cyberdrop: %w: no album in the page of %s", site.ErrSiteChanged, id)
		}
		return nil, fmt.Errorf("cyberdrop: %w: no files in album %s", site.ErrNotFound, id)
	}
	return album, nil
}

func (c *Cyberdrop) fetchFile(ctx context.Context, slug string) (site.File, error) {
	info, err := c.fetchInfo(ctx, slug)
	if err != nil {
		return site.File{}, err
	}
	if info.Slug == "" {
		info.Slug = slug
	}
	if info.Size <= 0 {
		info.Size = -1
	}
	return site.File{ID: info.Slug, Name: info.Name, Size: info.Size, URL: c.filePageURL(info.Slug)}, nil
}

func (c *Cyberdrop) DownloadRequest(ctx context.Context, file site.File) (*site.DownloadRequest, error) {
	signedURL, err := c.fetchSignedURL(ctx, file.ID)
	if err != nil {
		return nil, err
	}

	return &site.DownloadRequest{
		URL: signedURL,
		Headers: http.Header{
			"User-Agent": {userAgent},
			"Referer":    {c.filePageURL(file.ID)},
		},
	}, nil
}

func (c *Cyberdrop) fetchInfo(ctx context.Context, slug string) (*fileInfo, error) {
	var info fileInfo
	if err := c.getJSON(ctx, c.apiURL()+"/api/file/info/"+url.PathEscape(slug), &info); err != nil {
		return nil, err
	}
	if info.Error != "" {
		return nil, fmt.Errorf("cyberdrop: %w: %s", site.ErrNotFound, info.Error)
	}
	if info.Name == "" {
		return nil, fmt.Errorf("cyberdrop: %w: missing file name for %s", site.ErrSiteChanged, slug)
	}
	return &info, nil
}

func (c *Cyberdrop) fetchSignedURL(ctx context.Context, slug string) (string, error) {
	var auth authResponse
	if err := c.getJSON(ctx, c.apiURL()+"/api/file/auth/"+url.PathEscape(slug), &auth); err != nil {
		return "", err
	}
	if auth.Error != "" {
		return "", fmt.Errorf("cyberdrop: %w: %s", site.ErrNotFound, auth.Error)
	}
	if auth.URL == "" {
		return "", fmt.Errorf("cyberdrop: %w: missing signed URL for %s", site.ErrSiteChanged, slug)
	}
	return auth.URL, nil
}

func (c *Cyberdrop) getJSON(ctx context.Context, apiURL string, dest any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Referer", c.baseURL()+"/")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return fmt.Errorf("cyberdrop: %w: %s", site.ErrNotFound, apiURL)
	case http.StatusTooManyRequests:
		return fmt.Errorf("cyberdrop: %w", site.ErrRateLimited)
	case http.StatusForbidden:
		return fmt.Errorf("cyberdrop: %w: forbidden", site.ErrRateLimited)
	default:
		if resp.StatusCode >= 400 {
			return fmt.Errorf("cyberdrop: unexpected status %d for %s", resp.StatusCode, apiURL)
		}
	}

	if err := json.NewDecoder(resp.Body).Decode(dest); err != nil {
		return fmt.Errorf("cyberdrop: decode response: %w", err)
	}
	return nil
}

// parseURL splits a link into its kind, "a" for an album or "f" for a file
// (its embed page counts as the file), and the ID.
func parseURL(rawURL string) (kind, id string, ok bool) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", "", false
	}
	switch strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.") {
	case "cyberdrop.cr", "cyberdrop.me", "cyberdrop.to": // the last two are old domains
	default:
		return "", "", false
	}

	parts := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
	if len(parts) != 2 {
		return "", "", false
	}
	switch parts[0] {
	case "a":
		kind = "a"
	case "f", "e":
		kind = "f"
	default:
		return "", "", false
	}
	id, err = url.PathUnescape(parts[1])
	if err != nil || id == "" {
		return "", "", false
	}
	return kind, id, true
}

func (c *Cyberdrop) Limits() site.Limits {
	return site.Limits{Concurrency: 3, ResolveDelay: 0, DownloadDelay: time.Second}
}

func (c *Cyberdrop) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return http.DefaultClient
}

func (c *Cyberdrop) baseURL() string {
	if c.BaseURL != "" {
		return strings.TrimRight(c.BaseURL, "/")
	}
	return defaultBaseURL
}

func (c *Cyberdrop) apiURL() string {
	if c.APIURL != "" {
		return strings.TrimRight(c.APIURL, "/")
	}
	return defaultAPIURL
}

func (c *Cyberdrop) filePageURL(slug string) string {
	return c.baseURL() + "/f/" + url.PathEscape(slug)
}

type fileInfo struct {
	Name         string `json:"name"`
	Type         string `json:"type"`
	Size         int64  `json:"size"`
	Slug         string `json:"slug"`
	ThumbnailURL string `json:"thumbnail_url"`
	AuthURL      string `json:"auth_url"`
	Error        string `json:"error"`
}

type authResponse struct {
	URL   string `json:"url"`
	Error string `json:"error"`
}
