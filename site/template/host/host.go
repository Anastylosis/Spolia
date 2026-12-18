// Package host is the template for a file host handler: albums and single
// files. Copy it to site/<name>/, rename, and follow CONTRIBUTING.md. It is not
// registered, so Spolia never uses it.
package host

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/Spolia/site/kit"
)

// A copy registers itself here and adds a line to site/all:
//
//	func init() { site.Register(&Host{}) }

const defaultBaseURL = "https://host.example"

// albumPath matches https://host.example/a/<id>.
var albumPath = regexp.MustCompile(`^/a/([A-Za-z0-9]+)/?$`)

type Host struct {
	HTTPClient *http.Client
	BaseURL    string // tests point it at a fixture server
}

func (h *Host) Name() string { return "host" }

func (h *Host) Match(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Hostname(), "host.example") && albumPath.MatchString(u.Path)
}

func (h *Host) Limits() site.Limits {
	return site.Limits{Concurrency: 3, ResolveDelay: time.Second, DownloadDelay: 500 * time.Millisecond}
}

func (h *Host) client() *kit.Client {
	return &kit.Client{Site: h.Name(), HTTP: h.HTTPClient, Header: http.Header{"Referer": {h.base() + "/"}}}
}

func (h *Host) base() string {
	if h.BaseURL != "" {
		return h.BaseURL
	}
	return defaultBaseURL
}

func (h *Host) Resolve(ctx context.Context, rawURL string, opts site.Options) (*site.Album, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("host: %w: %s", site.ErrNotFound, rawURL)
	}
	m := albumPath.FindStringSubmatch(u.Path)
	if m == nil {
		return nil, fmt.Errorf("host: %w: %s", site.ErrNotFound, rawURL)
	}
	id := m[1]

	pageURL := h.base() + "/a/" + id
	if opts.Password != "" {
		pageURL += "?password=" + url.QueryEscape(opts.Password)
	}
	doc, err := h.client().HTML(ctx, pageURL)
	if err != nil {
		return nil, err
	}

	album := &site.Album{
		ID:   id,
		Name: strings.TrimSpace(doc.Find("h1.album-title").First().Text()),
		Kind: site.KindHost,
	}
	doc.Find("li.file").Each(func(_ int, s *goquery.Selection) {
		fileID, _ := s.Attr("data-id")
		name := strings.TrimSpace(s.Find(".name").Text())
		size, err := strconv.ParseInt(s.AttrOr("data-size", ""), 10, 64)
		if err != nil {
			size = -1
		}
		if fileID == "" || name == "" {
			return
		}
		album.Files = append(album.Files, site.File{
			ID:     fileID,
			Name:   name,
			Size:   size,
			URL:    defaultBaseURL + "/f/" + fileID,
			Folder: strings.Trim(path.Clean("/"+s.AttrOr("data-folder", "")), "/"),
		})
	})
	if len(album.Files) == 0 {
		if doc.Find(".password-form").Length() > 0 {
			return nil, fmt.Errorf("host: %w: password required", site.ErrAuthRequired)
		}
		return nil, fmt.Errorf("host: %w: no files in album %s", site.ErrNotFound, id)
	}
	return album, nil
}

// DownloadRequest asks the API for a short-lived link just before the
// download starts, so links never expire while earlier files download.
func (h *Host) DownloadRequest(ctx context.Context, file site.File) (*site.DownloadRequest, error) {
	var out struct {
		URL string `json:"url"`
	}
	if err := h.client().JSON(ctx, http.MethodGet, h.base()+"/api/link/"+url.PathEscape(file.ID), nil, &out); err != nil {
		return nil, err
	}
	if out.URL == "" {
		return nil, fmt.Errorf("host: %w: no link for %s", site.ErrSiteChanged, file.ID)
	}
	return &site.DownloadRequest{
		URL:     out.URL,
		Headers: http.Header{"User-Agent": {kit.UserAgent}, "Referer": {h.base() + "/"}},
	}, nil
}
