package coomerfans

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/Anastylosis/Spolia/site"
)

func TestResolveSeen(t *testing.T) {
	var mu sync.Mutex
	hits := map[string]int{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.RequestURI()]++
		mu.Unlock()
		switch r.URL.RequestURI() {
		case "/u/onlyfans/369641/u211468182":
			_, _ = w.Write([]byte(creatorPage1))
		case "/u/onlyfans/369641/u211468182?page=2":
			_, _ = w.Write([]byte(creatorPage2))
		case "/p/83817107/369641/onlyfans":
			_, _ = w.Write([]byte(postPageImage))
		case "/p/83817119/369641/onlyfans":
			_, _ = w.Write([]byte(postPageVideo))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	c := &CoomerFans{HTTPClient: ts.Client(), BaseURL: ts.URL}
	const link = "https://coomerfans.com/u/onlyfans/369641/u211468182"

	// Page 1's post is new, page 2's was seen: stop after page 2 without
	// fetching its post.
	hits = map[string]int{}
	album, err := c.Resolve(context.Background(), link, site.Options{Seen: func(id string) bool { return id == "83817119" }})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if hits["/p/83817107/369641/onlyfans"] != 1 || hits["/p/83817119/369641/onlyfans"] != 0 {
		t.Errorf("post page fetches = %v", hits)
	}
	if len(album.PostIDs) != 1 || album.PostIDs[0] != "83817107" || len(album.Files) == 0 {
		t.Errorf("PostIDs = %v, files %d: want only the new post", album.PostIDs, len(album.Files))
	}

	// Everything seen: stop on the first page, with no error.
	hits = map[string]int{}
	album, err = c.Resolve(context.Background(), link, site.Options{Seen: func(string) bool { return true }})
	if err != nil {
		t.Fatalf("Resolve with nothing new: %v", err)
	}
	if len(album.Files) != 0 || hits["/u/onlyfans/369641/u211468182?page=2"] != 0 {
		t.Errorf("files %d, requests %v: want none past page 1", len(album.Files), hits)
	}
}
