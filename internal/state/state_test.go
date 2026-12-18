package state

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/Anastylosis/Spolia/site"
)

func TestState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spolia", "state.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()

	album := &site.Album{ID: "a"}
	f := site.File{ID: "f1", Size: 3, Post: &site.Post{ID: "p1"}}
	if d.Fetched("x", "f1") || d.PostSeen("x", "https://x/a", "p1") {
		t.Fatal("empty state reports a fetch")
	}
	if err := d.Record("https://x/a", "x", album, f, "/tmp/f1", Downloaded); err != nil {
		t.Fatal(err)
	}
	if !d.Fetched("x", "f1") || d.Fetched("y", "f1") {
		t.Error("Fetched does not reflect the record")
	}

	link := "https://x/a"
	if d.CleanSince("x", link, "") {
		t.Error("a link never run is not clean")
	}
	if err := d.Begin("x", link, ""); err != nil {
		t.Fatal(err)
	}
	if d.CleanSince("x", link, "") {
		t.Error("a running link is not clean")
	}
	if d.PostSeen("x", link, "p1") {
		t.Error("a post counts as seen only once a run of its link finished")
	}
	if err := d.Finish("x", link, []string{"p1", "p2"}); err != nil {
		t.Fatal(err)
	}
	if !d.PostSeen("x", link, "p2") || d.PostSeen("x", "https://x/other", "p2") {
		t.Error("PostSeen is per link")
	}
	if !d.CleanSince("x", link, "") || d.CleanSince("x", link, "type=video") {
		t.Error("a finished link is clean for its own filters only")
	}
	_ = d.Begin("x", link, "")
	if d.CleanSince("x", link, "") {
		t.Error("an interrupted rerun leaves the link unclean")
	}
}

func TestDeadLinks(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	for want := 1; want <= 3; want++ {
		runs, since, err := d.LinkNotFound("x", "https://x/a")
		if err != nil || runs != want || since.IsZero() {
			t.Fatalf("run %d: runs %d since %v err %v", want, runs, since, err)
		}
	}
	if err := d.LinkFound("x", "https://x/a"); err != nil {
		t.Fatal(err)
	}
	if runs, _, _ := d.LinkNotFound("x", "https://x/a"); runs != 1 {
		t.Errorf("after the link worked again: runs %d, want 1", runs)
	}
}

func TestConcurrentWriters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	a, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i, d := range []*DB{a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := range 50 {
				f := site.File{ID: string(rune('a'+i)) + string(rune('0'+n%10)) + string(rune('0'+n/10))}
				if err := d.Record("l", "x", &site.Album{}, f, "p", Downloaded); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
	_ = a.Close()
	_ = b.Close()
}

func TestReadOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "none", "state.db")
	d, err := OpenReadOnly(path)
	if err != nil {
		t.Fatal(err)
	}
	if d.Fetched("x", "f") {
		t.Error("missing state reports a fetch")
	}
	if err := d.Record("l", "x", &site.Album{}, site.File{ID: "f"}, "p", Downloaded); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Error("a read-only open created the state directory")
	}
}
