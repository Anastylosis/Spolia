package instagram

import (
	"context"
	"testing"

	"github.com/Anastylosis/Spolia/site"
)

func TestResolveSeen(t *testing.T) {
	var sawProfile, sawTimeline bool
	ts := profileServer(t, &sawProfile, &sawTimeline)
	defer ts.Close()
	i := &Instagram{HTTPClient: ts.Client(), BaseURL: ts.URL}
	const link = "https://www.instagram.com/salmahayek/"

	// The first page's posts were all seen: the timeline is never asked for
	// more, and nothing new is not an error.
	album, err := i.Resolve(context.Background(), link, site.Options{Seen: func(id string) bool { return id == "p1" || id == "p2" }})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if sawTimeline || len(album.Files) != 0 {
		t.Errorf("timeline fetched %v, files %d: want neither", sawTimeline, len(album.Files))
	}

	// One new post on the first page: keep paging.
	album, err = i.Resolve(context.Background(), link, site.Options{Seen: func(id string) bool { return id == "p2" }})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if !sawTimeline || len(album.PostIDs) != 3 {
		t.Errorf("timeline fetched %v, PostIDs %v: want the second page read too", sawTimeline, album.PostIDs)
	}
}
