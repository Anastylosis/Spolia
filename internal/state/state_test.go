package state

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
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

func TestFollows(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if err := d.Follow("https://x/a", "https://x/a"); err != nil {
		t.Fatal(err)
	}
	if err := d.Follow("https://x/b", "https://x/b password=p"); err != nil {
		t.Fatal(err)
	}
	_ = d.Follow("https://x/a", "https://x/a password=new")
	_ = d.Begin("x", "https://x/a", "")
	_ = d.Finish("x", "https://x/a", nil)
	_, _, _ = d.LinkNotFound("x", "https://x/b")

	f, err := d.Follows()
	if err != nil || len(f) != 2 {
		t.Fatalf("follows: %v %v", f, err)
	}
	if f[0].Line != "https://x/a password=new" || f[0].LastDone.IsZero() || f[1].NotFoundRuns != 1 {
		t.Errorf("follows = %+v", f)
	}
	if ok, _ := d.Unfollow("https://x/a"); !ok {
		t.Error("unfollow of a followed link reports false")
	}
	if ok, _ := d.Unfollow("https://x/zzz"); ok {
		t.Error("unfollow of an unknown link reports true")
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

func TestReadOnlyLeavesNothingBehind(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_ = d.Close()
	before, _ := os.ReadFile(path)
	if d, err = OpenReadOnly(path); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Follows(); err != nil {
		t.Error(err)
	}
	_ = d.Close()
	after, _ := os.ReadFile(path)
	if files, _ := os.ReadDir(dir); len(files) != 1 || string(before) != string(after) {
		t.Errorf("left %v", files)
	}

	if err := os.WriteFile(path, []byte("this is no database, however long it is"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenReadOnly(path); err == nil {
		t.Error("opened garbage")
	}
}

func TestSetAsideAndPutBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("others can read the album passwords: %v %v", info.Mode(), err)
	}
	const u = "https://x/a"
	line := u + " password=p"
	if err := d.Follow(u, line); err != nil {
		t.Fatal(err)
	}
	f, _ := d.Follows()
	old := f[0]
	old.Line = u
	if err := d.SetAside(old); !errors.Is(err, ErrChanged) {
		t.Errorf("a link that changed was set aside: %v", err)
	}
	if a, _ := d.SetAsides(); len(a) != 0 {
		t.Errorf("a failed SetAside left %+v", a)
	}
	if err := d.SetAside(f[0]); err != nil {
		t.Fatal(err)
	}
	if err := d.FollowNew(u); !errors.Is(err, ErrChanged) {
		t.Errorf("FollowNew over a link that can be put back: %v", err)
	}
	a, err := d.SetAsides()
	if err != nil || len(a) != 1 || a[0].Line != line || a[0].Removed.IsZero() {
		t.Fatalf("%+v %v", a, err)
	}
	if err := d.PutBack(a[0]); err != nil {
		t.Fatal(err)
	}
	if err := d.PutBack(a[0]); !errors.Is(err, ErrChanged) {
		t.Errorf("put back twice: %v", err)
	}
	if again, _ := d.Follows(); len(again) != 1 || again[0].Line != line || !again[0].Added.Equal(f[0].Added) {
		t.Errorf("%+v, want %+v", again, f)
	}
	if err := d.FollowNew(u); !errors.Is(err, ErrChanged) {
		t.Errorf("FollowNew over a followed link: %v", err)
	}

	// The person's own changes leave nothing to put back.
	_ = d.SetAside(f[0])
	if err := d.Follow(u, u); err != nil {
		t.Fatal(err)
	}
	if a, _ := d.SetAsides(); len(a) != 0 {
		t.Errorf("after following again: %+v", a)
	}
	f, _ = d.Follows()
	_ = d.SetAside(f[0])
	if ok, err := d.Unfollow(u); !ok || err != nil {
		t.Errorf("unfollow of a link set aside: %v %v", ok, err)
	}
	if a, _ := d.SetAsides(); len(a) != 0 {
		t.Errorf("after unfollowing for good: %+v", a)
	}
}

func TestSetAsidesOfAnOlderState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.db.Exec(`DROP TABLE unfollowed`); err != nil {
		t.Fatal(err)
	}
	_ = d.Close()
	if d, err = OpenReadOnly(path); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if a, err := d.SetAsides(); err != nil || a != nil {
		t.Errorf("%+v %v", a, err)
	}
	if err := d.FollowNew("https://x/a"); err == nil {
		t.Error("a state opened for reading was changed")
	}
}
