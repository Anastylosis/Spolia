package turbo

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/Spolia/site/sitetest"
)

func TestMatch(t *testing.T) {
	tr := &Turbo{}
	tests := []struct {
		url  string
		want bool
	}{
		{"https://turbo.cr/a/_mLcPZ7SPCu", true},
		{"https://turbo.cr/d/l5fbTubNXfPzZ", true},
		{"https://turbo.cr/v/8GQZJdtoY7jKt", true},
		{"https://turbo.cr/embed/8GQZJdtoY7jKt", true},
		{"https://www.turbo.cr/a/abc_123-def", true},
		{"https://turbo.cr/a/", false},
		{"https://turbo.cr/x/abc", false},
		{"https://other.test/a/abc", false},
		{"not a url", false},
		{"https://saint2.su/embed/aB3dE5fG7hJ", true},
		{"https://saint2.cr/a/abc123", true},
		{"https://turbovid.cr/embed/Zx9-Yw8Vu7T", true},
		{"https://simp6.saint2.su/videos/aB3dE5fG7hJ.mp4", true},
		{"https://saint2.su/x/abc", false},
		{"https://notsaint2.su/embed/abc", false},
	}
	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			if got := tr.Match(tt.url); got != tt.want {
				t.Errorf("Match(%q) = %v, want %v", tt.url, got, tt.want)
			}
		})
	}
}

func TestParseSaintURL(t *testing.T) {
	tests := []struct {
		url, kind, id string
	}{
		{"https://saint2.su/embed/aB3dE5fG7hJ", "embed", "aB3dE5fG7hJ"},
		{"https://www.saint2.su/a/abc123", "a", "abc123"},
		{"https://saint.to/d/YUIzZEU1Zkc3aEoubXA0", "d", "aB3dE5fG7hJ"},
		{"https://saint2.cr/d/aB3dE5fG7hJ", "d", "aB3dE5fG7hJ"},
		{"https://simp6.saint2.su/videos/aB3dE5fG7hJ.mp4", "d", "aB3dE5fG7hJ"},
		{"https://saint2.su/data/Zx9-Yw8Vu7T.mp4", "d", "Zx9-Yw8Vu7T"},
		{"https://saint2.su/download.php?file=YUIzZEU1Zkc3aEoubXA0", "d", "aB3dE5fG7hJ"},
		{"https://turbovid.cr/embed/Zx9-Yw8Vu7T", "embed", "Zx9-Yw8Vu7T"},
	}
	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			kind, id, err := parseTurboURL(tt.url)
			if err != nil {
				t.Fatalf("parseTurboURL: %v", err)
			}
			if kind != tt.kind || id != tt.id {
				t.Errorf("got %s/%s, want %s/%s", kind, id, tt.kind, tt.id)
			}
		})
	}
}

func TestResolveAlbum(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/a/testalbum" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`
			<html>
				<head><title>Testing — turbo.cr</title></head>
				<body>
					<h1>Testing</h1>
					<script>const DOMAIN = "turbo.cr";</script>
					<script>
						const FILES = [
							{ id:"f1", name:"cat fails.mp4", size: 62286348 , views: 1 , thumb:"https:\/\/static.test\/f1.jpg", dur: 0  },
							{ id:"f2", name:"Cat \u0026 \u0022dog\u0022 \/ {2}.mp4", size: 193842875 , views: 2 , thumb:"", dur: 0  },

						];
						const watchUrl = f => "/v/" + f.id;
					</script>
				</body>
			</html>`))
	}))
	defer ts.Close()

	tr := &Turbo{HTTPClient: ts.Client(), BaseURL: ts.URL}
	album, err := tr.Resolve(context.Background(), "https://turbo.cr/a/testalbum", site.Options{})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	sitetest.Album(t, tr, album)
	sitetest.StableIDs(t, func() (*site.Album, error) {
		return tr.Resolve(context.Background(), "https://turbo.cr/a/testalbum", site.Options{})
	})

	if album.ID != "testalbum" {
		t.Errorf("album ID = %q, want %q", album.ID, "testalbum")
	}
	if album.Name != "Testing" {
		t.Errorf("album Name = %q, want %q", album.Name, "Testing")
	}
	if len(album.Files) != 2 {
		t.Fatalf("len(files) = %d, want 2", len(album.Files))
	}
	if album.Files[0].ID != "f1" {
		t.Errorf("file[0].ID = %q, want %q", album.Files[0].ID, "f1")
	}
	if album.Files[0].Name != "cat fails.mp4" {
		t.Errorf("file[0].Name = %q, want %q", album.Files[0].Name, "cat fails.mp4")
	}
	if want := `Cat & "dog" / {2}.mp4`; album.Files[1].Name != want {
		t.Errorf("file[1].Name = %q, want %q", album.Files[1].Name, want)
	}
	if album.Files[1].Size != 193842875 {
		t.Errorf("file[1].Size = %d, want %d", album.Files[1].Size, 193842875)
	}
}

func TestResolveAlbum_Empty(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html><body><h1>Empty</h1><script>const FILES = [\n\n  ];</script></body></html>"))
	}))
	defer ts.Close()

	tr := &Turbo{HTTPClient: ts.Client(), BaseURL: ts.URL}
	_, err := tr.Resolve(context.Background(), "https://turbo.cr/a/empty", site.Options{})
	if err == nil {
		t.Fatal("expected error")
	}
	if !site.IsNotFound(err) {
		t.Errorf("expected ErrNotFound, got: %v", err)
	}
}

func TestResolveAlbum_UnknownLayout(t *testing.T) {
	for name, body := range map[string]string{
		"no list":         `<html><body><h1>Album</h1></body></html>`,
		"unreadable list": `<html><body><script>const FILES = [{ key:"f1" }];</script></body></html>`,
	} {
		t.Run(name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(body))
			}))
			defer ts.Close()

			tr := &Turbo{HTTPClient: ts.Client(), BaseURL: ts.URL}
			_, err := tr.Resolve(context.Background(), "https://turbo.cr/a/changed", site.Options{})
			if err == nil {
				t.Fatal("expected error")
			}
			if site.IsNotFound(err) {
				t.Errorf("a changed page should not read as not found: %v", err)
			}
		})
	}
}

func TestResolveAlbum_RateLimited(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer ts.Close()

	tr := &Turbo{HTTPClient: ts.Client(), BaseURL: ts.URL}
	_, err := tr.Resolve(context.Background(), "https://turbo.cr/a/limited", site.Options{})
	if err == nil {
		t.Fatal("expected error")
	}
	if !site.IsRateLimited(err) {
		t.Errorf("expected ErrRateLimited, got: %v", err)
	}
}

func TestResolveFile(t *testing.T) {
	ts := turboSignServer(t, http.StatusOK, signResponse{
		Success:          true,
		URL:              "https://cdn.test/data/f1.mp4?token=abc",
		Filename:         "f1.mp4",
		OriginalFilename: "cat fails.mp4",
	})
	defer ts.Close()

	tr := &Turbo{HTTPClient: ts.Client(), BaseURL: ts.URL}
	album, err := tr.Resolve(context.Background(), "https://turbo.cr/d/f1", site.Options{})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(album.Files) != 1 {
		t.Fatalf("len(files) = %d, want 1", len(album.Files))
	}
	if album.Files[0].Name != "cat fails.mp4" {
		t.Errorf("file name = %q, want %q", album.Files[0].Name, "cat fails.mp4")
	}
	if album.Files[0].Size != -1 {
		t.Errorf("file size = %d, want -1", album.Files[0].Size)
	}
}

func TestDownloadRequest(t *testing.T) {
	ts := turboSignServer(t, http.StatusOK, signResponse{
		Success: true,
		URL:     "https://cdn.test/data/f1.mp4?exp=1&token=abc",
	})
	defer ts.Close()

	tr := &Turbo{HTTPClient: ts.Client(), BaseURL: ts.URL}
	req, err := tr.DownloadRequest(context.Background(), site.File{ID: "f1", Name: "cat fails.mp4"})
	if err != nil {
		t.Fatalf("DownloadRequest: %v", err)
	}

	got, err := url.Parse(req.URL)
	if err != nil {
		t.Fatalf("parse URL: %v", err)
	}
	if got.Scheme != "https" || got.Host != "cdn.test" || got.Path != "/data/f1.mp4" {
		t.Errorf("download URL = %q", req.URL)
	}
	if got.Query().Get("dl") != "1" {
		t.Errorf("dl query = %q, want 1", got.Query().Get("dl"))
	}
	if got.Query().Get("token") != "abc" {
		t.Errorf("token query = %q, want abc", got.Query().Get("token"))
	}
	if req.Headers.Get("User-Agent") == "" {
		t.Error("expected User-Agent header")
	}
	if req.Headers.Get("Referer") != ts.URL+"/d/f1" {
		t.Errorf("Referer = %q, want %q", req.Headers.Get("Referer"), ts.URL+"/d/f1")
	}
}

func TestDownloadRequest_Challenge(t *testing.T) {
	ts := turboSignServer(t, http.StatusOK, signResponse{
		Success: false,
		Error:   "captcha required",
	})
	defer ts.Close()

	tr := &Turbo{HTTPClient: ts.Client(), BaseURL: ts.URL}
	_, err := tr.DownloadRequest(context.Background(), site.File{ID: "f1", Name: "cat fails.mp4"})
	if err == nil {
		t.Fatal("expected error")
	}
	if !site.IsAuthRequired(err) {
		t.Errorf("expected ErrAuthRequired, got: %v", err)
	}
}

func TestName(t *testing.T) {
	tr := &Turbo{}
	if tr.Name() != "turbo" {
		t.Errorf("Name() = %q, want %q", tr.Name(), "turbo")
	}
}

func TestDefaults(t *testing.T) {
	tr := &Turbo{}
	if tr.Limits().Concurrency != 2 {
		t.Errorf("Limits().Concurrency = %d, want 2", tr.Limits().Concurrency)
	}
	if tr.Limits().ResolveDelay != 5*1e9 {
		t.Errorf("Limits().ResolveDelay = %v, want 5s", tr.Limits().ResolveDelay)
	}
	if tr.Limits().DownloadDelay != 2*1e9 {
		t.Errorf("Limits().DownloadDelay = %v, want 2s", tr.Limits().DownloadDelay)
	}
}

func turboSignServer(t *testing.T, status int, response signResponse) *httptest.Server {
	t.Helper()

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sign" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("v") != "f1" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(status)
		if status == http.StatusOK {
			if err := json.NewEncoder(w).Encode(response); err != nil {
				t.Fatalf("encode response: %v", err)
			}
		}
	}))
}
