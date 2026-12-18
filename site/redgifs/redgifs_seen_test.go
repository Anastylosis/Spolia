package redgifs

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Anastylosis/Spolia/site"
)

func TestResolveSeen(t *testing.T) {
	pages := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/auth/temporary":
			writeJSON(t, w, map[string]any{"token": "t"})
		case "/v2/users/jane/search":
			pages++
			if r.URL.Query().Get("page") == "1" {
				writeJSON(t, w, listingResponse{Page: 1, Pages: 2, Gifs: []gifResponse{
					{ID: "new1", CreateDate: 1704240000, UserName: "jane", URLs: gifURLs{HD: "https://media.redgifs.com/New1.mp4"}},
					{ID: "old1", CreateDate: 1704153600, UserName: "jane", URLs: gifURLs{HD: "https://media.redgifs.com/Old1.mp4"}},
				}})
				return
			}
			writeJSON(t, w, listingResponse{Page: 2, Pages: 2, Gifs: []gifResponse{
				{ID: "old2", CreateDate: 1704067200, UserName: "jane", URLs: gifURLs{HD: "https://media.redgifs.com/Old2.mp4"}},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	r := &Redgifs{HTTPClient: ts.Client(), BaseURL: ts.URL, APIBaseURL: ts.URL}
	old := func(id string) bool { return id != "new1" }

	album, err := r.Resolve(context.Background(), "https://www.redgifs.com/users/jane", site.Options{Seen: old})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if pages != 2 || len(album.Files) != 2 {
		t.Errorf("pages %d, files %d: want page 1 kept whole and page 2, all seen, left out", pages, len(album.Files))
	}

	pages = 0
	album, err = r.Resolve(context.Background(), "https://www.redgifs.com/users/jane", site.Options{Seen: func(string) bool { return true }})
	if err != nil || len(album.Files) != 0 || pages != 1 {
		t.Errorf("nothing new: err %v, files %d, pages %d", err, len(album.Files), pages)
	}
}
