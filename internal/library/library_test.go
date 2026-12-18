package library

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Anastylosis/Spolia/record"
	"github.com/Anastylosis/Spolia/site"
)

func TestLoadDir(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) string {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	write("a/Rainy Day at the Lighthouse.mp4", "12345")
	write("a/cover.jpg", "x")
	renamed := write("b/x1.mp4", "1")
	album := &site.Album{Name: "Trip"}
	if err := record.Write(renamed, record.New("bunkr", album, site.File{Name: "Moonlit Picnic.mp4"}, time.Now())); err != nil {
		t.Fatal(err)
	}

	entries, err := LoadDir(root)
	if err != nil {
		t.Fatalf("LoadDir: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("got %d entries, want 2 videos", len(entries))
	}
	ix := NewIndex(entries, nil)
	if m := ix.Match("Rainy.Day.at.the.Lighthouse.1080p.mp4", 0); m.Verdict != Have {
		t.Errorf("title match verdict = %v", m.Verdict)
	}
	if m := ix.Match("other-name.mp4", 5); m.Verdict != Have {
		t.Errorf("size match verdict = %v", m.Verdict)
	}
	if m := ix.Match("Moonlit Picnic.mp4", 0); m.Verdict != Have {
		t.Errorf("record name match verdict = %v", m.Verdict)
	}
}

func TestInScope(t *testing.T) {
	in := InScope("Jane Example")
	if !in(&Entry{Performers: []string{"jane  example"}}) || in(&Entry{Performers: []string{"Ada"}}) {
		t.Error("InScope compares normalised names")
	}
	if InScope("") != nil {
		t.Error("InScope(\"\") should be nil")
	}
}

func TestLoadCove(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/videos/find" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"totalCount":1,"items":[{"id":7,"title":"Moonlit Picnic","performers":[{"id":1,"name":"Ada Placeholder"}],"files":[{"id":3,"basename":"mp.mp4","size":99}]}]}`))
	}))
	defer ts.Close()

	entries, err := LoadCove(context.Background(), CoveConfig{URL: ts.URL, APIToken: "tok"})
	if err != nil {
		t.Fatalf("LoadCove: %v", err)
	}
	want := Entry{ID: "7", Title: "Moonlit Picnic", Performers: []string{"Ada Placeholder"}, Files: []File{{Basename: "mp.mp4", Size: 99}}}
	if len(entries) != 1 || !reflect.DeepEqual(entries[0], want) {
		t.Errorf("entries = %+v, want %+v", entries, want)
	}
}

func TestLoadStash(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), "findScenes") {
			_, _ = w.Write([]byte(`{"data":{}}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"findScenes":{"count":1,"scenes":[{"id":"5","title":"Rainy Day","performers":[{"name":"Jane Example"}],"files":[{"basename":"rd.mp4","size":12}]}]}}}`))
	}))
	defer ts.Close()

	entries, err := LoadStash(context.Background(), StashConfig{URL: ts.URL})
	if err != nil {
		t.Fatalf("LoadStash: %v", err)
	}
	want := Entry{ID: "5", Title: "Rainy Day", Performers: []string{"Jane Example"}, Files: []File{{Basename: "rd.mp4", Size: 12}}}
	if len(entries) != 1 || !reflect.DeepEqual(entries[0], want) {
		t.Errorf("entries = %+v, want %+v", entries, want)
	}
}
