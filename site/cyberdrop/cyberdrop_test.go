package cyberdrop

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/Spolia/site/sitetest"
)

func TestMatch(t *testing.T) {
	c := &Cyberdrop{}
	tests := []struct {
		url  string
		want bool
	}{
		{"https://cyberdrop.cr/f/B00W6EWypNyi7", true},
		{"https://www.cyberdrop.cr/f/B00W6EWypNyi7", true},
		{"http://cyberdrop.cr/f/abc_123-XYZ", true},
		{"https://cyberdrop.cr/f/", false},
		{"https://cyberdrop.cr/f/B00W6EWypNyi7/extra", false},
		{"https://cyberdrop.cr/f/B00W6EWypNyi7?video", true},
		{"https://cyberdrop.cr/e/B00W6EWypNyi7", true},
		{"https://cyberdrop.cr/a/AbCd1234", true},
		{"https://cyberdrop.me/a/AbCd1234", true},
		{"https://cyberdrop.cr/x/AbCd1234", false},
		{"https://cyberdrop.cr/a/", false},
		{"https://other.com/f/B00W6EWypNyi7", false},
		{"not a url", false},
	}

	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			if got := c.Match(tt.url); got != tt.want {
				t.Errorf("Match(%q) = %v, want %v", tt.url, got, tt.want)
			}
		})
	}
}

func TestResolve(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/file/info/B00W6EWypNyi7" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("User-Agent") == "" {
			t.Error("expected User-Agent header")
		}
		if err := json.NewEncoder(w).Encode(fileInfo{
			Name: "archive.zip",
			Type: "application/zip",
			Size: 6086744,
			Slug: "B00W6EWypNyi7",
		}); err != nil {
			t.Fatalf("encode response: %v", err)
		}
	}))
	defer ts.Close()

	c := &Cyberdrop{HTTPClient: ts.Client(), BaseURL: "https://cyberdrop.cr", APIURL: ts.URL}
	album, err := c.Resolve(context.Background(), "https://cyberdrop.cr/f/B00W6EWypNyi7", site.Options{})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	sitetest.Album(t, c, album)
	sitetest.StableIDs(t, func() (*site.Album, error) {
		return c.Resolve(context.Background(), "https://cyberdrop.cr/f/B00W6EWypNyi7", site.Options{})
	})

	if album.ID != "B00W6EWypNyi7" {
		t.Errorf("album ID = %q", album.ID)
	}
	if album.Name != "" {
		t.Errorf("single-file album Name = %q, want empty", album.Name)
	}
	if len(album.Files) != 1 {
		t.Fatalf("len(Files) = %d, want 1", len(album.Files))
	}
	if album.Files[0].ID != "B00W6EWypNyi7" {
		t.Errorf("file ID = %q", album.Files[0].ID)
	}
	if album.Files[0].Name != "archive.zip" {
		t.Errorf("file Name = %q", album.Files[0].Name)
	}
	if album.Files[0].Size != 6086744 {
		t.Errorf("file Size = %d", album.Files[0].Size)
	}
}

func TestResolveAlbum(t *testing.T) {
	ts := sitetest.Serve(t, map[string]string{
		"/a/AbCd1234?nojs": `<h1 id="title" title="Summer &amp; Sun">Summer</h1>
			<div class="image-container column"><a class="image" href="/f/one"></a><div class="details">
				<p><span class="name"><a id="file" href="/f/one" title="one.jpg">one.jpg</a></span></p>
				<p class="is-hidden file-size">1053675 B</p><p>1 MB</p></div></div>
			<div class="details"><a id="file" href="/f/one" title="one.jpg">one.jpg</a></div>
			<div class="details"><a id="file" href="/f/two" title="two.mp4">two.mp4</a></div>`,
		"/a/empty?nojs":      `<h1 id="title" title="Empty"></h1>`,
		"/a/changed?nojs":    `<p>something else</p>`,
		"/api/file/auth/one": `{"url":"https://cdn.test/one"}`,
		"/api/file/auth/two": `{"url":"https://cdn.test/two"}`,
	})
	c := &Cyberdrop{HTTPClient: ts.Client(), BaseURL: ts.URL, APIURL: ts.URL}
	ctx := context.Background()
	album, err := c.Resolve(ctx, "https://cyberdrop.cr/a/AbCd1234", site.Options{})
	if err != nil {
		t.Fatal(err)
	}
	sitetest.Contract(t, c, album)
	if album.ID != "AbCd1234" || album.Name != "Summer & Sun" || len(album.Files) != 2 {
		t.Fatalf("album %q %q with %d files", album.ID, album.Name, len(album.Files))
	}
	if f := album.Files[0]; f.Name != "one.jpg" || f.Size != 1053675 {
		t.Errorf("first file = %+v", f)
	}
	if f := album.Files[1]; f.Name != "two.mp4" || f.Size != -1 {
		t.Errorf("second file = %+v", f)
	}
	if _, err := c.Resolve(ctx, "https://cyberdrop.cr/a/empty", site.Options{}); !site.IsNotFound(err) {
		t.Errorf("empty album: %v", err)
	}
	if _, err := c.Resolve(ctx, "https://cyberdrop.cr/a/changed", site.Options{}); !errors.Is(err, site.ErrSiteChanged) {
		t.Errorf("changed page: %v", err)
	}
	if _, err := c.Resolve(ctx, "https://cyberdrop.cr/a/missing", site.Options{}); !site.IsNotFound(err) {
		t.Errorf("missing album: %v", err)
	}
}

func TestResolve_NotFoundErrorBody(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if err := json.NewEncoder(w).Encode(fileInfo{Error: "File not found"}); err != nil {
			t.Fatalf("encode response: %v", err)
		}
	}))
	defer ts.Close()

	c := &Cyberdrop{HTTPClient: ts.Client(), APIURL: ts.URL}
	_, err := c.Resolve(context.Background(), "https://cyberdrop.cr/f/missing", site.Options{})
	if err == nil {
		t.Fatal("expected error")
	}
	if !site.IsNotFound(err) {
		t.Errorf("expected ErrNotFound, got: %v", err)
	}
}

func TestResolve_RateLimited(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer ts.Close()

	c := &Cyberdrop{HTTPClient: ts.Client(), APIURL: ts.URL}
	_, err := c.Resolve(context.Background(), "https://cyberdrop.cr/f/limited", site.Options{})
	if err == nil {
		t.Fatal("expected error")
	}
	if !site.IsRateLimited(err) {
		t.Errorf("expected ErrRateLimited, got: %v", err)
	}
}

func TestResolve_BadURL(t *testing.T) {
	c := &Cyberdrop{}
	_, err := c.Resolve(context.Background(), "https://other.com/nope", site.Options{})
	if err == nil {
		t.Fatal("expected error")
	}
	if !site.IsNotFound(err) {
		t.Errorf("expected ErrNotFound, got: %v", err)
	}
}

func TestDownloadRequest(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/file/auth/B00W6EWypNyi7" {
			http.NotFound(w, r)
			return
		}
		if err := json.NewEncoder(w).Encode(authResponse{
			URL: "https://cdn.test/api/file/d/B00W6EWypNyi7?token=signed",
		}); err != nil {
			t.Fatalf("encode response: %v", err)
		}
	}))
	defer ts.Close()

	c := &Cyberdrop{HTTPClient: ts.Client(), BaseURL: "https://cyberdrop.cr", APIURL: ts.URL}
	req, err := c.DownloadRequest(context.Background(), site.File{ID: "B00W6EWypNyi7", Name: "archive.zip"})
	if err != nil {
		t.Fatalf("DownloadRequest: %v", err)
	}

	if req.URL != "https://cdn.test/api/file/d/B00W6EWypNyi7?token=signed" {
		t.Errorf("URL = %q", req.URL)
	}
	if req.Headers.Get("User-Agent") == "" {
		t.Error("expected User-Agent header")
	}
	if req.Headers.Get("Referer") != "https://cyberdrop.cr/f/B00W6EWypNyi7" {
		t.Errorf("Referer = %q", req.Headers.Get("Referer"))
	}
}

func TestDownloadRequest_NotFoundErrorBody(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if err := json.NewEncoder(w).Encode(authResponse{Error: "Failed to generate signed URL"}); err != nil {
			t.Fatalf("encode response: %v", err)
		}
	}))
	defer ts.Close()

	c := &Cyberdrop{HTTPClient: ts.Client(), APIURL: ts.URL}
	_, err := c.DownloadRequest(context.Background(), site.File{ID: "missing", Name: "x"})
	if err == nil {
		t.Fatal("expected error")
	}
	if !site.IsNotFound(err) {
		t.Errorf("expected ErrNotFound, got: %v", err)
	}
}

func TestDownloadRequest_SiteChanged(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if err := json.NewEncoder(w).Encode(authResponse{}); err != nil {
			t.Fatalf("encode response: %v", err)
		}
	}))
	defer ts.Close()

	c := &Cyberdrop{HTTPClient: ts.Client(), APIURL: ts.URL}
	_, err := c.DownloadRequest(context.Background(), site.File{ID: "missing", Name: "x"})
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestName(t *testing.T) {
	c := &Cyberdrop{}
	if c.Name() != "cyberdrop" {
		t.Errorf("Name() = %q", c.Name())
	}
}

func TestDefaults(t *testing.T) {
	c := &Cyberdrop{}
	if c.Limits().Concurrency != 3 {
		t.Errorf("Limits().Concurrency = %d, want 3", c.Limits().Concurrency)
	}
	if c.Limits().ResolveDelay != 0 {
		t.Errorf("Limits().ResolveDelay = %v, want 0", c.Limits().ResolveDelay)
	}
	if c.Limits().DownloadDelay != time.Second {
		t.Errorf("Limits().DownloadDelay = %v, want 1s", c.Limits().DownloadDelay)
	}
}
