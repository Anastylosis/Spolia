package simpcity

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/Spolia/site/sitetest"
)

var login = []*http.Cookie{
	{Domain: ".simpcity.cr", Name: "xf_user", Value: "u1"},
	{Domain: ".simpcity.cr", Name: "xf_session", Value: "s1"},
	{Domain: ".other.test", Name: "elsewhere", Value: "no"},
}

func TestMatch(t *testing.T) {
	s := &SimpCity{}
	sitetest.Matches(t, s, []string{
		"https://simpcity.cr/threads/example-model.15/page-9#post-100",
		"https://simpcity.cr/threads/example-model.15/post-100",
		"https://www.simpcity.cr/posts/100/",
		"https://simpcity.su/goto/post?id=100",
		"https://simpcity.cr/threads/example-model.15/",
		"https://simpcity.cr/attachments/photo-jpg.7002/",
		"https://simpcity.cr/data/video/12/12345-abcdef.mp4",
	}, []string{
		"https://simpcity.cr/members/someone.5/",
		"https://simpcity.cr/",
		"https://notsimpcity.cr/posts/100/",
		"ftp://simpcity.cr/posts/100/",
	})
	if !s.Expands("https://simpcity.cr/threads/example-model.15/page-9#post-100") || s.Expands("https://simpcity.cr/attachments/photo-jpg.7002/") {
		t.Error("Expands should take posts, not attachments")
	}
}

func TestPostID(t *testing.T) {
	for raw, want := range map[string]string{
		"https://simpcity.cr/threads/example-model.15/page-9#post-100": "100",
		"https://simpcity.cr/threads/example-model.15/post-100":        "100",
		"https://simpcity.cr/posts/100/":                               "100",
		"https://simpcity.cr/goto/post?id=100":                         "100",
		"https://simpcity.cr/goto/post?id=1x":                          "",
		"https://simpcity.cr/threads/example-model.15/page-9":          "",
	} {
		if got := postID(parse(raw)); got != want {
			t.Errorf("postID(%s) = %q, want %q", raw, got, want)
		}
	}
}

func fixture(t *testing.T) *SimpCity {
	t.Helper()
	page, err := os.ReadFile("testdata/post.html")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Header.Get("Cookie") != "xf_user=u1; xf_session=s1":
			w.WriteHeader(http.StatusForbidden)
		case r.URL.Path == "/posts/100/":
			http.Redirect(w, r, "/threads/example-model.15/page-9", http.StatusMovedPermanently)
		case r.URL.Path == "/threads/example-model.15/page-9":
			_, _ = w.Write(page)
		case r.URL.Path == "/posts/404/":
			http.NotFound(w, r)
		default:
			_, _ = w.Write([]byte(`<html><body><article data-content="post-1"></article></body></html>`))
		}
	}))
	t.Cleanup(ts.Close)
	return &SimpCity{HTTPClient: ts.Client(), BaseURL: ts.URL}
}

func TestExpand(t *testing.T) {
	s := fixture(t)
	exp, err := s.Expand(context.Background(), "https://simpcity.cr/threads/example-model.15/page-9#post-100", site.Options{Cookies: login})
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	if exp.Name != "Example Model" {
		t.Errorf("name = %q", exp.Name)
	}
	want := []string{
		"https://files.test/a/set1",
		"https://videos.test/v/clip2",
		"https://videos.test/e/clip3",
		"https://videos.test/embed/clip4",
		"https://pics.test/img/p1",
	}
	if strings.Join(exp.Links, "\n") != strings.Join(want, "\n") {
		t.Errorf("links:\n%s\nwant:\n%s", strings.Join(exp.Links, "\n"), strings.Join(want, "\n"))
	}

	if exp.Album == nil {
		t.Fatal("no own files")
	}
	var names []string
	for _, f := range exp.Album.Files {
		names = append(names, f.ID+" "+f.Name+" "+f.URL)
	}
	wantFiles := []string{
		"video-12345-abcdef 12345-abcdef.mp4 https://simpcity.cr/data/video/12/12345-abcdef.mp4",
		"attachment-7001 clip-one.mp4 https://simpcity.cr/attachments/clip-one-mp4.7001/",
		"attachment-7002 photo.jpg https://simpcity.cr/attachments/photo-jpg.7002/",
	}
	if strings.Join(names, "\n") != strings.Join(wantFiles, "\n") {
		t.Errorf("files:\n%s\nwant:\n%s", strings.Join(names, "\n"), strings.Join(wantFiles, "\n"))
	}
	sitetest.Album(t, s, exp.Album)

	req, err := s.DownloadRequest(context.Background(), exp.Album.Files[1])
	if err != nil {
		t.Fatal(err)
	}
	if req.URL != s.BaseURL+"/attachments/clip-one-mp4.7001/" || req.Headers.Get("Cookie") != "xf_user=u1; xf_session=s1" {
		t.Errorf("request = %s %v", req.URL, req.Headers)
	}
}

func TestExpandErrors(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	tests := []struct {
		url     string
		cookies []*http.Cookie
		want    error
	}{
		{"https://simpcity.cr/posts/100/", nil, site.ErrAuthRequired},
		{"https://simpcity.cr/posts/100/", []*http.Cookie{{Domain: "simpcity.cr", Name: "xf_user", Value: "stale"}}, site.ErrAuthRequired},
		{"https://simpcity.cr/posts/404/", login, site.ErrNotFound},
		{"https://simpcity.cr/posts/5/", login, site.ErrSiteChanged},
	}
	for _, tt := range tests {
		if _, err := s.Expand(ctx, tt.url, site.Options{Cookies: tt.cookies}); !errors.Is(err, tt.want) {
			t.Errorf("%s: err = %v, want %v", tt.url, err, tt.want)
		}
	}
	if _, err := s.Expand(ctx, "https://simpcity.cr/threads/example-model.15/", site.Options{Cookies: login}); err == nil || !strings.Contains(err.Error(), "one post") {
		t.Errorf("thread: err = %v", err)
	}
}

func TestLoggedOutPage(t *testing.T) {
	ts := sitetest.Serve(t, map[string]string{
		"/posts/100/": `<html><body><div class="blockMessage">You must be logged-in to do that.</div></body></html>`,
	})
	s := &SimpCity{HTTPClient: ts.Client(), BaseURL: ts.URL}
	if _, err := s.Expand(context.Background(), "https://simpcity.cr/posts/100/", site.Options{Cookies: login}); !errors.Is(err, site.ErrAuthRequired) {
		t.Errorf("err = %v", err)
	}
}

func TestResolveAttachment(t *testing.T) {
	s := fixture(t)
	album, err := s.Resolve(context.Background(), "https://simpcity.cr/attachments/photo-jpg.7002/", site.Options{Cookies: login})
	if err != nil {
		t.Fatal(err)
	}
	sitetest.Contract(t, s, album)
	if album.Files[0].Name != "photo.jpg" {
		t.Errorf("name = %q", album.Files[0].Name)
	}
	if _, err := s.Resolve(context.Background(), "https://simpcity.cr/posts/100/", site.Options{Cookies: login}); err == nil {
		t.Error("a post should not resolve")
	}
}
