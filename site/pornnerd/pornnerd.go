// Package pornnerd downloads from the members areas of the Porn Nerd Network,
// whose one membership covers every site in network.go. docs/sites.md has
// the details.
package pornnerd

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/Spolia/site/kit"
)

func init() { site.Register(&PornNerd{}) }

const (
	maxPages = 500
	pace     = time.Second
)

type member struct {
	Name string
	Root string // https members root, ending in /
}

type PornNerd struct {
	HTTPClient *http.Client
	// Network replaces the site list, for tests.
	Network []member
	// Pace is the pause between requests; zero means one second.
	Pace time.Duration

	mu       sync.Mutex
	user     string
	password string
}

// SetLogin stores the membership's username and password. They are sent
// only over https, only to the network's own hosts.
func (p *PornNerd) SetLogin(user, password string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.user, p.password = user, password
}

func (p *PornNerd) login() (string, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.user, p.password
}

func (p *PornNerd) Name() string { return "pornnerd" }

// CheckLogin asks one members area whether the login works.
func (p *PornNerd) CheckLogin(ctx context.Context) error {
	if user, _ := p.login(); user == "" {
		return fmt.Errorf("pornnerd: %w: no login configured", site.ErrAuthRequired)
	}
	nw := p.network()
	if len(nw) == 0 {
		return errors.New("pornnerd: no sites")
	}
	resp, err := p.get(ctx, http.MethodGet, nw[len(nw)-1].Root+"videos.php")
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

func (p *PornNerd) Limits() site.Limits {
	return site.Limits{Concurrency: 2, ResolveDelay: pace, DownloadDelay: pace}
}

func (p *PornNerd) network() []member {
	if p.Network != nil {
		return p.Network
	}
	return network
}

// find returns the network site a link belongs to.
func (p *PornNerd) find(raw string) (member, *url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return member{}, nil, false
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	for _, m := range p.network() {
		r, _ := url.Parse(m.Root)
		if strings.TrimPrefix(r.Hostname(), "www.") != host {
			continue
		}
		// Shared hosts hold many sites, one folder each.
		if seg := strings.Split(strings.Trim(r.Path, "/"), "/"); len(seg) == 2 && seg[1] != "new" {
			if !strings.HasPrefix(strings.ToLower(u.Path), strings.ToLower(r.Path)) {
				continue
			}
		}
		return m, u, true
	}
	return member{}, nil, false
}

func (p *PornNerd) Match(raw string) bool {
	_, _, ok := p.find(raw)
	return ok
}

// allowed reports whether the login may go to u.
func (p *PornNerd) allowed(u *url.URL) bool {
	if u.Scheme != "https" {
		return false
	}
	for _, m := range p.network() {
		if r, _ := url.Parse(m.Root); r.Host == u.Host {
			return true
		}
	}
	return false
}

func (p *PornNerd) client() *http.Client {
	base := p.HTTPClient
	if base == nil {
		base = http.DefaultClient
	}
	c := *base
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if !p.allowed(req.URL) {
			return fmt.Errorf("pornnerd: refusing a redirect to %s with the login", req.URL.Redacted())
		}
		return nil
	}
	return &c
}

func (p *PornNerd) get(ctx context.Context, method, link string) (*http.Response, error) {
	u, err := url.Parse(link)
	if err != nil {
		return nil, err
	}
	if !p.allowed(u) {
		return nil, fmt.Errorf("pornnerd: %s is not one of the network's https hosts", u.Redacted())
	}
	user, password := p.login()
	req, err := http.NewRequestWithContext(ctx, method, link, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(user, password)
	req.Header.Set("User-Agent", kit.UserAgent)
	resp, err := p.client().Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		_ = resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return nil, fmt.Errorf("pornnerd: %w: the membership login was refused", site.ErrAuthRequired)
		case http.StatusNotFound:
			return nil, fmt.Errorf("pornnerd: %w: %s", site.ErrNotFound, u.Redacted())
		case http.StatusTooManyRequests:
			return nil, fmt.Errorf("pornnerd: %w", site.ErrRateLimited)
		}
		return nil, fmt.Errorf("pornnerd: unexpected status %d for %s", resp.StatusCode, u.Redacted())
	}
	return resp, nil
}

func (p *PornNerd) page(ctx context.Context, link string) (*goquery.Document, error) {
	resp, err := p.get(ctx, http.MethodGet, link)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	return goquery.NewDocumentFromReader(resp.Body)
}

func (p *PornNerd) wait(ctx context.Context) error {
	d := p.Pace
	if d == 0 {
		d = pace
	}
	if d < 0 {
		return ctx.Err()
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

type card struct {
	id    string
	title string
	date  time.Time
}

var viewID = regexp.MustCompile(`[?&]id=(\d+)`)

func cards(doc *goquery.Document) []card {
	var out []card
	seen := map[string]bool{}
	doc.Find(`h5 a[href*="action=view"]`).Each(func(_ int, a *goquery.Selection) {
		m := viewID.FindStringSubmatch(a.AttrOr("href", ""))
		if m == nil || seen[m[1]] {
			return
		}
		seen[m[1]] = true
		c := card{id: m[1], title: strings.TrimSpace(a.AttrOr("title", a.Text()))}
		box := a.Closest(".well")
		if d, err := time.Parse("01/02/2006", strings.TrimSpace(box.Find(".date").First().Text())); err == nil {
			c.date = d
		}
		out = append(out, c)
	})
	return out
}

func (p *PornNerd) Resolve(ctx context.Context, raw string, opts site.Options) (*site.Album, error) {
	m, u, ok := p.find(raw)
	if !ok {
		return nil, fmt.Errorf("pornnerd: %w: %s", site.ErrNotFound, raw)
	}
	if user, _ := p.login(); user == "" {
		return nil, fmt.Errorf("pornnerd: %w: set logins.pornnerd in the config (see docs/sites.md)", site.ErrAuthRequired)
	}
	root, _ := url.Parse(m.Root)
	album := &site.Album{ID: root.Host + root.Path, Name: m.Name, URL: raw, Kind: site.KindStudio}

	if one := viewID.FindStringSubmatch(u.RawQuery); one != nil && strings.Contains(u.RawQuery, "action=view") {
		c, err := p.findCard(ctx, m, one[1])
		if err != nil {
			return nil, err
		}
		f, err := p.scene(ctx, m, c, opts.Quality)
		if err != nil {
			return nil, err
		}
		album.Files = []site.File{f}
		album.PostIDs = []string{f.Post.ID}
		return album, nil
	}

	listed := 0
	if wants(opts.Types, "video") {
		n, err := p.videos(ctx, m, root, album, opts)
		if err != nil {
			return nil, err
		}
		listed += n
	}
	if wants(opts.Types, "image") {
		if listed > 0 || album.StoppedEarly {
			if err := p.wait(ctx); err != nil {
				return nil, err
			}
		}
		n, err := p.galleries(ctx, m, root, album, opts)
		if err != nil {
			return nil, err
		}
		listed += n
	}
	if len(album.Files) == 0 && !album.StoppedEarly && listed == 0 {
		return nil, fmt.Errorf("pornnerd: %w: %s has no videos or photos", site.ErrNotFound, m.Name)
	}
	return album, nil
}

// wants reports whether a --type list asks for kind; an empty list asks for
// everything.
func wants(types []string, kind string) bool {
	if len(types) == 0 {
		return true
	}
	for _, t := range types {
		if t == kind {
			return true
		}
	}
	return false
}

func (p *PornNerd) videos(ctx context.Context, m member, root *url.URL, album *site.Album, opts site.Options) (int, error) {
	var listed []card
	seenIDs := map[string]bool{}
	for n := 1; n <= maxPages; n++ {
		if n > 1 {
			if err := p.wait(ctx); err != nil {
				return 0, err
			}
		}
		doc, err := p.page(ctx, m.Root+"videos.php?p="+strconv.Itoa(n))
		if err != nil {
			return 0, err
		}
		if n == 1 && strings.Contains(doc.Text(), "There are no videos for this site") {
			return 0, nil
		}
		page := cards(doc)
		var fresh []card
		ids := make([]string, 0, len(page))
		for _, c := range page {
			if !seenIDs[c.id] {
				seenIDs[c.id] = true
				fresh = append(fresh, c)
				ids = append(ids, postID(root, c.id))
			}
		}
		// Past the last page the site repeats it or shows nothing.
		if len(fresh) == 0 {
			break
		}
		if site.AllSeen(opts.Seen, ids) {
			album.StoppedEarly = true
			break
		}
		listed = append(listed, fresh...)
	}

	for i, c := range listed {
		album.PostIDs = append(album.PostIDs, postID(root, c.id))
		if opts.Seen != nil && opts.Seen(postID(root, c.id)) {
			continue
		}
		if i > 0 {
			if err := p.wait(ctx); err != nil {
				return 0, err
			}
		}
		f, err := p.scene(ctx, m, c, opts.Quality)
		if err != nil {
			if errors.Is(err, errNoVideo) {
				continue
			}
			return 0, err
		}
		album.Files = append(album.Files, f)
	}
	return len(listed), nil
}

var (
	galleryID = regexp.MustCompile(`action=show_gallery&id=(\d+)`)
	thumbPath = regexp.MustCompile(`content_pics/(\d+)/thumbnails/tn([^/]+)$`)
)

// galleries adds the site's photo sets, each in its own folder. The list is
// oldest first and short, so it is always read whole; with Seen, sets fetched
// before are not opened again.
func (p *PornNerd) galleries(ctx context.Context, m member, root *url.URL, album *site.Album, opts site.Options) (int, error) {
	var sets []string
	seen := map[string]bool{}
	for n := 1; n <= maxPages; n++ {
		if n > 1 {
			if err := p.wait(ctx); err != nil {
				return 0, err
			}
		}
		doc, err := p.page(ctx, m.Root+"galleries.php?p="+strconv.Itoa(n))
		if err != nil {
			if errors.Is(err, site.ErrNotFound) && n == 1 {
				return 0, nil
			}
			return 0, err
		}
		fresh := 0
		doc.Find("a[href]").Each(func(_ int, a *goquery.Selection) {
			if g := galleryID.FindStringSubmatch(a.AttrOr("href", "")); g != nil && !seen[g[1]] {
				seen[g[1]] = true
				sets = append(sets, g[1])
				fresh++
			}
		})
		if fresh == 0 {
			break
		}
	}

	for _, id := range sets {
		pid := postID(root, "g"+id)
		album.PostIDs = append(album.PostIDs, pid)
		if opts.Seen != nil && opts.Seen(pid) {
			continue
		}
		if err := p.wait(ctx); err != nil {
			return 0, err
		}
		link := m.Root + "galleries.php?action=show_gallery&id=" + id
		doc, err := p.page(ctx, link)
		if err != nil {
			return 0, err
		}
		post := &site.Post{ID: pid, Title: "Photos " + id, URL: link}
		base, _ := url.Parse(link)
		doc.Find("img[src]").Each(func(_ int, img *goquery.Selection) {
			src := img.AttrOr("src", "")
			t := thumbPath.FindStringSubmatch(src)
			if t == nil || t[1] != id {
				return
			}
			full, err := base.Parse(strings.Replace(src, "/thumbnails/tn"+t[2], "/"+t[2], 1))
			if err != nil {
				return
			}
			full.Scheme = "https"
			album.Files = append(album.Files, site.File{
				ID:     pid + ":" + t[2],
				Name:   t[2],
				Size:   -1,
				URL:    link,
				Folder: "Photos/" + id,
				Post:   post,
				Ref:    full.String(),
			})
		})
	}
	return len(sets), nil
}

// findCard looks a scene up in the list, newest first, for the date only the
// list shows, so a scene fetched on its own is named as in a whole-site run.
// A scene not found within a few pages keeps no date.
func (p *PornNerd) findCard(ctx context.Context, m member, id string) (card, error) {
	const lookPages = 20
	for n := 1; n <= lookPages; n++ {
		if n > 1 {
			if err := p.wait(ctx); err != nil {
				return card{}, err
			}
		}
		doc, err := p.page(ctx, m.Root+"videos.php?p="+strconv.Itoa(n))
		if err != nil {
			return card{}, err
		}
		page := cards(doc)
		if len(page) == 0 {
			break
		}
		for _, c := range page {
			if c.id == id {
				return c, nil
			}
		}
	}
	return card{id: id}, nil
}

// postID names a scene across the network. Shared hosts hold many sites,
// so their folder is part of it.
func postID(root *url.URL, id string) string {
	key := strings.TrimPrefix(root.Hostname(), "www.")
	if seg := strings.Split(strings.Trim(root.Path, "/"), "/"); len(seg) == 2 && seg[1] != "new" {
		key += "/" + seg[1]
	}
	return key + ":" + id
}

var errNoVideo = fmt.Errorf("%w: the scene has no download", site.ErrNotFound)

type rendition struct {
	url    string
	height int
}

var sizeLabel = regexp.MustCompile(`(\d+)\s*x\s*(\d+)`)

// scene reads one scene page and picks the rendition quality asks for.
func (p *PornNerd) scene(ctx context.Context, m member, c card, quality string) (site.File, error) {
	link := m.Root + "videos.php?action=view&id=" + c.id
	doc, err := p.page(ctx, link)
	if err != nil {
		return site.File{}, err
	}
	if t := strings.TrimSpace(doc.Find("h2").First().Text()); t != "" {
		c.title = t
	}
	byURL := map[string]rendition{}
	doc.Find(`a[href$=".mp4"]`).Each(func(_ int, a *goquery.Selection) {
		href := a.AttrOr("href", "")
		h := 0
		if s := sizeLabel.FindStringSubmatch(a.Text()); s != nil {
			h, _ = strconv.Atoi(s[2])
		}
		if r, ok := byURL[href]; !ok || h > r.height {
			byURL[href] = rendition{url: href, height: h}
		}
	})
	if len(byURL) == 0 {
		return site.File{}, errNoVideo
	}
	var all []rendition
	for _, r := range byURL {
		all = append(all, r)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].height > all[j].height })
	pick, label := choose(all, quality)

	base, _ := url.Parse(m.Root)
	ref, err := base.Parse(pick.url)
	if err != nil {
		return site.File{}, err
	}
	ref.Scheme = "https"
	root, _ := url.Parse(m.Root)
	id := postID(root, c.id)
	post := &site.Post{ID: id, Title: c.title, URL: link, Date: c.date}
	name := sceneName(c, label, path.Ext(ref.Path))
	f := site.File{ID: id, Name: name, Size: -1, URL: link, Post: post, Ref: ref.String()}
	if label != "" {
		f.ID += ":" + label
	}
	if err := p.wait(ctx); err == nil {
		if resp, err := p.get(ctx, http.MethodHead, f.Ref); err == nil {
			_ = resp.Body.Close()
			if resp.ContentLength > 0 {
				f.Size = resp.ContentLength
			}
		}
	}
	return f, nil
}

// choose picks the rendition quality names: "" or "best" is the largest,
// "smallest" the smallest, a number the largest at most that tall. Any pick
// but the largest gets a label, which keeps its file apart from the best one.
func choose(all []rendition, quality string) (rendition, string) {
	switch q := strings.ToLower(strings.TrimSpace(quality)); q {
	case "", "best":
		return all[0], ""
	case "smallest":
		r := all[len(all)-1]
		if r == all[0] {
			return r, ""
		}
		return r, labelFor(r)
	default:
		limit, err := strconv.Atoi(strings.TrimSuffix(q, "p"))
		if err != nil {
			return all[0], ""
		}
		for i, r := range all {
			if r.height <= limit {
				if i == 0 {
					return r, ""
				}
				return r, labelFor(r)
			}
		}
		r := all[len(all)-1]
		return r, labelFor(r)
	}
}

func labelFor(r rendition) string {
	if r.height > 0 {
		return strconv.Itoa(r.height) + "p"
	}
	return "small"
}

// sceneName starts with the date and ends with the scene ID, so two scenes
// with the same date and title stay apart.
func sceneName(c card, label, ext string) string {
	parts := []string{}
	if !c.date.IsZero() {
		parts = append(parts, c.date.Format("2006-01-02"))
	}
	if t := strings.TrimSpace(html.UnescapeString(c.title)); t != "" {
		parts = append(parts, t)
	}
	parts = append(parts, c.id)
	name := strings.Join(parts, " - ")
	if label != "" {
		name += " (" + label + ")"
	}
	if ext == "" {
		ext = ".mp4"
	}
	return name + ext
}

func (p *PornNerd) DownloadRequest(_ context.Context, f site.File) (*site.DownloadRequest, error) {
	u, err := url.Parse(f.Ref)
	if err != nil || !p.allowed(u) {
		return nil, fmt.Errorf("pornnerd: no download link for %s", f.ID)
	}
	user, password := p.login()
	req, _ := http.NewRequest(http.MethodGet, f.Ref, nil)
	req.SetBasicAuth(user, password)
	return &site.DownloadRequest{
		URL: f.Ref,
		Headers: http.Header{
			"User-Agent":    {kit.UserAgent},
			"Authorization": {req.Header.Get("Authorization")},
		},
	}, nil
}
