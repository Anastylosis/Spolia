package creator

import (
	"context"
	"errors"
	"testing"

	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/Spolia/site/sitetest"
)

const postsPage0 = `{"creator":"Jane","posts":[
  {"id":"p1","title":"Beach","published":"2025-03-05T11:46:07Z","media":[
    {"id":"m1","name":"a.mp4","url":"https://cdn.creator.example/m1.mp4"},
    {"id":"m2","name":"b.jpg","url":"https://cdn.creator.example/m2.jpg"}]},
  {"id":"p2","title":"","published":"","media":[
    {"id":"m3","name":"c.mp4","url":"https://cdn.creator.example/m3.mp4"}]}
]}`

func newTest(t *testing.T) *Creator {
	ts := sitetest.Serve(t, map[string]string{
		"/api/users/jane/posts?o=0":  postsPage0,
		"/api/users/empty/posts?o=0": `{"posts":[]}`,
	})
	return &Creator{HTTPClient: ts.Client(), BaseURL: ts.URL}
}

func TestMatch(t *testing.T) {
	sitetest.Matches(t, &Creator{},
		[]string{"https://creator.example/u/jane", "https://creator.example/u/jane/"},
		[]string{"https://creator.example/u/jane/p/1", "https://example.com/u/jane"})
}

func TestResolve(t *testing.T) {
	c := newTest(t)
	album, err := c.Resolve(context.Background(), "https://creator.example/u/jane", site.Options{})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	sitetest.Contract(t, c, album)
	sitetest.StableIDs(t, func() (*site.Album, error) {
		return c.Resolve(context.Background(), "https://creator.example/u/jane", site.Options{})
	})

	if album.Name != "Jane" || len(album.Files) != 3 || len(album.PostLinks) != 2 {
		t.Fatalf("album = %+v", album)
	}
	if got := album.Files[0].Name; got != "2025-03-05 - Beach - p1 - 01 - a.mp4" {
		t.Errorf("first name = %q", got)
	}
	if got := album.Files[2].Name; got != "p2 - 01 - c.mp4" {
		t.Errorf("undated name = %q", got)
	}
}

func TestResolveSeen(t *testing.T) {
	album, err := newTest(t).Resolve(context.Background(), "https://creator.example/u/jane", site.Options{Seen: func(string) bool { return true }})
	if err != nil {
		t.Fatalf("nothing new must not be an error: %v", err)
	}
	if len(album.Files) != 0 || !album.StoppedEarly {
		t.Errorf("files %d, stopped %v: want none and stopped", len(album.Files), album.StoppedEarly)
	}
}

func TestResolveEmpty(t *testing.T) {
	_, err := newTest(t).Resolve(context.Background(), "https://creator.example/u/empty", site.Options{})
	if !errors.Is(err, site.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}
