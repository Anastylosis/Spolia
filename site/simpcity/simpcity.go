// Package simpcity expands a SimpCity forum post into the links it holds,
// which other handlers resolve, and downloads the post's own attachments.
package simpcity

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

	"github.com/PuerkitoBio/goquery"

	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/Spolia/site/kit"
)

func init() { site.Register(&SimpCity{}) }

var (
	hosts = []string{"simpcity.cr", "simpcity.su"}

	postPath       = regexp.MustCompile(`^/posts/(\d+)/?$`)
	threadPostPath = regexp.MustCompile(`^/threads/[^/]+/post-(\d+)/?$`)
	threadPath     = regexp.MustCompile(`^/threads/[^/]+(/page-\d+)?/?$`)
	attachmentPath = regexp.MustCompile(`^/attachments/([^/]+)\.(\d+)/?$`)
	videoPath      = regexp.MustCompile(`^/data/video/\d+/[^/]+$`)
	fragmentPost   = regexp.MustCompile(`^post-(\d+)$`)
	extSuffix      = regexp.MustCompile(`^(.+)-([A-Za-z0-9]{2,4})$`)
)

type SimpCity struct {
	HTTPClient *http.Client
	// BaseURL, when set, replaces the link's own origin; tests point it at a
	// fixture server.
	BaseURL string
}

func (s *SimpCity) Name() string { return "simpcity" }

func (s *SimpCity) Limits() site.Limits {
	return site.Limits{Concurrency: 2, ResolveDelay: 2 * time.Second, DownloadDelay: time.Second}
}

func (s *SimpCity) Match(rawURL string) bool {
	u := parse(rawURL)
	if u == nil {
		return false
	}
	return threadPath.MatchString(u.Path) || isPost(u) || attachmentPath.MatchString(u.Path) || videoPath.MatchString(u.Path)
}

// Expands takes posts, and threads too, to explain that a post is needed.
func (s *SimpCity) Expands(rawURL string) bool {
	u := parse(rawURL)
	return u != nil && (isPost(u) || threadPath.MatchString(u.Path))
}

func (s *SimpCity) Expand(ctx context.Context, rawURL string, opts site.Options) (*site.Expansion, error) {
	u := parse(rawURL)
	if u == nil {
		return nil, fmt.Errorf("simpcity: %w: %s", site.ErrNotFound, rawURL)
	}
	id := postID(u)
	if id == "" {
		return nil, fmt.Errorf("simpcity: a thread link is not supported; give the link of one post (its #post-… link)")
	}
	cookies := kit.CookiesFor(opts.Cookies, u.Hostname())
	if len(cookies) == 0 {
		return nil, fmt.Errorf("simpcity: %w: SimpCity shows posts only when logged in; pass your simpcity cookies with --cookies", site.ErrAuthRequired)
	}
	base := s.base(u)
	c := s.client(base, cookies)
	pageURL := base + "/posts/" + id + "/"
	doc, err := c.HTML(ctx, pageURL)
	if err != nil {
		return nil, err
	}

	post := doc.Find(`article[data-content="post-` + id + `"]`).First()
	if post.Length() == 0 {
		if loggedOut(doc) {
			return nil, fmt.Errorf("simpcity: %w: your SimpCity login was refused; export fresh cookies", site.ErrAuthRequired)
		}
		return nil, fmt.Errorf("simpcity: %w: post %s not in its page", site.ErrSiteChanged, id)
	}
	body := post.Find(".message-body .bbWrapper").First()
	if body.Length() == 0 {
		return nil, fmt.Errorf("simpcity: %w: post %s has no body", site.ErrSiteChanged, id)
	}
	body.Find(".bbCodeBlock--quote").Remove()

	page, _ := url.Parse(pageURL)
	title := strings.TrimSpace(doc.Find("h1.p-title-value").First().Text())
	exp := &site.Expansion{Name: title}
	if exp.Name == "" {
		exp.Name = "post " + id
	}
	album := &site.Album{ID: id, Name: exp.Name, URL: canonical(u, "/posts/"+id+"/"), Kind: site.KindHost}
	ref := refFor(cookies)
	seen := map[string]bool{}
	add := func(raw string) {
		link := absolute(page, raw)
		if link == nil || seen[link.String()] {
			return
		}
		seen[link.String()] = true
		own := isHost(link.Hostname()) || (s.BaseURL != "" && link.Host == page.Host)
		if !own {
			exp.Links = append(exp.Links, link.String())
			return
		}
		if f, ok := ownFile(link, canonical(u, link.Path), ref); ok {
			album.Files = append(album.Files, f)
		}
	}

	scope := body.AddSelection(post.Find(".message-attachments"))
	scope.Find("a[href], iframe, video, video source, img, [data-s9e-mediaembed-src]").Each(func(_ int, sel *goquery.Selection) {
		switch goquery.NodeName(sel) {
		case "a":
			add(sel.AttrOr("href", ""))
		case "img":
			// Only the post's own attachments: other images are smilies or
			// previews whose page the surrounding link already gives.
			for _, a := range []string{"data-url", "data-src", "src"} {
				if v := sel.AttrOr(a, ""); strings.Contains(v, "/attachments/") {
					add(v)
				}
			}
		default:
			for _, a := range []string{"src", "data-src", "data-s9e-mediaembed-src"} {
				if v := sel.AttrOr(a, ""); v != "" && v != "about:blank" {
					add(v)
				}
			}
		}
	})
	if len(album.Files) > 0 {
		exp.Album = album
	}
	if len(exp.Links) == 0 && len(album.Files) == 0 {
		return nil, fmt.Errorf("simpcity: %w: no links in post %s", site.ErrNotFound, id)
	}
	return exp, nil
}

// Resolve takes one attachment or video link. A post is expanded, never
// resolved.
func (s *SimpCity) Resolve(_ context.Context, rawURL string, opts site.Options) (*site.Album, error) {
	u := parse(rawURL)
	if u == nil || s.Expands(rawURL) {
		return nil, fmt.Errorf("simpcity: %w: %s", site.ErrNotFound, rawURL)
	}
	cookies := kit.CookiesFor(opts.Cookies, u.Hostname())
	if len(cookies) == 0 {
		return nil, fmt.Errorf("simpcity: %w: pass your simpcity cookies with --cookies", site.ErrAuthRequired)
	}
	link, _ := url.Parse(s.base(u) + u.Path)
	f, ok := ownFile(link, canonical(u, u.Path), refFor(cookies))
	if !ok {
		return nil, fmt.Errorf("simpcity: %w: %s", site.ErrNotFound, rawURL)
	}
	return &site.Album{ID: f.ID, Name: f.Name, URL: f.URL, Kind: site.KindHost, Files: []site.File{f}}, nil
}

func (s *SimpCity) DownloadRequest(_ context.Context, file site.File) (*site.DownloadRequest, error) {
	var ref fileRef
	if err := json.Unmarshal([]byte(file.Ref), &ref); err != nil || ref.URL == "" {
		return nil, fmt.Errorf("simpcity: no download link for %s", file.ID)
	}
	u, err := url.Parse(ref.URL)
	if err != nil {
		return nil, fmt.Errorf("simpcity: bad download link for %s", file.ID)
	}
	return &site.DownloadRequest{
		URL: ref.URL,
		Headers: http.Header{
			"User-Agent": {kit.UserAgent},
			"Referer":    {u.Scheme + "://" + u.Host + "/"},
			"Cookie":     {ref.Cookie},
		},
	}, nil
}

// fileRef is File.Ref: the download link and the login it needs. Ref is
// never shown or written to disk.
type fileRef struct {
	URL    string `json:"u"`
	Cookie string `json:"c"`
}

func refFor(cookies []*http.Cookie) string {
	parts := make([]string, 0, len(cookies))
	for _, c := range cookies {
		parts = append(parts, c.Name+"="+c.Value)
	}
	return strings.Join(parts, "; ")
}

// ownFile turns an attachment or a forum-hosted video into a file; link is
// where it downloads from, public its link on the real site.
func ownFile(link *url.URL, public, cookie string) (site.File, bool) {
	ref, _ := json.Marshal(fileRef{URL: link.String(), Cookie: cookie})
	if m := attachmentPath.FindStringSubmatch(link.Path); m != nil {
		name := m[1]
		if e := extSuffix.FindStringSubmatch(name); e != nil {
			name = e[1] + "." + e[2]
		}
		return site.File{ID: "attachment-" + m[2], Name: name, Size: -1, URL: public, Ref: string(ref)}, true
	}
	if videoPath.MatchString(link.Path) {
		name := path.Base(link.Path)
		return site.File{ID: "video-" + strings.TrimSuffix(name, path.Ext(name)), Name: name, Size: -1, URL: public, Ref: string(ref)}, true
	}
	return site.File{}, false
}

func (s *SimpCity) client(base string, cookies []*http.Cookie) *kit.Client {
	return &kit.Client{
		Site: s.Name(),
		HTTP: s.HTTPClient,
		Header: http.Header{
			"Referer": {base + "/"},
			"Cookie":  {refFor(cookies)},
		},
	}
}

func (s *SimpCity) base(u *url.URL) string {
	if s.BaseURL != "" {
		return strings.TrimRight(s.BaseURL, "/")
	}
	return "https://" + u.Host
}

// canonical is a path on the site the link names, for File.URL.
func canonical(u *url.URL, p string) string {
	return "https://" + u.Host + p
}

func loggedOut(doc *goquery.Document) bool {
	if doc.Find(`form[action$="/login/login"]`).Length() > 0 {
		return true
	}
	text := doc.Find(".blockMessage").Text()
	return strings.Contains(text, "must be logged-in") || strings.Contains(text, "must be registered")
}

func parse(rawURL string) *url.URL {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return nil
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	if !isHost(host) {
		return nil
	}
	u.Host = host
	return u
}

func isHost(host string) bool {
	host = strings.TrimPrefix(strings.ToLower(host), "www.")
	for _, h := range hosts {
		if host == h {
			return true
		}
	}
	return false
}

func isPost(u *url.URL) bool { return postID(u) != "" }

// postID reads /posts/<id>/, /threads/<slug>/post-<id>, /goto/post?id=<id>,
// and a thread page with #post-<id>.
func postID(u *url.URL) string {
	if m := postPath.FindStringSubmatch(u.Path); m != nil {
		return m[1]
	}
	if m := threadPostPath.FindStringSubmatch(u.Path); m != nil {
		return m[1]
	}
	if strings.TrimSuffix(u.Path, "/") == "/goto/post" {
		if id := u.Query().Get("id"); id != "" && strings.Trim(id, "0123456789") == "" {
			return id
		}
	}
	if threadPath.MatchString(u.Path) {
		if m := fragmentPost.FindStringSubmatch(u.Fragment); m != nil {
			return m[1]
		}
	}
	return ""
}

// absolute resolves a link from the post against its page and unwraps the
// forum's link and image proxies; nil for anything that is not a web link.
func absolute(page *url.URL, raw string) *url.URL {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.HasPrefix(raw, "#") {
		return nil
	}
	u, err := page.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return nil
	}
	if (u.Host == page.Host || isHost(u.Hostname())) && strings.HasSuffix(u.Path, "/proxy.php") {
		inner := u.Query().Get("link")
		if inner == "" {
			inner = u.Query().Get("image")
		}
		return absolute(page, inner)
	}
	u.Fragment = ""
	return u
}
