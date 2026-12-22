//go:build integration

package kemono

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/Spolia/site/sitetest"
)

// liveCreator finds a creator with a recent post, so the test never depends
// on one account staying up. SPOLIA_SAMPLE_<NAME> overrides it.
func liveCreator(t *testing.T, name, origin string) string {
	t.Helper()
	if u := sitetest.Sample(t, name, "-"); u != "-" {
		return u
	}
	req, _ := http.NewRequest(http.MethodGet, origin+"/api/v1/posts?o=0", nil)
	req.Header.Set("Accept", "text/css")
	req.Header.Set("User-Agent", agentFor(origin))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("recent posts: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	// Pawchive answers a bare list, Kemono wraps it in {"posts": [...]}.
	var raw json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		t.Fatalf("recent posts: %v", err)
	}
	var posts []postResponse
	if err := json.Unmarshal(raw, &posts); err != nil {
		var wrapped struct {
			Posts []postResponse `json:"posts"`
		}
		_ = json.Unmarshal(raw, &wrapped)
		posts = wrapped.Posts
	}
	if len(posts) == 0 {
		t.Fatal("recent posts: none")
	}
	return fmt.Sprintf("%s/%s/user/%s", origin, posts[0].Service, posts[0].User)
}

func testLive(t *testing.T, name, origin, fileHost string) {
	k := &Kemono{}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	link := liveCreator(t, name, origin)

	first, err := k.fetchPosts(ctx, origin, strings.Split(link, "/")[3], strings.Split(link, "/")[5], 0)
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	onFirst := map[string]bool{}
	for _, p := range first {
		onFirst[p.ID] = true
	}
	// Everything past the first page counts as seen, so only two pages are read.
	album, err := k.Resolve(ctx, link, site.Options{Seen: func(id string) bool { return !onFirst[id] }})
	if err != nil {
		t.Fatalf("Resolve %s: %v", link, err)
	}
	if album.Name == "" || len(album.PostIDs) == 0 {
		t.Fatalf("album %q with %d posts", album.Name, len(album.PostIDs))
	}
	if len(album.Files) == 0 {
		t.Skipf("the creator's newest posts have no files")
	}
	sitetest.Album(t, k, album)

	f := album.Files[0]
	one, err := k.Resolve(ctx, f.URL, site.Options{})
	if err != nil {
		t.Fatalf("Resolve post %s: %v", f.URL, err)
	}
	if len(one.PostIDs) != 1 || one.PostIDs[0] != f.Post.ID || one.Files[0].ID != f.ID {
		t.Errorf("post link gave posts %v, want only %s", one.PostIDs, f.Post.ID)
	}

	// New posts are listed before their files are copied over, so start from
	// the oldest and let one that downloads be enough.
	tried := 0
	for i := len(album.Files) - 1; i >= 0 && tried < 5; i-- {
		tried++
		if code := download(ctx, t, k, album.Files[i], fileHost); code == http.StatusOK || code == http.StatusPartialContent {
			return
		} else if code != http.StatusNotFound {
			t.Fatalf("download answered %d", code)
		}
		time.Sleep(time.Second)
	}
	t.Errorf("none of %d files downloads", tried)
}

// download asks for one byte of the file and returns the status.
func download(ctx context.Context, t *testing.T, k *Kemono, f site.File, fileHost string) int {
	t.Helper()
	req, err := k.DownloadRequest(ctx, f)
	if err != nil {
		t.Fatalf("DownloadRequest: %v", err)
	}
	if !strings.HasPrefix(req.URL, fileHost) {
		t.Errorf("download URL = %q, want it on %s", req.URL, fileHost)
	}
	get, _ := http.NewRequestWithContext(ctx, http.MethodGet, req.URL, nil)
	get.Header = req.Headers
	get.Header.Set("Range", "bytes=0-0")
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(get)
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		t.Skipf("file server unreachable from here (the link is right, the host does not answer): %v", err)
	}
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestIntegration_Kemono(t *testing.T) {
	testLive(t, "kemono", "https://kemono.cr", "https://kemono.cr/data/")
}

func TestIntegration_Coomer(t *testing.T) {
	testLive(t, "coomer", "https://coomer.st", "https://coomer.st/data/")
}

func TestIntegration_Pawchive(t *testing.T) {
	testLive(t, "pawchive", "https://pawchive.pw", "https://file.pawchive.pw/data/")
}
