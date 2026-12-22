// Package goonbox handles goonbox.cr, the image host that was jpg.church and
// jpg1 to jpg7 before.
package goonbox

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/Spolia/site/kit"
)

const (
	defaultBaseURL = "https://goonbox.cr"
	pageSize       = "100"
)

var (
	oldHost = regexp.MustCompile(`^(jpg[1-7]\.(su|cr)|jpg\.(church|homes|fish|fishing|pet)|jpeg\.pet|host\.church)$`)
	idRe    = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
)

func init() { site.Register(&Goonbox{}) }

type Goonbox struct {
	HTTPClient *http.Client
	BaseURL    string // tests point it at a fixture server
	pageDelay  time.Duration
}

func (g *Goonbox) Name() string { return "goonbox" }

func (g *Goonbox) Match(rawURL string) bool {
	_, _, ok := parseURL(rawURL)
	return ok
}

func (g *Goonbox) Limits() site.Limits {
	return site.Limits{Concurrency: 3, ResolveDelay: time.Second, DownloadDelay: 500 * time.Millisecond}
}

func (g *Goonbox) client() *kit.Client {
	return &kit.Client{Site: g.Name(), HTTP: g.HTTPClient, Header: http.Header{"Referer": {g.base() + "/"}}}
}

func (g *Goonbox) base() string {
	if g.BaseURL != "" {
		return g.BaseURL
	}
	return defaultBaseURL
}

type image struct {
	ID       string `json:"encoded_id"`
	Filename string `json:"original_filename"`
	URL      string `json:"original_url"`
	Size     int64  `json:"size_bytes"`
}

func (g *Goonbox) Resolve(ctx context.Context, rawURL string, _ site.Options) (*site.Album, error) {
	kind, id, ok := parseURL(rawURL)
	if !ok {
		return nil, fmt.Errorf("goonbox: %w: %s", site.ErrNotFound, rawURL)
	}

	album := &site.Album{ID: id, Kind: site.KindHost}
	var images []image
	var err error
	switch kind {
	case "img":
		var out struct {
			Image image `json:"image"`
		}
		err = g.get(ctx, "/api/images/"+id, &out)
		images = []image{out.Image}
	case "a":
		var out struct {
			Album struct {
				ID    string `json:"encoded_id"`
				Title string `json:"title"`
			} `json:"album"`
		}
		if err = g.get(ctx, "/api/albums/"+id, &out); err == nil {
			album.Name = strings.TrimSpace(out.Album.Title)
			if idRe.MatchString(out.Album.ID) {
				id = out.Album.ID
				album.ID = id
			}
			images, err = g.list(ctx, "/api/albums/"+id+"/images")
		}
	case "u":
		album.Name = id
		images, err = g.list(ctx, "/api/users/"+id+"/images")
	}
	if err != nil {
		return nil, err
	}

	seen := map[string]bool{}
	for _, img := range images {
		if img.ID == "" || img.URL == "" {
			return nil, fmt.Errorf("goonbox: %w: image without an ID or link in %s", site.ErrSiteChanged, rawURL)
		}
		if seen[img.ID] {
			continue
		}
		seen[img.ID] = true
		if img.Size <= 0 {
			img.Size = -1
		}
		album.Files = append(album.Files, site.File{
			ID:   img.ID,
			Name: fileName(img),
			Size: img.Size,
			URL:  defaultBaseURL + "/img/" + img.ID,
			Ref:  img.URL,
		})
	}
	if len(album.Files) == 0 {
		return nil, fmt.Errorf("goonbox: %w: no images in %s", site.ErrNotFound, rawURL)
	}
	return album, nil
}

// list reads every page of an image listing, newest first.
func (g *Goonbox) list(ctx context.Context, apiPath string) ([]image, error) {
	delay := g.pageDelay
	if delay == 0 {
		delay = 500 * time.Millisecond
	}
	var all []image
	for page := 1; ; page++ {
		var out struct {
			Images     []image `json:"images"`
			Pagination *struct {
				Last int `json:"last_page"`
			} `json:"pagination"`
		}
		if err := g.get(ctx, fmt.Sprintf("%s?page=%d&per_page=%s&sort=newest", apiPath, page, pageSize), &out); err != nil {
			return nil, err
		}
		if out.Pagination == nil {
			return nil, fmt.Errorf("goonbox: %w: no page count for %s", site.ErrSiteChanged, apiPath)
		}
		all = append(all, out.Images...)
		if page >= out.Pagination.Last {
			return all, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
	}
}

// get reads an API answer, following the one redirect the API may put in it
// in place of the record.
func (g *Goonbox) get(ctx context.Context, apiPath string, dst any) error {
	base, err := url.Parse(g.base())
	if err != nil {
		return err
	}
	link := g.base() + apiPath
	for range 2 {
		var raw json.RawMessage
		if err := g.client().JSON(ctx, http.MethodGet, link, nil, &raw); err != nil {
			return err
		}
		var r struct {
			Redirect string `json:"redirect"`
		}
		if json.Unmarshal(raw, &r) != nil || r.Redirect == "" {
			if err := json.Unmarshal(raw, dst); err != nil {
				return fmt.Errorf("goonbox: %w: decode %s: %w", site.ErrSiteChanged, link, err)
			}
			return nil
		}
		next, err := base.Parse(r.Redirect)
		if err != nil || next.Host != base.Host {
			return fmt.Errorf("goonbox: %w: redirect to another site from %s", site.ErrSiteChanged, link)
		}
		link = next.String()
	}
	return fmt.Errorf("goonbox: %w: too many redirects from %s", site.ErrSiteChanged, apiPath)
}

// fileName is the uploaded name, with the stored file's extension when the
// upload had none.
func fileName(img image) string {
	stored := ""
	if u, err := url.Parse(img.URL); err == nil {
		stored = path.Base(u.Path)
	}
	name := strings.TrimSpace(img.Filename)
	if name == "" {
		return stored
	}
	if path.Ext(name) == "" {
		name += path.Ext(stored)
	}
	return name
}

func (g *Goonbox) DownloadRequest(_ context.Context, file site.File) (*site.DownloadRequest, error) {
	if file.Ref == "" {
		return nil, fmt.Errorf("goonbox: no download link for %s", file.ID)
	}
	return &site.DownloadRequest{
		URL:     file.Ref,
		Headers: http.Header{"User-Agent": {kit.UserAgent}, "Referer": {g.base() + "/"}},
	}, nil
}

// parseURL splits a link into its kind (img, a or u) and ID. Links carry a
// title before the ID: /img/some-title.AbC12.
func parseURL(rawURL string) (kind, id string, ok bool) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", "", false
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	old := oldHost.MatchString(host)
	if host != "goonbox.cr" && !old {
		return "", "", false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 {
		return "", "", false
	}
	kind, id = parts[0], parts[1]
	switch {
	case (kind == "img" || kind == "a") && len(parts) == 2:
		id = id[strings.LastIndex(id, ".")+1:]
		return kind, id, idRe.MatchString(id)
	case kind == "u" && !old && (len(parts) == 2 || len(parts) == 3 && parts[2] == "images"):
		return kind, url.PathEscape(id), id != "" && id != "." && id != ".."
	}
	return "", "", false
}
