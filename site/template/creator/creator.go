// Package creator is the template for a creator page handler: a creator's
// posts and the files in them. Copy it to site/<name>/, rename, and follow
// CONTRIBUTING.md. It is not registered, so Spolia never uses it.
package creator

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/Spolia/site/kit"
)

// A copy registers itself here and adds a line to site/all:
//
//	func init() { site.Register(&Creator{}) }

const (
	defaultBaseURL = "https://creator.example"
	pageSize       = 50
	maxPages       = 1000
)

// creatorPath matches https://creator.example/u/<name>.
var creatorPath = regexp.MustCompile(`^/u/([A-Za-z0-9_.-]+)/?$`)

type Creator struct {
	HTTPClient *http.Client
	BaseURL    string
}

func (c *Creator) Name() string { return "creator" }

func (c *Creator) Match(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Hostname(), "creator.example") && creatorPath.MatchString(u.Path)
}

func (c *Creator) Limits() site.Limits {
	return site.Limits{Concurrency: 2, ResolveDelay: time.Second, DownloadDelay: time.Second}
}

func (c *Creator) client() *kit.Client {
	return &kit.Client{Site: c.Name(), HTTP: c.HTTPClient, ForbiddenIsRateLimit: true}
}

func (c *Creator) base() string {
	if c.BaseURL != "" {
		return c.BaseURL
	}
	return defaultBaseURL
}

type postsPage struct {
	Creator string `json:"creator"`
	Posts   []struct {
		ID        string `json:"id"`
		Title     string `json:"title"`
		Text      string `json:"text"`
		Published string `json:"published"` // RFC 3339
		Media     []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			URL  string `json:"url"`
		} `json:"media"`
	} `json:"posts"`
}

func (c *Creator) Resolve(ctx context.Context, rawURL string, opts site.Options) (*site.Album, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("creator: %w: %s", site.ErrNotFound, rawURL)
	}
	m := creatorPath.FindStringSubmatch(u.Path)
	if m == nil {
		return nil, fmt.Errorf("creator: %w: %s", site.ErrNotFound, rawURL)
	}
	user := m[1]

	album := &site.Album{ID: user, Name: user, Kind: site.KindCreator}
	for page := 0; ; page++ {
		if page >= maxPages {
			return nil, fmt.Errorf("creator: %w: more than %d pages", site.ErrSiteChanged, maxPages)
		}
		var p postsPage
		api := c.base() + "/api/users/" + url.PathEscape(user) + "/posts?o=" + strconv.Itoa(page*pageSize)
		if err := c.client().JSON(ctx, http.MethodGet, api, nil, &p); err != nil {
			return nil, err
		}
		if p.Creator != "" {
			album.Name = p.Creator
		}
		// With --new, stop at a page whose posts an earlier run all listed.
		ids := make([]string, len(p.Posts))
		for i, post := range p.Posts {
			ids[i] = post.ID
		}
		if site.AllSeen(opts.Seen, ids) {
			album.StoppedEarly = true
			break
		}
		for _, post := range p.Posts {
			meta := &site.Post{
				ID:    post.ID,
				Title: post.Title,
				Text:  post.Text,
				URL:   defaultBaseURL + "/u/" + user + "/p/" + post.ID,
			}
			if t, err := time.Parse(time.RFC3339, post.Published); err == nil {
				meta.Date = t
			}
			album.PostLinks = append(album.PostLinks, meta.URL)
			album.PostIDs = append(album.PostIDs, post.ID)
			for i, media := range post.Media {
				album.Files = append(album.Files, site.File{
					ID:   post.ID + ":" + media.ID,
					Name: fileName(meta, i+1, media.Name),
					Size: -1,
					URL:  meta.URL,
					Post: meta,
					Ref:  media.URL,
				})
			}
		}
		if len(p.Posts) < pageSize {
			break
		}
	}
	if len(album.Files) == 0 && !album.StoppedEarly {
		return nil, fmt.Errorf("creator: %w: no files for %s", site.ErrNotFound, user)
	}
	return album, nil
}

// fileName starts with the post date, as every creator handler's names do,
// so files sort by post and the default layout needs no date of its own.
func fileName(p *site.Post, n int, name string) string {
	parts := []string{}
	if !p.Date.IsZero() {
		parts = append(parts, p.Date.Format("2006-01-02"))
	}
	if p.Title != "" {
		parts = append(parts, p.Title)
	}
	parts = append(parts, p.ID, fmt.Sprintf("%02d", n), name)
	return strings.Join(parts, " - ")
}

// DownloadRequest uses the link Resolve put in Ref.
func (c *Creator) DownloadRequest(_ context.Context, file site.File) (*site.DownloadRequest, error) {
	if file.Ref == "" {
		return nil, fmt.Errorf("creator: no download link for %s", file.ID)
	}
	return &site.DownloadRequest{
		URL:     file.Ref,
		Headers: http.Header{"User-Agent": {kit.UserAgent}, "Referer": {defaultBaseURL + "/"}},
	}, nil
}
