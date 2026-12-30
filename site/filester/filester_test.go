package filester

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/Anastylosis/Spolia/engine"
	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/Spolia/site/sitetest"
)

func TestMatch(t *testing.T) {
	f := &Filester{}
	tests := []struct {
		url  string
		want bool
	}{
		{"https://filester.me/f/abc123", true},
		{"https://filester.si/f/abc123", true},
		{"https://www.filester.si/f/abc123", true},
		{"https://filester.me/f/3de7fbc9228bb07f", true},
		{"https://filester.me/f/slug-with-dashes", true},
		{"https://filester.me/f/slug_with_underscores", true},
		{"https://filester.si/d/abc123", true},
		{"https://filester.me/d/bY9qkd1", true},
		{"https://filester.gg/d/caiy6rf", true},
		{"https://filester.gg/f/abc123", true},
		{"https://filester.sh/f/abc123", true},
		{"https://filester.sh/d/abc123", true},
		{"https://filester.me/x/abc123", false},
		{"https://other.com/f/abc123", false},
		{"not a url", false},
		{"HTTPS://filester.me/f/abc123", true},
		{"http://localhost/https://filester.me/f/abc123", false},
	}
	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			if got := f.Match(tt.url); got != tt.want {
				t.Errorf("Match(%q) = %v, want %v", tt.url, got, tt.want)
			}
		})
	}
}

func serveFixture(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := os.ReadFile(path)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write(data)
	}
}

func TestResolve_SinglePage(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/f/testalbum" {
			http.NotFound(w, r)
			return
		}
		// Serve page2 fixture (no pagination link) for any page request
		data, err := os.ReadFile("testdata/album_page2.html")
		if err != nil {
			t.Fatalf("read fixture: %v", err)
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write(data)
	}))
	defer ts.Close()

	f := &Filester{HTTPClient: ts.Client(), BaseURL: ts.URL}
	album, err := f.Resolve(context.Background(), "https://filester.si/f/testalbum", site.Options{})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	sitetest.Album(t, f, album)
	sitetest.StableIDs(t, func() (*site.Album, error) {
		return f.Resolve(context.Background(), "https://filester.si/f/testalbum", site.Options{})
	})

	if album.Name != "Test Album" {
		t.Errorf("album Name = %q, want %q", album.Name, "Test Album")
	}
	if len(album.Files) != 1 {
		t.Fatalf("len(files) = %d, want 1", len(album.Files))
	}
	if album.Files[0].ID != "ghi789" {
		t.Errorf("file ID = %q, want %q", album.Files[0].ID, "ghi789")
	}
	if album.Files[0].Name != "document.pdf" {
		t.Errorf("file Name = %q, want %q", album.Files[0].Name, "document.pdf")
	}
	if album.Files[0].Size != 2048 {
		t.Errorf("file Size = %d, want 2048", album.Files[0].Size)
	}
	if want := ts.URL + "/d/ghi789"; album.Files[0].URL != want {
		t.Errorf("file URL = %q, want %q", album.Files[0].URL, want)
	}
}

func TestExtractTitleAfterRedesign(t *testing.T) {
	for name, page := range map[string]string{
		"h1":    `<html><head><title>x | filester.me</title></head><body><h1 class="text-2xl">sample_folder</h1></body></html>`,
		"title": `<html><head><title>sample_folder | filester.me</title></head><body></body></html>`,
	} {
		doc, err := goquery.NewDocumentFromReader(strings.NewReader(page))
		if err != nil {
			t.Fatal(err)
		}
		if got := extractTitle(doc); got != "sample_folder" {
			t.Errorf("%s: title = %q, want sample_folder", name, got)
		}
	}
}

func TestResolve_Pagination(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/f/testalbum" {
			http.NotFound(w, r)
			return
		}
		page := r.URL.Query().Get("page")
		var fixture string
		switch page {
		case "1", "":
			fixture = "testdata/album_page1.html"
		default:
			fixture = "testdata/album_page2.html"
		}
		data, err := os.ReadFile(fixture)
		if err != nil {
			t.Fatalf("read fixture: %v", err)
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write(data)
	}))
	defer ts.Close()

	f := &Filester{HTTPClient: ts.Client(), BaseURL: ts.URL}
	album, err := f.Resolve(context.Background(), "https://filester.me/f/testalbum", site.Options{})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	if len(album.Files) != 3 {
		t.Fatalf("len(files) = %d, want 3", len(album.Files))
	}

	expected := []struct {
		id   string
		name string
		size int64
	}{
		{"abc123", "photo1.jpg", 1048576},
		{"def456", "video.mp4", 524288000},
		{"ghi789", "document.pdf", 2048},
	}
	for i, e := range expected {
		if album.Files[i].ID != e.id {
			t.Errorf("file[%d].ID = %q, want %q", i, album.Files[i].ID, e.id)
		}
		if album.Files[i].Name != e.name {
			t.Errorf("file[%d].Name = %q, want %q", i, album.Files[i].Name, e.name)
		}
		if album.Files[i].Size != e.size {
			t.Errorf("file[%d].Size = %d, want %d", i, album.Files[i].Size, e.size)
		}
	}
}

func TestResolve_Empty(t *testing.T) {
	ts := httptest.NewServer(serveFixture("testdata/album_empty.html"))
	defer ts.Close()

	f := &Filester{HTTPClient: ts.Client(), BaseURL: ts.URL}
	_, err := f.Resolve(context.Background(), "https://filester.me/f/emptyalbum", site.Options{})
	if err == nil {
		t.Fatal("expected error for empty album")
	}
	if !site.IsNotFound(err) {
		t.Errorf("expected ErrNotFound, got: %v", err)
	}
}

func folderPage(title, body string) string {
	return "<html><head><title>" + title + " | filester.me</title></head><body><h1>" + title + "</h1>" + body + "</body></html>"
}

func folderCard(slug, name string) string {
	return `<a href="/f/` + slug + `" class="subfolder-item"><div class="subfolder-name">` + name + `</div></a>`
}

func fileCard(slug, name string) string {
	return `<div class="file-item" data-name="` + name + `" data-size="10" onclick="window.location.href='/d/` + slug + `'"></div>`
}

func servePages(t *testing.T, pages map[string]string) *Filester {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := pages[strings.TrimPrefix(r.URL.Path, "/f/")+"?"+r.URL.Query().Get("page")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(ts.Close)
	return &Filester{HTTPClient: ts.Client(), BaseURL: ts.URL, delay: time.Millisecond}
}

func TestResolve_Subfolders(t *testing.T) {
	next := `<a href="?page=2">2</a>`
	f := servePages(t, map[string]string{
		// The root has no files of its own.
		"root?1": folderPage("Root", folderCard("one", "One &#43; Two")+folderCard("odd", "a/b")+folderCard("dots", "..")+folderCard("none", "Empty")),
		// A paged folder repeats its subfolders on each page.
		"one?1":  folderPage("One + Two", folderCard("deep", "Deep")+fileCard("f1", "1.mp4")+next),
		"one?2":  folderPage("One + Two", folderCard("deep", "Deep")+fileCard("f2", "2.mp4")),
		"odd?1":  folderPage("a/b", fileCard("f3", "3.mp4")),
		"dots?1": folderPage("..", fileCard("f4", "4.mp4")),
		"none?1": folderPage("Empty", ""),
		// A link back up must not loop, nor a file listed twice repeat.
		"deep?1": folderPage("Deep", folderCard("root", "Root")+fileCard("f5", "1.mp4")+fileCard("f1", "1.mp4")),
	})
	album, err := f.Resolve(context.Background(), "https://filester.me/f/root", site.Options{})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	sitetest.Album(t, f, album)
	if album.Name != "Root" {
		t.Errorf("album Name = %q, want Root", album.Name)
	}
	want := map[string]string{
		"f1": "One + Two", "f2": "One + Two", "f3": "a_b", "f4": "dots", "f5": "One + Two/Deep",
	}
	if len(album.Files) != len(want) {
		t.Errorf("got %d files, want %d", len(album.Files), len(want))
	}
	for _, file := range album.Files {
		if file.Folder != want[file.ID] {
			t.Errorf("%s: Folder = %q, want %q", file.ID, file.Folder, want[file.ID])
		}
	}
}

func TestResolve_OnlyEmptySubfolders(t *testing.T) {
	f := servePages(t, map[string]string{
		"root?1": folderPage("Root", folderCard("none", "Empty")),
		"none?1": folderPage("Empty", ""),
	})
	_, err := f.Resolve(context.Background(), "https://filester.me/f/root", site.Options{})
	if !site.IsNotFound(err) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

// A partial listing would look complete, so a failed subfolder fails the link.
func TestResolve_SubfolderFails(t *testing.T) {
	f := servePages(t, map[string]string{
		"root?1": folderPage("Root", fileCard("f1", "1.mp4")+folderCard("gone", "Gone")),
	})
	if _, err := f.Resolve(context.Background(), "https://filester.me/f/root", site.Options{}); err == nil {
		t.Error("expected an error for a subfolder that cannot be read")
	}
}

func TestResolve_NotFound(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer ts.Close()

	f := &Filester{HTTPClient: ts.Client(), BaseURL: ts.URL}
	_, err := f.Resolve(context.Background(), "https://filester.me/f/missing", site.Options{})
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestResolve_RateLimited(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer ts.Close()

	f := &Filester{HTTPClient: ts.Client(), BaseURL: ts.URL}
	_, err := f.Resolve(context.Background(), "https://filester.me/f/limited", site.Options{})
	if err == nil {
		t.Fatal("expected error")
	}
	if !site.IsRateLimited(err) {
		t.Errorf("expected ErrRateLimited, got: %v", err)
	}
}

func TestResolve_BadURL(t *testing.T) {
	f := &Filester{}
	_, err := f.Resolve(context.Background(), "https://other.com/nope", site.Options{})
	if err == nil {
		t.Fatal("expected error for non-matching URL")
	}
}

func TestDownloadRequest(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/api/public/download" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request body: %v", err)
		}
		if body["file_slug"] != "abc123" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		if err := json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"file":    "0f3c-uuid.mp4",
			"token":   "tok+en/1",
			"server":  "https://fsc1.cdn.test",
		}); err != nil {
			t.Fatalf("encode response: %v", err)
		}
	}))
	defer ts.Close()

	f := &Filester{HTTPClient: ts.Client(), BaseURL: ts.URL, CDNURL: "https://cdn.test"}
	file := site.File{ID: "abc123", Name: "test.txt", Size: 100}

	req, err := f.DownloadRequest(context.Background(), file)
	if err != nil {
		t.Fatalf("DownloadRequest: %v", err)
	}

	if want := "https://fsc1.cdn.test/v2/0f3c-uuid.mp4?token=tok%2Ben%2F1&download=true"; req.URL != want {
		t.Errorf("URL = %q, want %q", req.URL, want)
	}
	if req.Headers.Get("User-Agent") == "" {
		t.Error("expected User-Agent header")
	}
}

func TestDownloadRequest_NoServerFallsBackToCDN(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"file":    "f.mp4",
			"token":   "t",
		})
	}))
	defer ts.Close()

	f := &Filester{HTTPClient: ts.Client(), BaseURL: ts.URL, CDNURL: "https://cdn.test"}
	req, err := f.DownloadRequest(context.Background(), site.File{ID: "x", Name: "x"})
	if err != nil {
		t.Fatalf("DownloadRequest: %v", err)
	}
	if want := "https://cdn.test/v2/f.mp4?token=t&download=true"; req.URL != want {
		t.Errorf("URL = %q, want %q", req.URL, want)
	}
}

func TestDownloadRequest_APIError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if err := json.NewEncoder(w).Encode(map[string]any{
			"success": false,
		}); err != nil {
			t.Fatalf("encode response: %v", err)
		}
	}))
	defer ts.Close()

	f := &Filester{HTTPClient: ts.Client(), BaseURL: ts.URL}
	_, err := f.DownloadRequest(context.Background(), site.File{ID: "bad", Name: "x"})
	if err == nil {
		t.Fatal("expected error for failed API response")
	}
}

func TestDownloadRequest_RateLimited(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer ts.Close()

	f := &Filester{HTTPClient: ts.Client(), BaseURL: ts.URL}
	_, err := f.DownloadRequest(context.Background(), site.File{ID: "x", Name: "x"})
	if err == nil {
		t.Fatal("expected error")
	}
	if !site.IsRateLimited(err) {
		t.Errorf("expected ErrRateLimited, got: %v", err)
	}
}

func TestName(t *testing.T) {
	f := &Filester{}
	if f.Name() != "filester" {
		t.Errorf("Name() = %q", f.Name())
	}
}

func TestDefaults(t *testing.T) {
	f := &Filester{}
	if f.Limits().Concurrency != 3 {
		t.Errorf("Limits().Concurrency = %d, want 3", f.Limits().Concurrency)
	}
	if f.Limits().ResolveDelay != 5*1e9 {
		t.Errorf("Limits().ResolveDelay = %v, want 5s", f.Limits().ResolveDelay)
	}
	if f.Limits().DownloadDelay != 0 {
		t.Errorf("Limits().DownloadDelay = %v, want 0", f.Limits().DownloadDelay)
	}
}

func TestResolve_File(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/d/abc123" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><head><title>clip.mp4 | filester</title>
<meta property="og:title" content="clip.mp4 | filester"></head><body></body></html>`))
	}))
	defer ts.Close()

	f := &Filester{HTTPClient: ts.Client(), BaseURL: ts.URL}
	album, err := f.Resolve(context.Background(), "https://filester.gg/d/abc123", site.Options{})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	sitetest.Album(t, f, album)
	if len(album.Files) != 1 {
		t.Fatalf("got %d files, want 1", len(album.Files))
	}
	got := album.Files[0]
	if got.ID != "abc123" || got.Name != "clip.mp4" || got.URL != ts.URL+"/d/abc123" {
		t.Errorf("file = %+v", got)
	}
}

func TestResolve_FileWithoutName(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><head><title>filester</title></head><body></body></html>`))
	}))
	defer ts.Close()

	f := &Filester{HTTPClient: ts.Client(), BaseURL: ts.URL}
	album, err := f.Resolve(context.Background(), "https://filester.me/d/abc123", site.Options{})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if album.Files[0].Name != "abc123" {
		t.Errorf("name = %q, want the slug", album.Files[0].Name)
	}
}

func TestResolve_FileNotFound(t *testing.T) {
	ts := httptest.NewServer(http.NotFoundHandler())
	defer ts.Close()

	f := &Filester{HTTPClient: ts.Client(), BaseURL: ts.URL}
	_, err := f.Resolve(context.Background(), "https://filester.me/d/abc123", site.Options{})
	if !errors.Is(err, site.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDownloadRequest_OtherHosts(t *testing.T) {
	const good = `{"success":true,"file":"f","token":"t","server":"https://cdn.test"}`
	file := site.File{ID: "x", URL: "https://filester.si/d/x"}
	for name, tt := range map[string]struct {
		status map[string]int // 0 is a host that cannot be reached
		body   string
		asked  string
		want   error
		ok     bool
	}{
		"the link's own host":  {map[string]int{"filester.si": 200}, good, "si", nil, true},
		"the next that works":  {map[string]int{"filester.me": 503, "filester.sh": 200}, good, "si me sh", nil, true},
		"none":                 {nil, good, "si me sh gg", errDown, false},
		"a missing file":       {map[string]int{"filester.si": 404}, good, "si", site.ErrNotFound, false},
		"a rate limit":         {map[string]int{"filester.si": 429}, good, "si", site.ErrRateLimited, false},
		"a refusal":            {map[string]int{"filester.si": 200}, `{"success":false}`, "si", nil, false},
		"a page of a provider": {map[string]int{"filester.si": 200, "filester.me": 200, "filester.sh": 200, "filester.gg": 200}, "<html>blocked", "si me sh gg", nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			var asked []string
			f := &Filester{HTTPClient: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				asked = append(asked, strings.TrimPrefix(r.URL.Host, "filester."))
				code := tt.status[r.URL.Host]
				if code == 0 {
					return nil, errDown
				}
				return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(tt.body)), Header: http.Header{}, Request: r}, nil
			})}}
			req, err := f.DownloadRequest(context.Background(), file)
			if (err == nil) != tt.ok || tt.want != nil && !errors.Is(err, tt.want) {
				t.Errorf("error: %v", err)
			}
			if got := strings.Join(asked, " "); got != tt.asked {
				t.Errorf("asked %q, want %q", got, tt.asked)
			}
			if !tt.ok {
				return
			}
			last := asked[len(asked)-1]
			if got := req.Headers.Get("Referer"); got != "https://filester."+last+"/" {
				t.Errorf("Referer = %q", got)
			}
			// The next file goes straight to the host that worked.
			asked = nil
			if _, err := f.DownloadRequest(context.Background(), file); err != nil || strings.Join(asked, " ") != last {
				t.Errorf("then asked %q, %v", asked, err)
			}
		})
	}
}

func TestDownloadRequest_CancelledAsksNoOther(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	n := 0
	f := &Filester{HTTPClient: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		n++
		cancel()
		return nil, r.Context().Err()
	})}}
	if _, err := f.DownloadRequest(ctx, site.File{ID: "x"}); !errors.Is(err, context.Canceled) || n != 1 {
		t.Errorf("%v after %d requests", err, n)
	}
}

func TestDownloadRequest_SilentHosts(t *testing.T) {
	defer func(d time.Duration) { hostWait = d }(hostWait)
	hostWait = 10 * time.Millisecond
	f := &Filester{HTTPClient: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}}
	_, err := f.DownloadRequest(context.Background(), site.File{ID: "x"})
	if !engine.IsRetryable(err) {
		t.Errorf("the engine would not try this again: %v", err)
	}
}

func TestHostsAreAllMatched(t *testing.T) {
	for _, h := range hosts {
		if !(&Filester{}).Match("https://" + h + "/f/abc") {
			t.Error(h)
		}
	}
}

var errDown = errors.New("cannot be reached")
