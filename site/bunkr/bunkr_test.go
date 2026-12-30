package bunkr

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Anastylosis/Spolia/engine"
	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/Spolia/site/sitetest"
)

func TestMatch(t *testing.T) {
	b := &Bunkr{}
	tests := []struct {
		url  string
		want bool
	}{
		{"https://bunkr.cr/a/Z64Hzaqy", true},
		{"https://bunkr.cr/f/ukoESVUMmJ0Fd", true},
		{"https://bunkr.cr/i/abc123", true},
		{"https://bunkr.cr/v/abc123", true},
		{"https://bunkr-albums.io/a/Z64Hzaqy", true},
		{"https://balbums.st/a/Z64Hzaqy", true},
		{"https://bunkr.cr/a/", false},
		{"https://bunkr.cr/x/abc", false},
		{"https://other.test/a/Z64Hzaqy", false},
		{"not a url", false},
		{"https://bunkrr.su/a/Z64Hzaqy", true},
		{"https://bunkr.cr.evil.test/a/Z64Hzaqy", false},

		// File slugs are filenames, so they carry an extension. Rejecting the
		// dot made every direct /f/ URL unroutable.
		{"https://bunkr.cr/f/Happy-Birthday-I-Love-You-SO-Very-Much-IcCuLt2X-iFmghq5S.mp4", true},
		{"https://bunkr.cr/f/clip_720p-aA9rTnNJ.mp4", true},
		{"https://bunkr.cr/v/some.video.name-x1Y2z3.mp4", true},

		// ...but a dot must not let the ID escape its path segment.
		{"https://bunkr.cr/f/..", false},
		{"https://bunkr.cr/f/.", false},
		{"https://bunkr.cr/f/..%2F..%2Fetc%2Fpasswd", false},
		{"https://bunkr.cr/f/a..b", false},
	}
	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			if got := b.Match(tt.url); got != tt.want {
				t.Errorf("Match(%q) = %v, want %v", tt.url, got, tt.want)
			}
		})
	}
}

func TestResolveAlbum(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/a/Z64Hzaqy" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("advanced") != "1" {
			t.Errorf("advanced query = %q, want 1", r.URL.Query().Get("advanced"))
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`
			<html>
				<head><title>Christine/ Mysexylegs | Bunkr</title></head>
				<body>
					<div class="text-subs font-semibold flex text-base sm:text-lg">
						<h1 class="truncate">Christine/ Mysexylegs</h1>
					</div>
					<script>
					window.albumFiles = [
					{
					  id:  57087394 ,
					  name: "b00459db-b71a-472e-a89f-b9ba94264355.mp4",
					  original: "34.mp4",
					  slug: "ukoESVUMmJ0Fd",
					  type: "video/mp4",
					  extension: "Video",
					  size:  431905062 ,
					  timestamp: "10:00:17 29/12/2025",
					  thumbnail: "https://static.scdn.st/thumb.png",
					  cdnEndpoint: "/b00459db-b71a-472e-a89f-b9ba94264355.mp4"
					}
					];
					</script>
				</body>
			</html>`))
	}))
	defer ts.Close()

	b := &Bunkr{HTTPClient: ts.Client(), BaseURL: ts.URL}
	album, err := b.Resolve(context.Background(), "https://bunkr.cr/a/Z64Hzaqy", site.Options{})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	sitetest.Album(t, b, album)
	sitetest.StableIDs(t, func() (*site.Album, error) {
		return b.Resolve(context.Background(), "https://bunkr.cr/a/Z64Hzaqy", site.Options{})
	})

	if album.ID != "Z64Hzaqy" {
		t.Errorf("album ID = %q, want %q", album.ID, "Z64Hzaqy")
	}
	if album.Name != "Christine/ Mysexylegs" {
		t.Errorf("album Name = %q, want %q", album.Name, "Christine/ Mysexylegs")
	}
	if len(album.Files) != 1 {
		t.Fatalf("len(files) = %d, want 1", len(album.Files))
	}
	if album.Files[0].ID != "57087394" {
		t.Errorf("file ID = %q, want %q", album.Files[0].ID, "57087394")
	}
	if album.Files[0].Name != "34.mp4" {
		t.Errorf("file Name = %q, want %q", album.Files[0].Name, "34.mp4")
	}
	if album.Files[0].Size != 431905062 {
		t.Errorf("file Size = %d, want 431905062", album.Files[0].Size)
	}
	if want := ts.URL + "/f/ukoESVUMmJ0Fd"; album.Files[0].URL != want {
		t.Errorf("file URL = %q, want %q", album.Files[0].URL, want)
	}
}

func TestResolveAlbumDecodesDoubleEncodedTitle(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><head><title>Tom&amp;#39;s Album | Bunkr</title></head><body>
			<h1>Tom&amp;#39;s Album</h1>
			<script>window.albumFiles = [{ id: 1 , original: "a.mp4", slug: "s1", size: 10 }];</script>
			</body></html>`))
	}))
	defer ts.Close()

	b := &Bunkr{HTTPClient: ts.Client(), BaseURL: ts.URL}
	album, err := b.Resolve(context.Background(), "https://bunkr.cr/a/abc", site.Options{})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if album.Name != "Tom's Album" {
		t.Errorf("album Name = %q, want %q", album.Name, "Tom's Album")
	}
}

func TestResolveAlbum_Empty(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html><body><h1>Empty</h1></body></html>"))
	}))
	defer ts.Close()

	b := &Bunkr{HTTPClient: ts.Client(), BaseURL: ts.URL}
	_, err := b.Resolve(context.Background(), "https://bunkr.cr/a/empty", site.Options{})
	if err == nil {
		t.Fatal("expected error")
	}
	if !site.IsNotFound(err) {
		t.Errorf("expected ErrNotFound, got: %v", err)
	}
}

func TestResolveFile(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/f/ukoESVUMmJ0Fd" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`
				<html>
					<head><title>34.mp4 | Bunkr</title></head>
					<body>
					<h1>34.mp4</h1>
					<div id="fileTracker" data-file-id="57087394"></div>
				</body>
			</html>`))
	}))
	defer ts.Close()

	b := &Bunkr{HTTPClient: ts.Client(), BaseURL: ts.URL}
	album, err := b.Resolve(context.Background(), "https://bunkr.cr/f/ukoESVUMmJ0Fd", site.Options{})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(album.Files) != 1 {
		t.Fatalf("len(files) = %d, want 1", len(album.Files))
	}
	if album.Files[0].ID != "57087394" {
		t.Errorf("file ID = %q, want 57087394", album.Files[0].ID)
	}
	if album.Files[0].Name != "34.mp4" {
		t.Errorf("file name = %q, want 34.mp4", album.Files[0].Name)
	}
	if want := ts.URL + "/f/ukoESVUMmJ0Fd"; album.Files[0].URL != want {
		t.Errorf("file URL = %q, want %q", album.Files[0].URL, want)
	}
}

func TestDownloadRequest(t *testing.T) {
	ts := bunkrAPIServer(t)
	defer ts.Close()

	b := &Bunkr{
		HTTPClient: ts.Client(),
		BaseURL:    "https://bunkr.cr",
		BridgeURL:  ts.URL + "/api/_001_v2",
		SignURL:    ts.URL + "/sign",
	}
	req, err := b.DownloadRequest(context.Background(), site.File{
		ID:   "57087394",
		Name: "34.mp4",
		Size: 431905062,
		Ref:  "ukoESVUMmJ0Fd",
	})
	if err != nil {
		t.Fatalf("DownloadRequest: %v", err)
	}

	got, err := url.Parse(req.URL)
	if err != nil {
		t.Fatalf("parse URL: %v", err)
	}
	if got.Scheme != "https" || got.Host != "c2ck-b.cdn.cr" || got.Path != "/storage/media/b00459db-b71a-472e-a89f-b9ba94264355.mp4" {
		t.Errorf("download URL = %q", req.URL)
	}
	if got.Query().Get("token") != "signed-token" {
		t.Errorf("token = %q, want signed-token", got.Query().Get("token"))
	}
	if got.Query().Get("ex") != "1782341509" {
		t.Errorf("ex = %q, want 1782341509", got.Query().Get("ex"))
	}
	if got.Query().Get("n") != "34.mp4" {
		t.Errorf("n = %q, want 34.mp4", got.Query().Get("n"))
	}
	if req.Headers.Get("Referer") != "https://bunkr.cr/f/ukoESVUMmJ0Fd" {
		t.Errorf("Referer = %q", req.Headers.Get("Referer"))
	}
}

func TestDownloadRequest_RateLimited(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer ts.Close()

	b := &Bunkr{HTTPClient: ts.Client(), BridgeURL: ts.URL, SignURL: ts.URL + "/sign"}
	_, err := b.DownloadRequest(context.Background(), site.File{ID: "57087394", Name: "34.mp4"})
	if err == nil {
		t.Fatal("expected error")
	}
	if !site.IsRateLimited(err) {
		t.Errorf("expected ErrRateLimited, got: %v", err)
	}
}

func TestName(t *testing.T) {
	b := &Bunkr{}
	if b.Name() != "bunkr" {
		t.Errorf("Name() = %q, want bunkr", b.Name())
	}
}

func TestDefaults(t *testing.T) {
	b := &Bunkr{}
	if b.Limits().Concurrency != 2 {
		t.Errorf("Limits().Concurrency = %d, want 2", b.Limits().Concurrency)
	}
	if b.Limits().ResolveDelay != 5*1e9 {
		t.Errorf("Limits().ResolveDelay = %v, want 5s", b.Limits().ResolveDelay)
	}
	if b.Limits().DownloadDelay != 2*1e9 {
		t.Errorf("Limits().DownloadDelay = %v, want 2s", b.Limits().DownloadDelay)
	}
}

func bunkrAPIServer(t *testing.T) *httptest.Server {
	t.Helper()

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/_001_v2":
			if r.Method != http.MethodPost {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode request body: %v", err)
			}
			if body["id"] != "57087394" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if err := json.NewEncoder(w).Encode(bridgeResponse{
				MediaFiles: "https://c2ck-b.cdn.cr",
				Path:       "/storage/media/b00459db-b71a-472e-a89f-b9ba94264355.mp4",
				Original:   "34.mp4",
			}); err != nil {
				t.Fatalf("encode response: %v", err)
			}
		case "/sign":
			if r.URL.Query().Get("path") != "/storage/media/b00459db-b71a-472e-a89f-b9ba94264355.mp4" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if err := json.NewEncoder(w).Encode(signResponse{
				Token: "signed-token",
				Ex:    1782341509,
			}); err != nil {
				t.Fatalf("encode response: %v", err)
			}
		default:
			http.NotFound(w, r)
		}
	}))
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDownloadRequest_SignerMoved(t *testing.T) {
	const moved = "sign-new.cdn.cr"
	old := strings.TrimSuffix(strings.TrimPrefix(defaultSignURL, "https://"), "/sign")
	for name, tt := range map[string]struct {
		page   string
		status int // of the old signer
		asked  string
		ok     bool
	}{
		"to a new host":   {"const S = 'https://" + moved + "/sign';", 403, "dl.bunkr.cr " + old + " dl.bunkr.cr " + moved, true},
		"not at all":      {`var s = "` + defaultSignURL + `";`, 403, "dl.bunkr.cr " + old + " dl.bunkr.cr", false},
		"to another site": {"const S = 'https://evil.test/sign'; 'https://evil.test/a.cdn.cr/sign'", 403, "dl.bunkr.cr " + old + " dl.bunkr.cr", false},
		"a rate limit":    {"const S = 'https://" + moved + "/sign';", 429, "dl.bunkr.cr " + old, false},
	} {
		t.Run(name, func(t *testing.T) {
			var asked []string
			b := &Bunkr{HTTPClient: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				asked = append(asked, r.URL.Host)
				code, body := 200, tt.page
				switch {
				case r.Method == http.MethodPost:
					body = `{"mediafiles":"https://media.cdn.cr","path":"/storage/v.mp4"}`
				case r.URL.Host == moved:
					body = `{"token":"t","ex":1}`
				case r.URL.Host == old:
					code, body = tt.status, ""
				}
				return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
			})}}
			req, err := b.DownloadRequest(context.Background(), site.File{ID: "1"})
			if got := strings.Join(asked, " "); got != tt.asked {
				t.Errorf("asked %q, want %q", got, tt.asked)
			}
			if !tt.ok {
				if err == nil {
					t.Error("no error")
				}
				return
			}
			if err != nil || !strings.Contains(req.URL, "token=t") {
				t.Fatalf("%v, %v", req, err)
			}
			// The next file goes straight to the new one.
			asked = nil
			if _, err := b.DownloadRequest(context.Background(), site.File{ID: "2"}); err != nil || strings.Join(asked, " ") != "dl.bunkr.cr "+moved {
				t.Errorf("then asked %q, %v", asked, err)
			}
		})
	}
}

func TestResolve_OtherHosts(t *testing.T) {
	const page = `<h1>Clip</h1><a data-file-id="7"></a>`
	defer func(d time.Duration) { hostWait = d }(hostWait)
	hostWait = 20 * time.Millisecond
	for name, tt := range map[string]struct {
		answer map[string]string // by host; without one it cannot be reached
		asked  string
		want   error
		ok     bool
	}{
		"the main one":        {map[string]string{"bunkr.cr": "200"}, "cr", nil, true},
		"the next that works": {map[string]string{"bunkr.cr": "503", "bunkr.si": "silent", "bunkr.ac": "ads", "bunkr.fi": "200"}, "cr si ac ads fi", nil, true},
		"a missing page":      {map[string]string{"bunkr.cr": "404"}, "cr", site.ErrNotFound, false},
		"a rate limit":        {map[string]string{"bunkr.cr": "429"}, "cr", site.ErrRateLimited, false},
		"none":                {nil, "cr si ac fi sk ws", errDown, false},
	} {
		t.Run(name, func(t *testing.T) {
			var asked []string
			b := &Bunkr{HTTPClient: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				asked = append(asked, strings.TrimSuffix(strings.TrimPrefix(r.URL.Host, "bunkr."), ".test"))
				code, h := 200, http.Header{}
				switch a := tt.answer[r.URL.Host]; {
				case r.URL.Host == "ads.test":
				case a == "silent":
					<-r.Context().Done()
					return nil, r.Context().Err()
				case a == "ads":
					code = http.StatusFound
					h.Set("Location", "https://ads.test/")
				case a == "":
					return nil, errDown
				default:
					code, _ = strconv.Atoi(a)
				}
				return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(page)), Header: h, Request: r}, nil
			})}}
			// The link's own host is not one of ours, so it is never asked.
			album, err := b.Resolve(context.Background(), "https://bunkr.zz/f/clip.mp4", site.Options{})
			if got := strings.Join(asked, " "); got != tt.asked {
				t.Errorf("asked %q, want %q", got, tt.asked)
			}
			if !tt.ok {
				if !errors.Is(err, tt.want) {
					t.Errorf("error: %v", err)
				}
				return
			}
			if err != nil || album.Files[0].ID != "7" || album.Files[0].URL != "https://bunkr.cr/f/clip.mp4" {
				t.Fatalf("%+v, %v", album, err)
			}
			last := asked[len(asked)-1]
			asked = nil
			if _, err := b.Resolve(context.Background(), "https://bunkr.cr/f/clip.mp4", site.Options{}); err != nil || strings.Join(asked, " ") != last {
				t.Errorf("then asked %q, %v", asked, err)
			}
		})
	}
}

func TestResolve_SilentHostsCanBeTriedAgain(t *testing.T) {
	defer func(d time.Duration) { hostWait = d }(hostWait)
	hostWait = 5 * time.Millisecond
	b := &Bunkr{HTTPClient: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}}
	if _, err := b.Resolve(context.Background(), "https://bunkr.cr/a/abc", site.Options{}); !engine.IsRetryable(err) {
		t.Error(err)
	}
}

func TestSignSendsThePlainPath(t *testing.T) {
	var got string
	b := &Bunkr{HTTPClient: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		got = r.URL.Query().Get("path")
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"token":"t","ex":1}`)), Header: http.Header{}, Request: r}, nil
	})}}
	u, err := url.Parse("https://media.cdn.cr/storage/Market%20Day%20%C3%A9.mp4")
	if err != nil {
		t.Fatal(err)
	}
	signed, err := b.sign(context.Background(), defaultSignURL, u)
	if err != nil || got != "/storage/Market Day é.mp4" || !strings.HasPrefix(signed, "https://media.cdn.cr/storage/Market%20Day%20%C3%A9.mp4?") {
		t.Errorf("sent %q, got %q, %v", got, signed, err)
	}
}

var errDown = errors.New("cannot be reached")
