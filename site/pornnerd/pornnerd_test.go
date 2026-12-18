package pornnerd

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/Spolia/site/sitetest"
)

const (
	testUser = "member"
	testPass = "s3cret-pass"
)

func listPage(cards ...string) string {
	var b strings.Builder
	b.WriteString(`<html><body><div class="container">`)
	for _, c := range cards {
		parts := strings.SplitN(c, "|", 3) // id|title|date
		fmt.Fprintf(&b, `<div class="well"><a href="videos.php?action=view&id=%[1]s"><img src="x.jpg"></a>
<h5><a href="videos.php?action=view&id=%[1]s" title="%[2]s">%[2]s</a></h5><div class="time">10:00</div><div class="date">%[3]s</div></div>`, parts[0], parts[1], parts[2])
	}
	b.WriteString(`</div></body></html>`)
	return b.String()
}

func scenePage(title string, links ...string) string {
	return `<html><body><h2>` + title + `</h2><p><b>Download MP4:</b>` + strings.Join(links, " | ") + `</p></body></html>`
}

type fake struct {
	ts       *httptest.Server
	mu       sync.Mutex
	requests []string
}

func newFake(t *testing.T, pages map[string]string) *fake {
	f := &fake{}
	f.ts = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, r.Method+" "+r.URL.RequestURI())
		f.mu.Unlock()
		if u, p, ok := r.BasicAuth(); !ok || u != testUser || p != testPass {
			w.Header().Set("WWW-Authenticate", `Basic realm="RESTRICTED"`)
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		if strings.HasSuffix(r.URL.Path, ".mp4") {
			w.Header().Set("Content-Length", "1234")
			if r.Method == http.MethodGet {
				_, _ = w.Write(make([]byte, 1234))
			}
			return
		}
		body, ok := pages[r.URL.RequestURI()]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(f.ts.Close)
	return f
}

func (f *fake) handler() *PornNerd {
	p := &PornNerd{HTTPClient: f.ts.Client(), Pace: -1, Network: []member{
		{"Test Site", f.ts.URL + "/members/new/"},
	}}
	p.SetLogin(testUser, testPass)
	return p
}

func standardPages() map[string]string {
	return map[string]string{
		"/members/new/videos.php?p=1": listPage("30|Newest Scene|12/17/2026", "29|1|12/10/2026"),
		"/members/new/videos.php?p=2": listPage("28|Older &amp; Better|11/01/2026"),
		"/members/new/videos.php?p=3": listPage(),
		"/members/new/videos.php?action=view&id=30": scenePage("Newest Scene",
			`<a href="/members/content/n30/video/n30.mp4"> 1920x1080 (Large)</a>`,
			`<a href="/members/content/n30/video/n30.mp4"> 1280x720 (Medium)</a>`,
			`<a href="/members/content/n30/video/n30_mob.mp4">640x360 (Mobile)</a>`),
		"/members/new/videos.php?action=view&id=29": scenePage("1", `<a href="/members/content/n29/video/n29.mp4"> 856x480 </a>`),
		"/members/new/videos.php?action=view&id=28": scenePage("Older &amp; Better", `<a href="/members/content/n28/video/n28.mp4"> 856x480 </a>`),
	}
}

func TestResolveSite(t *testing.T) {
	f := newFake(t, standardPages())
	p := f.handler()
	link := f.ts.URL + "/members/new/"
	album, err := p.Resolve(context.Background(), link, site.Options{})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	sitetest.Contract(t, p, album)
	sitetest.StableIDs(t, func() (*site.Album, error) { return p.Resolve(context.Background(), link, site.Options{}) })

	if album.Name != "Test Site" || album.Kind != site.KindStudio || len(album.Files) != 3 {
		t.Fatalf("album %q kind %v with %d files", album.Name, album.Kind, len(album.Files))
	}
	first := album.Files[0]
	if first.Name != "2026-12-17 - Newest Scene - 30.mp4" || !strings.HasSuffix(first.Ref, "/n30.mp4") || first.Size != 1234 {
		t.Errorf("first file = %+v", first)
	}
	if album.Files[1].Name != "2026-12-10 - 1 - 29.mp4" {
		t.Errorf("a bare-number title keeps the ID apart: %q", album.Files[1].Name)
	}
	if album.Files[2].Post.Title != "Older & Better" {
		t.Errorf("entities in titles: %q", album.Files[2].Post.Title)
	}
}

func TestQuality(t *testing.T) {
	f := newFake(t, standardPages())
	p := f.handler()
	link := f.ts.URL + "/members/new/videos.php?action=view&id=30"
	for q, want := range map[string]string{
		"":         "n30.mp4",
		"720":      "n30_mob.mp4", // the 720p label points at the 1080p file, so 720 falls to 360
		"smallest": "n30_mob.mp4",
		"2160":     "n30.mp4",
	} {
		album, err := p.Resolve(context.Background(), link, site.Options{Quality: q})
		if err != nil {
			t.Fatalf("quality %q: %v", q, err)
		}
		got := album.Files[0]
		if !strings.HasPrefix(got.Name, "2026-12-17 - Newest Scene - 30") {
			t.Errorf("a single scene is named as in a whole-site run, got %q", got.Name)
		}
		if !strings.HasSuffix(got.Ref, "/"+want) {
			t.Errorf("quality %q picked %s", q, got.Ref)
		}
		if want != "n30.mp4" && (!strings.HasSuffix(got.ID, ":360p") || !strings.Contains(got.Name, "(360p)")) {
			t.Errorf("quality %q: a smaller rendition needs its own ID and name, got %q / %q", q, got.ID, got.Name)
		}
	}
}

func TestSeenStopsPaging(t *testing.T) {
	f := newFake(t, standardPages())
	p := f.handler()
	seen := func(id string) bool { return !strings.HasSuffix(id, ":30") }
	album, err := p.Resolve(context.Background(), f.ts.URL+"/members/new/", site.Options{Seen: seen})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(album.Files) != 1 || !album.StoppedEarly {
		t.Errorf("files %d, stopped %v: want only the new scene", len(album.Files), album.StoppedEarly)
	}
	for _, r := range f.requests {
		if strings.Contains(r, "id=29") || strings.Contains(r, "p=3") {
			t.Errorf("fetched %s, which an early stop should skip", r)
		}
	}
}

func TestLoginStaysHome(t *testing.T) {
	f := newFake(t, standardPages())
	p := f.handler()

	var leaked bool
	other := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			leaked = true
		}
	}))
	defer other.Close()
	if _, err := p.DownloadRequest(context.Background(), site.File{ID: "x", Ref: other.URL + "/a.mp4"}); err == nil {
		t.Error("DownloadRequest built a request with the login for a foreign host")
	}
	if _, err := p.DownloadRequest(context.Background(), site.File{ID: "x", Ref: strings.Replace(f.ts.URL, "https", "http", 1) + "/a.mp4"}); err == nil {
		t.Error("DownloadRequest would send the login over plain http")
	}
	resp, err := p.get(context.Background(), http.MethodGet, other.URL+"/")
	if err == nil {
		_ = resp.Body.Close()
	}
	if err == nil || leaked {
		t.Errorf("get to a foreign host: err %v, leaked %v", err, leaked)
	}

	album, _ := p.Resolve(context.Background(), f.ts.URL+"/members/new/", site.Options{})
	for _, file := range album.Files {
		for _, s := range []string{file.ID, file.Name, file.URL, file.Ref, file.Post.URL} {
			if strings.Contains(s, testPass) || strings.Contains(s, testUser+":") {
				t.Errorf("login in %q", s)
			}
		}
	}
}

func TestErrors(t *testing.T) {
	f := newFake(t, map[string]string{
		"/members/new/videos.php?p=1":              `<html><body>There are no videos for this site.</body></html>`,
		"/members/new/videos.php?action=view&id=1": `<html><body><h2></h2></body></html>`,
	})
	p := f.handler()
	if _, err := p.Resolve(context.Background(), f.ts.URL+"/members/new/", site.Options{}); !errors.Is(err, site.ErrNotFound) {
		t.Errorf("empty site: err = %v, want ErrNotFound", err)
	}
	if _, err := p.Resolve(context.Background(), f.ts.URL+"/members/new/videos.php?action=view&id=1", site.Options{}); !errors.Is(err, site.ErrNotFound) {
		t.Errorf("a scene the site no longer offers: err = %v, want ErrNotFound", err)
	}
	p.SetLogin(testUser, "wrong")
	if _, err := p.Resolve(context.Background(), f.ts.URL+"/members/new/", site.Options{}); !errors.Is(err, site.ErrAuthRequired) || strings.Contains(err.Error(), "wrong") {
		t.Errorf("bad login: err = %v", err)
	}
	p.SetLogin("", "")
	if _, err := p.Resolve(context.Background(), f.ts.URL+"/members/new/", site.Options{}); !errors.Is(err, site.ErrAuthRequired) {
		t.Errorf("no login: err = %v", err)
	}
}

func TestMatch(t *testing.T) {
	sitetest.Matches(t, &PornNerd{},
		[]string{
			"https://www.wickedsexymelanie.com/members/new/",
			"http://wickedsexymelanie.com/",
			"https://www.wickedsexymelanie.com/members/new/videos.php?action=view&id=2715",
			"https://www.pornnerdnetwork.com/members/IvoryCane/",
			"https://www.aggressivepass.com/members/AshOnFire/videos.html",
		},
		[]string{
			"https://www.pornnerdnetwork.com/members/NoSuchSite/",
			"https://www.pornnerdnetwork.com/",
			"https://evil.example/www.wickedsexymelanie.com/",
			"https://wickedsexymelanie.com.evil.example/",
		})
}

func TestPostID(t *testing.T) {
	for root, want := range map[string]string{
		"https://www.wickedsexymelanie.com/members/new/":     "wickedsexymelanie.com:7",
		"https://www.pornnerdnetwork.com/members/IvoryCane/": "pornnerdnetwork.com/IvoryCane:7",
		"https://www.aggressivepass.com/members/AshOnFire/":  "aggressivepass.com/AshOnFire:7",
	} {
		u, _ := url.Parse(root)
		if got := postID(u, "7"); got != want {
			t.Errorf("postID(%s) = %q, want %q", root, got, want)
		}
	}
}

func galleryPages() map[string]string {
	pages := standardPages()
	pages["/members/new/galleries.php?p=1"] = `<html><body><a href='?action=show_gallery&id=1'>x</a><a href='?action=show_gallery&id=2'>y</a></body></html>`
	pages["/members/new/galleries.php?p=2"] = `<html><body></body></html>`
	for _, id := range []string{"1", "2"} {
		pages["/members/new/galleries.php?action=show_gallery&id="+id] = `<html><body>` +
			`<a href='?action=show_pic&id=` + id + `&n=0'><img src='../content_pics/` + id + `/thumbnails/tnHD 10.jpg'></a>` +
			`<a href='?action=show_pic&id=` + id + `&n=1'><img src='../content_pics/` + id + `/thumbnails/tnHD 11.jpg'></a>` +
			`<img src='images/logo.png'></body></html>`
	}
	return pages
}

func TestGalleries(t *testing.T) {
	f := newFake(t, galleryPages())
	p := f.handler()
	link := f.ts.URL + "/members/new/"

	album, err := p.Resolve(context.Background(), link, site.Options{Types: []string{"image"}})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	sitetest.Album(t, p, album)
	if len(album.Files) != 4 {
		t.Fatalf("got %d files, want 4 photos", len(album.Files))
	}
	ph := album.Files[0]
	if ph.Folder != "Photos/1" || ph.Name != "HD 10.jpg" || !strings.HasSuffix(ph.Ref, "/members/content_pics/1/HD%2010.jpg") {
		t.Errorf("photo = %+v", ph)
	}
	for _, r := range f.requests {
		if strings.Contains(r, "videos.php") {
			t.Errorf("--type image still listed videos: %s", r)
		}
	}

	f.requests = nil
	seen := func(id string) bool { return strings.HasSuffix(id, ":g1") }
	album, err = p.Resolve(context.Background(), link, site.Options{Types: []string{"image"}, Seen: seen})
	if err != nil {
		t.Fatalf("Resolve with seen: %v", err)
	}
	if len(album.Files) != 2 || album.Files[0].Folder != "Photos/2" {
		t.Errorf("seen set 1: files %d", len(album.Files))
	}
	for _, r := range f.requests {
		if strings.Contains(r, "show_gallery&id=1") {
			t.Errorf("opened a set fetched before: %s", r)
		}
	}

	all, err := p.Resolve(context.Background(), link, site.Options{})
	if err != nil || len(all.Files) != 7 {
		t.Errorf("videos and photos together: %d files, %v", len(all.Files), err)
	}
}

func TestPhotosOnlySite(t *testing.T) {
	pages := galleryPages()
	pages["/members/new/videos.php?p=1"] = `<html><body>There are no videos for this site.</body></html>`
	f := newFake(t, pages)
	album, err := f.handler().Resolve(context.Background(), f.ts.URL+"/members/new/", site.Options{})
	if err != nil || len(album.Files) != 4 {
		t.Errorf("a site with photos only: %v, %d files", err, len(album.Files))
	}
}
