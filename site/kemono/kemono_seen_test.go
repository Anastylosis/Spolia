package kemono

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/Spolia/site/sitetest"
)

// Two full pages and a short one, newest first: posts 150..101, 100..51, 50..1.
func pagedServer(t *testing.T) *Kemono {
	pages := map[string]string{"/api/v1/patreon/user/7/profile": `{"id":"7","name":"Jane","service":"patreon"}`}
	for page := range 3 {
		var posts []postResponse
		for n := 150 - page*pageSize; n > 150-(page+1)*pageSize && n > 0; n-- {
			id := fmt.Sprint(n)
			posts = append(posts, postResponse{ID: id, Title: "t" + id, Published: "2025-01-01T00:00:00",
				File: kemonoFile{Name: id + ".jpg", Path: "/aa/" + id + ".jpg"}})
		}
		if page == 2 {
			posts = posts[:10]
		}
		body, _ := json.Marshal(posts)
		pages[fmt.Sprintf("/api/v1/patreon/user/7/posts?o=%d", page*pageSize)] = string(body)
	}
	ts := sitetest.Serve(t, pages)
	return &Kemono{HTTPClient: ts.Client(), BaseURL: ts.URL}
}

func TestResolveStopsAtSeenPage(t *testing.T) {
	seenUpTo := func(newest int) func(string) bool {
		return func(id string) bool {
			var n int
			_, _ = fmt.Sscan(id, &n)
			return n <= newest
		}
	}
	for _, tt := range []struct {
		name  string
		seen  func(string) bool
		wantN int
	}{
		{"no state", nil, 110},
		{"three new posts", seenUpTo(147), 50}, // first page has unseen posts, second is all seen
		{"nothing new", seenUpTo(150), 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			album, err := pagedServer(t).Resolve(context.Background(), "https://kemono.cr/patreon/user/7", site.Options{Seen: tt.seen})
			if err != nil {
				t.Fatalf("Resolve: %v", err)
			}
			if len(album.Files) != tt.wantN {
				t.Errorf("got %d files, want %d", len(album.Files), tt.wantN)
			}
		})
	}
}
