// Package erome handles erome.com albums and user profiles.
package erome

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

const (
	defaultBaseURL = "https://www.erome.com"
	maxPages       = 1000
)

var (
	idRe   = regexp.MustCompile(`^[A-Za-z0-9]+$`)
	userRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	// notUsers are the site's own pages, which share the shape of a profile.
	notUsers = map[string]bool{"a": true, "explore": true, "search": true, "cams": true, "user": true, "login": true, "register": true}
)

func init() { site.Register(&Erome{}) }

type Erome struct {
	HTTPClient *http.Client
	BaseURL    string // tests point it at a fixture server
	delay      time.Duration
}

func (e *Erome) Name() string { return "erome" }

func (e *Erome) Match(rawURL string) bool {
	_, ok := parseURL(rawURL)
	return ok
}

func (e *Erome) Limits() site.Limits {
	return site.Limits{Concurrency: 3, ResolveDelay: time.Second, DownloadDelay: 500 * time.Millisecond}
}

func (e *Erome) client() *kit.Client {
	return &kit.Client{Site: e.Name(), HTTP: e.HTTPClient, Header: http.Header{"Referer": {e.base() + "/"}}}
}

func (e *Erome) base() string {
	if e.BaseURL != "" {
		return e.BaseURL
	}
	return defaultBaseURL
}

func (e *Erome) Resolve(ctx context.Context, rawURL string, opts site.Options) (*site.Album, error) {
	l, ok := parseURL(rawURL)
	if !ok {
		return nil, fmt.Errorf("erome: %w: %s", site.ErrNotFound, rawURL)
	}
	if l.user != "" {
		return e.profile(ctx, l, opts)
	}
	title, files, err := e.album(ctx, l.album)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("erome: %w: no files in album %s", site.ErrNotFound, l.album)
	}
	return &site.Album{ID: l.album, Name: title, Kind: site.KindHost, Files: files}, nil
}

func (e *Erome) album(ctx context.Context, id string) (string, []site.File, error) {
	doc, err := e.client().HTML(ctx, e.base()+"/a/"+id)
	if err != nil {
		return "", nil, err
	}
	heading := doc.Find("h1.album-title-page").First()
	if heading.Length() == 0 {
		return "", nil, fmt.Errorf("erome: %w: no album in the page of %s", site.ErrSiteChanged, id)
	}

	var files []site.File
	seen := map[string]bool{}
	doc.Find(".media-group").Each(func(_ int, s *goquery.Selection) {
		link, best := "", -1
		s.Find("video source[src]").Each(func(_ int, v *goquery.Selection) {
			if res, _ := strconv.Atoi(v.AttrOr("res", "0")); res > best {
				link, best = v.AttrOr("src", ""), res
			}
		})
		if link == "" {
			link = s.Find(".img[data-src]").First().AttrOr("data-src", "")
		}
		u, err := url.Parse(link)
		if err != nil || u.Host == "" {
			return
		}
		name := path.Base(u.Path)
		// A video's name ends in its height, which can change: G6Lj_720p.mp4.
		media, _, _ := strings.Cut(strings.TrimSuffix(name, path.Ext(name)), "_")
		if media == "" || seen[media] {
			return
		}
		seen[media] = true
		files = append(files, site.File{ID: id + ":" + media, Name: name, Size: -1, URL: defaultBaseURL + "/a/" + id, Ref: link})
	})
	return strings.TrimSpace(heading.Text()), files, nil
}

// profile lists a user's albums, each one a post. With Seen, albums fetched
// before are not opened again.
func (e *Erome) profile(ctx context.Context, l link, opts site.Options) (*site.Album, error) {
	out := &site.Album{ID: l.user, Name: l.user, Kind: site.KindCreator}
	var ids []string
	listed := map[string]bool{}
	for page := 1; ; page++ {
		if page > maxPages {
			return nil, fmt.Errorf("erome: %w: more than %d pages", site.ErrSiteChanged, maxPages)
		}
		q := url.Values{"page": {strconv.Itoa(page)}}
		if l.tab != "" {
			q.Set("t", l.tab)
		}
		doc, err := e.client().HTML(ctx, e.base()+"/"+l.user+"?"+q.Encode())
		if err != nil {
			return nil, err
		}
		// Pages after the first have the short heading.
		if doc.Find("h1.username, h1#user_name").Length() == 0 {
			return nil, fmt.Errorf("erome: %w: no profile in the page of %s", site.ErrSiteChanged, l.user)
		}
		var onPage []string
		doc.Find("#albums a.album-link[href]").Each(func(_ int, s *goquery.Selection) {
			a, ok := parseURL(s.AttrOr("href", ""))
			if !ok || a.album == "" || listed[a.album] {
				return
			}
			listed[a.album] = true
			onPage = append(onPage, a.album)
		})
		if site.AllSeen(opts.Seen, onPage) {
			out.StoppedEarly = true
			break
		}
		ids = append(ids, onPage...)
		if len(onPage) == 0 || doc.Find(`a[rel="next"]`).Length() == 0 {
			break
		}
		if err := e.wait(ctx); err != nil {
			return nil, err
		}
	}

	for _, id := range ids {
		out.PostIDs = append(out.PostIDs, id)
		if opts.Seen != nil && opts.Seen(id) {
			continue
		}
		if err := e.wait(ctx); err != nil {
			return nil, err
		}
		title, files, err := e.album(ctx, id)
		if site.IsNotFound(err) {
			continue // deleted since the listing
		}
		if err != nil {
			return nil, err
		}
		post := &site.Post{ID: id, Title: title, URL: defaultBaseURL + "/a/" + id}
		out.PostLinks = append(out.PostLinks, post.URL)
		for i, f := range files {
			f.Post = post
			parts := []string{id, fmt.Sprintf("%02d", i+1), f.Name}
			if title != "" {
				parts = append([]string{title}, parts...)
			}
			f.Name = strings.Join(parts, " - ")
			out.Files = append(out.Files, f)
		}
	}
	if len(out.PostIDs) == 0 && !out.StoppedEarly {
		return nil, fmt.Errorf("erome: %w: no albums for %s", site.ErrNotFound, l.user)
	}
	if len(out.Files) == 0 && opts.Seen == nil {
		return nil, fmt.Errorf("erome: %w: no files for %s", site.ErrNotFound, l.user)
	}
	return out, nil
}

func (e *Erome) wait(ctx context.Context) error {
	d := e.delay
	if d == 0 {
		d = time.Second
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// DownloadRequest sends the Referer, without which videos answer 403.
func (e *Erome) DownloadRequest(_ context.Context, file site.File) (*site.DownloadRequest, error) {
	if file.Ref == "" {
		return nil, fmt.Errorf("erome: no download link for %s", file.ID)
	}
	return &site.DownloadRequest{
		URL:     file.Ref,
		Headers: http.Header{"User-Agent": {kit.UserAgent}, "Referer": {defaultBaseURL + "/"}},
	}, nil
}

type link struct {
	album, user string
	tab         string // "posts" or "reposts" of a user
}

func parseURL(rawURL string) (link, bool) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return link{}, false
	}
	// Languages have their own subdomains, such as pl.erome.com.
	host := strings.ToLower(u.Hostname())
	if host != "erome.com" && !strings.HasSuffix(host, ".erome.com") {
		return link{}, false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	switch {
	case len(parts) == 2 && parts[0] == "a" && idRe.MatchString(parts[1]):
		return link{album: parts[1]}, true
	case len(parts) == 1 && userRe.MatchString(parts[0]) && !notUsers[strings.ToLower(parts[0])] && strings.Trim(parts[0], ".") != "":
		l := link{user: parts[0]}
		if t := u.Query().Get("t"); t == "posts" || t == "reposts" {
			l.tab = t
		}
		return l, true
	}
	return link{}, false
}
