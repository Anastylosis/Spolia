package host

import (
	"context"
	"errors"
	"testing"

	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/Spolia/site/sitetest"
)

// A real handler keeps pages saved from the site in testdata/, with anything
// personal removed, and loads them here.
const albumPage = `<html><body>
<h1 class="album-title">Trip</h1>
<ul>
  <li class="file" data-id="f1" data-size="3"><span class="name">beach.mp4</span></li>
  <li class="file" data-id="f2" data-folder="Day 2"><span class="name">dunes.jpg</span></li>
</ul></body></html>`

func newTest(t *testing.T) *Host {
	ts := sitetest.Serve(t, map[string]string{
		"/a/abc":       albumPage,
		"/a/locked":    `<html><form class="password-form"></form></html>`,
		"/api/link/f1": `{"url":"https://cdn.host.example/f1?token=x"}`,
		"/api/link/f2": `{"url":"https://cdn.host.example/f2?token=y"}`,
	})
	return &Host{HTTPClient: ts.Client(), BaseURL: ts.URL}
}

func TestMatch(t *testing.T) {
	sitetest.Matches(t, &Host{},
		[]string{"https://host.example/a/abc", "https://HOST.example/a/abc/"},
		[]string{"https://host.example/f/abc", "https://other.example/a/abc"})
}

func TestResolve(t *testing.T) {
	h := newTest(t)
	album, err := h.Resolve(context.Background(), "https://host.example/a/abc", site.Options{})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	sitetest.Contract(t, h, album)
	sitetest.StableIDs(t, func() (*site.Album, error) {
		return h.Resolve(context.Background(), "https://host.example/a/abc", site.Options{})
	})

	if album.Name != "Trip" || len(album.Files) != 2 {
		t.Fatalf("album = %+v", album)
	}
	if f := album.Files[1]; f.Folder != "Day 2" || f.Size != -1 {
		t.Errorf("second file = %+v", f)
	}
}

func TestResolveErrors(t *testing.T) {
	h := newTest(t)
	for u, want := range map[string]error{
		"https://host.example/a/locked": site.ErrAuthRequired,
		"https://host.example/a/gone":   site.ErrNotFound,
	} {
		if _, err := h.Resolve(context.Background(), u, site.Options{}); !errors.Is(err, want) {
			t.Errorf("Resolve(%s) = %v, want %v", u, err, want)
		}
	}
}
