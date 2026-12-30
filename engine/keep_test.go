package engine

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Anastylosis/Spolia/site"
)

// keepSite serves each file's Ref as its body.
type keepSite struct{ url string }

func (keepSite) Name() string        { return "keep" }
func (keepSite) Match(string) bool   { return true }
func (keepSite) Limits() site.Limits { return site.Limits{Concurrency: 1} }
func (keepSite) Resolve(context.Context, string, site.Options) (*site.Album, error) {
	return nil, site.ErrNotFound
}
func (s keepSite) DownloadRequest(_ context.Context, f site.File) (*site.DownloadRequest, error) {
	if f.Ref == "panic" {
		panic("broken handler")
	}
	return &site.DownloadRequest{URL: s.url + "/" + f.Ref}, nil
}

type keepProgress struct {
	NoopReporter
	started, completed, present int
}

func (p *keepProgress) OnFileStart(site.File)           { p.started++ }
func (p *keepProgress) OnFileComplete(site.File, error) { p.completed++ }
func (p *keepProgress) OnFilePresent(site.File)         { p.present++ }

type keepLab struct {
	e        *Engine
	s        keepSite
	progress *keepProgress
	dir      string // where the album's files go
	during   func()
}

func newKeepLab(t *testing.T) *keepLab {
	t.Helper()
	lab := &keepLab{progress: &keepProgress{}}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if lab.during != nil {
			lab.during()
		}
		_, _ = io.WriteString(w, strings.TrimPrefix(r.URL.Path, "/"))
	}))
	t.Cleanup(ts.Close)
	lab.s = keepSite{ts.URL}
	lab.e = &Engine{OutputDir: t.TempDir(), HTTPClient: ts.Client(), Records: true, KeepExisting: true, Progress: lab.progress}
	lab.dir = filepath.Join(lab.e.OutputDir, "keep", "a")
	if err := os.MkdirAll(lab.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return lab
}

func keepAlbum(names ...string) *site.Album {
	a := &site.Album{ID: "a", Name: "a"}
	for _, n := range names {
		a.Files = append(a.Files, site.File{ID: n, Name: n, Size: 3, Ref: "new"})
	}
	return a
}

func (l *keepLab) put(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(l.dir, name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func wantFile(t *testing.T, path, want string) {
	t.Helper()
	if b, err := os.ReadFile(path); err != nil || string(b) != want {
		t.Errorf("%s = %q, %v; want %q", filepath.Base(path), b, err, want)
	}
}

func link(t *testing.T, to, at string) {
	t.Helper()
	if err := os.Symlink(to, at); err != nil {
		t.Skip("no symlinks here:", err)
	}
}

func TestKeepExistingLeavesOtherFilesAlone(t *testing.T) {
	lab := newKeepLab(t)
	mine := lab.put(t, "mine.txt", "my own long document")
	dest := lab.put(t, "there.mp4", "another file")
	foreign := lab.put(t, "x.mp4.part", "somebody's")
	link(t, mine, filepath.Join(lab.dir, "linked.mp4.spolia-part"))
	link(t, filepath.Join(lab.dir, "nowhere"), filepath.Join(lab.dir, "dangling.mp4"))
	link(t, filepath.Join(lab.dir, "nowhere"), filepath.Join(lab.dir, "x.mp4.spolia.json"))
	res, err := lab.e.Run(context.Background(), lab.s, keepAlbum("there.mp4", "linked.mp4", "dangling.mp4", "x.mp4"))
	if err == nil || res.Failed != 3 || res.Downloaded != 1 {
		t.Errorf("%+v, %v", res, err)
	}
	wantFile(t, mine, "my own long document")
	wantFile(t, dest, "another file")
	wantFile(t, foreign, "somebody's")
	wantFile(t, filepath.Join(lab.dir, "x.mp4"), "new")
	for _, name := range []string{"dangling.mp4", "x.mp4.spolia.json"} {
		if to, err := os.Readlink(filepath.Join(lab.dir, name)); err != nil || filepath.Base(to) != "nowhere" {
			t.Errorf("%s is now %q, %v", name, to, err)
		}
	}
	if lab.progress.started != 4 || lab.progress.completed != 4 {
		t.Errorf("progress %+v", lab.progress)
	}
}

func TestKeepExistingWhenAFileAppearsMeanwhile(t *testing.T) {
	lab := newKeepLab(t)
	lab.during = func() { lab.put(t, "v.mp4", "appeared") }
	res, _ := lab.e.Run(context.Background(), lab.s, keepAlbum("v.mp4"))
	if res.Failed != 1 {
		t.Errorf("%+v", res)
	}
	wantFile(t, filepath.Join(lab.dir, "v.mp4"), "appeared")
}

func TestKeepExistingDoesNotMakeTheOutputFolder(t *testing.T) {
	lab := newKeepLab(t)
	if err := os.RemoveAll(lab.e.OutputDir); err != nil {
		t.Fatal(err)
	}
	a := keepAlbum("v.mp4")
	if res, err := lab.e.Run(context.Background(), lab.s, a); err == nil || res.Failed != 1 {
		t.Errorf("%+v, %v", res, err)
	}
	a.PostLinks = []string{"https://x/p/1"}
	if _, err := lab.e.Run(context.Background(), lab.s, a); err == nil {
		t.Error("post links were written")
	}
	if _, err := os.Stat(lab.e.OutputDir); err == nil {
		t.Error("the folder is back")
	}
}

// The command line goes on with what a run with KeepExisting left.
func TestResumesOwnPart(t *testing.T) {
	lab := newKeepLab(t)
	lab.put(t, "v.mp4.spolia-part", "ne")
	lab.e.KeepExisting = false
	if _, err := lab.e.Run(context.Background(), lab.s, keepAlbum("v.mp4")); err != nil {
		t.Fatal(err)
	}
	wantFile(t, filepath.Join(lab.dir, "v.mp4"), "new")
	if _, err := os.Lstat(filepath.Join(lab.dir, "v.mp4.spolia-part")); err == nil {
		t.Error("the part stayed")
	}
}

func TestNamesBesideAFileAreTaken(t *testing.T) {
	for _, keep := range []bool{false, true} {
		for _, names := range [][]string{
			{"v.mp4.part", "v.mp4"}, {"v.mp4", "v.mp4.part"}, {"v.mp4", "V.mp4.spolia-part"},
			{"v.mp4.spolia.json", "v.mp4"}, {"post-links.txt", "v.mp4"},
		} {
			lab := newKeepLab(t)
			lab.e.KeepExisting = keep
			a := keepAlbum(names...)
			a.PostLinks = []string{"https://x/p/1"}
			paths, err := lab.e.Paths("keep", a)
			if err != nil {
				t.Fatal(err)
			}
			if res, err := lab.e.Run(context.Background(), lab.s, a); err != nil || res.Downloaded != 2 {
				t.Errorf("%v: %+v, %v", names, res, err)
			}
			for _, p := range paths {
				wantFile(t, p, "new")
			}
			wantFile(t, filepath.Join(lab.dir, "post-links.txt"), "https://x/p/1\n")
		}
	}
}

func TestProgressOfFilesThatNeverStart(t *testing.T) {
	lab := newKeepLab(t)
	lab.put(t, "there.mp4", "old")
	a := keepAlbum("there.mp4", "broken.mp4")
	a.Files[1].Ref = "panic"
	res, _ := lab.e.Run(context.Background(), lab.s, a)
	if res.Present != 1 || res.Failed != 1 || lab.progress.present != 1 || lab.progress.completed != 2 {
		t.Errorf("%+v %+v", res, lab.progress)
	}
}

func TestAFolderIsNotTheFile(t *testing.T) {
	dir := t.TempDir()
	if _, ok := Complete(dir, site.File{Size: -1}); ok {
		t.Error("a folder counts as the file")
	}
}

func TestPostLinksKeepWhatIsThere(t *testing.T) {
	lab := newKeepLab(t)
	path := lab.put(t, "post-links.txt", "# mine\n\n  https://x/p/1\n")
	links := []string{"https://x/p/2", "https://x/p/1"}
	if err := lab.e.writePostLinks(lab.dir, links); err != nil {
		t.Fatal(err)
	}
	wantFile(t, path, "https://x/p/2\n# mine\n\n  https://x/p/1\n")
	if info, _ := os.Stat(path); os.PathSeparator == '/' && info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode())
	}

	// Unreadable: a folder does for every system and user.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, keep := range []bool{false, true} {
		lab.e.KeepExisting = keep
		if err := lab.e.writePostLinks(lab.dir, links); err == nil {
			t.Error("an unreadable list was replaced")
		}
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	notes := lab.put(t, "notes.txt", "notes\n")
	link(t, notes, path)
	if err := lab.e.writePostLinks(lab.dir, links); err == nil {
		t.Error("wrote through a link")
	}
	wantFile(t, notes, "notes\n")
	lab.e.KeepExisting = false
	if err := lab.e.writePostLinks(lab.dir, links); err != nil {
		t.Error(err)
	}
	wantFile(t, notes, "https://x/p/2\nhttps://x/p/1\nnotes\n")
}

func TestLookSaysWhatADownloadWouldMeet(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	started := filepath.Join(dir, "started")
	write("started.spolia-part", "ab")
	for p, want := range map[string]Found{
		write("whole", "abcd"):     {Complete: true},
		write("other", "abc"):      {Taken: true},
		started:                    {Started: 2},
		filepath.Join(dir, "none"): {},
		dir:                        {Taken: true},
	} {
		if got := Look(p, site.File{Size: 4}); got != want {
			t.Errorf("%s: %+v, want %+v", p, got, want)
		}
	}
}
