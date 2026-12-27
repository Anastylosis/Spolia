package run

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Anastylosis/Spolia/engine"
	"github.com/Anastylosis/Spolia/internal/input"
	"github.com/Anastylosis/Spolia/internal/state"
	"github.com/Anastylosis/Spolia/site"
)

type fakeSite struct {
	name    string
	server  string
	albums  map[string][]string // URL -> file IDs
	mu      sync.Mutex
	gotSeen bool
}

func (f *fakeSite) Name() string        { return f.name }
func (f *fakeSite) Match(u string) bool { return strings.Contains(u, f.name) }
func (f *fakeSite) Limits() site.Limits { return site.Limits{Concurrency: 2} }
func (f *fakeSite) Resolve(_ context.Context, u string, opts site.Options) (*site.Album, error) {
	f.mu.Lock()
	f.gotSeen = opts.Seen != nil
	f.mu.Unlock()
	ids, ok := f.albums[u]
	if !ok {
		return nil, site.ErrNotFound
	}
	a := &site.Album{Name: "album"}
	for _, id := range ids {
		a.Files = append(a.Files, site.File{ID: id, Name: id + ".txt", Size: int64(len(id))})
	}
	return a, nil
}
func (f *fakeSite) DownloadRequest(_ context.Context, file site.File) (*site.DownloadRequest, error) {
	return &site.DownloadRequest{URL: f.server + "/" + file.ID}, nil
}

type recorder struct {
	mu        sync.Mutex
	done      []string
	noElapsed []string
}

func (r *recorder) LinkStarted(*LinkResult)  {}
func (r *recorder) LinkResolved(*LinkResult) {}
func (r *recorder) LinkDone(res *LinkResult) {
	r.mu.Lock()
	r.done = append(r.done, res.Link.URL)
	if res.Downloaded > 0 && res.Elapsed <= 0 {
		r.noElapsed = append(r.noElapsed, res.Link.URL)
	}
	r.mu.Unlock()
}
func (r *recorder) Progress(*LinkResult) engine.ProgressReporter { return engine.NoopReporter{} }

func TestRun(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad" {
			http.Error(w, "gone", http.StatusGone)
			return
		}
		_, _ = w.Write([]byte(strings.TrimPrefix(r.URL.Path, "/")))
	}))
	defer ts.Close()

	alpha := &fakeSite{name: "alpha", server: ts.URL, albums: map[string][]string{
		"https://alpha/1": {"a1", "a2"},
		"https://alpha/2": {"a2", "a3"},
		"https://alpha/3": {"a4", "bad"},
	}}
	beta := &fakeSite{name: "beta", server: ts.URL, albums: map[string][]string{
		"https://beta/1": {"b1", "owned"},
	}}
	sites := []site.Site{alpha, beta}

	ev := &recorder{}
	r := &Runner{
		Engine: engine.Engine{OutputDir: t.TempDir(), Retry: engine.RetryPolicy{BaseDelay: time.Millisecond}},
		Events: ev,
		Match: func(u string) site.Site {
			for _, s := range sites {
				if s.Match(u) {
					return s
				}
			}
			return nil
		},
		Filter: func(_ context.Context, _ string, a *site.Album) (FilterResult, error) {
			keep := *a
			keep.Files = nil
			owned := 0
			for _, f := range a.Files {
				if f.ID == "owned" {
					owned++
					continue
				}
				keep.Files = append(keep.Files, f)
			}
			return FilterResult{Album: &keep, Owned: owned}, nil
		},
	}
	links := []input.Link{
		{URL: "https://alpha/1"}, {URL: "https://beta/1"}, {URL: "https://alpha/2"},
		{URL: "https://alpha/3"}, {URL: "https://alpha/missing"}, {URL: "https://gamma/1"},
	}
	res := r.Run(context.Background(), links)

	want := []struct {
		status     Status
		downloaded int
		dups       int
		owned      int
	}{
		{Done, 2, 0, 0},
		{Done, 1, 0, 1},
		{Done, 1, 1, 0},
		{Partial, 1, 0, 0},
		{Failed, 0, 0, 0},
		{Failed, 0, 0, 0},
	}
	for i, w := range want {
		got := res[i]
		if got.Status != w.status || got.Downloaded != w.downloaded || got.Duplicates != w.dups || got.Owned != w.owned {
			t.Errorf("%s: status %s, downloaded %d, dups %d, owned %d; want %+v (err %v)",
				got.Link.URL, got.Status, got.Downloaded, got.Duplicates, got.Owned, w, got.Err)
		}
	}
	if len(ev.noElapsed) > 0 {
		t.Errorf("LinkDone saw no elapsed time for %v", ev.noElapsed)
	}
	if !errors.Is(res[5].Err, ErrUnsupported) {
		t.Errorf("unsupported link error = %v", res[5].Err)
	}
	if len(ev.done) != len(links) {
		t.Errorf("LinkDone called %d times, want %d", len(ev.done), len(links))
	}
}

func TestRunCancelledSkipsRest(t *testing.T) {
	s := &fakeSite{name: "alpha", albums: map[string][]string{}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := &Runner{Match: func(string) site.Site { return s }}
	res := r.Run(ctx, []input.Link{{URL: "https://alpha/1"}, {URL: "https://alpha/2"}})
	for _, l := range res {
		if l.Status != Skipped {
			t.Errorf("%s: status %s, want skipped", l.Link.URL, l.Status)
		}
	}
}

func TestRunNew(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad" {
			http.Error(w, "gone", http.StatusGone)
			return
		}
		_, _ = w.Write([]byte(strings.TrimPrefix(r.URL.Path, "/")))
	}))
	defer ts.Close()
	s := &fakeSite{name: "alpha", server: ts.URL, albums: map[string][]string{
		"https://alpha/1": {"a1", "a2"},
		"https://alpha/2": {"b1", "bad"},
	}}
	st, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	run := func(out string, links ...string) []*LinkResult {
		r := &Runner{
			Engine: engine.Engine{OutputDir: out, Retry: engine.RetryPolicy{BaseDelay: time.Millisecond}},
			Match:  func(string) site.Site { return s },
			State:  st,
			New:    true,
		}
		var ls []input.Link
		for _, l := range links {
			ls = append(ls, input.Link{URL: l})
		}
		return r.Run(context.Background(), ls)
	}

	first := run(t.TempDir(), "https://alpha/1", "https://alpha/2")
	if first[0].Downloaded != 2 || first[1].Status != Partial || s.gotSeen {
		t.Fatalf("first run: %+v / %+v, seen offered %v", first[0].Result, first[1].Result, s.gotSeen)
	}

	// A fresh output directory: the files are gone from disk, but --new
	// still knows them.
	second := run(t.TempDir(), "https://alpha/1")
	if second[0].Before != 2 || second[0].Downloaded != 0 || !s.gotSeen {
		t.Errorf("clean link: before %d, downloaded %d, seen offered %v", second[0].Before, second[0].Downloaded, s.gotSeen)
	}
	third := run(t.TempDir(), "https://alpha/2")
	if third[0].Before != 1 || s.gotSeen {
		t.Errorf("link that failed last time: before %d, seen offered %v (want 1, false)", third[0].Before, s.gotSeen)
	}
}

func TestSelect(t *testing.T) {
	day := func(d int) *site.Post { return &site.Post{Date: time.Date(2025, 1, d, 12, 0, 0, 0, time.UTC)} }
	sel := Select{
		Since: time.Date(2025, 1, 5, 0, 0, 0, 0, time.UTC),
		Until: time.Date(2025, 1, 10, 0, 0, 0, 0, time.UTC),
		Types: map[string]bool{"video": true},
	}
	for _, tt := range []struct {
		f    site.File
		want bool
	}{
		{site.File{Name: "a.mp4", Post: day(5)}, true},
		{site.File{Name: "a.mp4", Post: day(4)}, false},
		{site.File{Name: "a.mp4", Post: day(10)}, false},
		{site.File{Name: "a.jpg", Post: day(6)}, false},
		{site.File{Name: "a.MKV"}, true},
	} {
		if got := sel.Keep(tt.f); got != tt.want {
			t.Errorf("Keep(%s, %v) = %v, want %v", tt.f.Name, tt.f.Post, got, tt.want)
		}
	}
}

type creatorSite struct{ server string }

func (c *creatorSite) Name() string        { return "creator" }
func (c *creatorSite) Match(string) bool   { return true }
func (c *creatorSite) Limits() site.Limits { return site.Limits{Concurrency: 1} }
func (c *creatorSite) Resolve(context.Context, string, site.Options) (*site.Album, error) {
	post := &site.Post{ID: "with-file"}
	return &site.Album{Name: "jane", Kind: site.KindCreator, PostIDs: []string{"text-only", "with-file"},
		Files: []site.File{{ID: "f", Name: "f.jpg", Size: 1, Post: post}}}, nil
}
func (c *creatorSite) DownloadRequest(context.Context, site.File) (*site.DownloadRequest, error) {
	return &site.DownloadRequest{URL: c.server + "/f"}, nil
}

func TestRunRecordsPostsWithoutFiles(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("x")) }))
	defer ts.Close()
	st, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	c := &creatorSite{server: ts.URL}
	r := &Runner{
		Engine: engine.Engine{OutputDir: t.TempDir(), Retry: engine.RetryPolicy{BaseDelay: time.Millisecond}},
		Match:  func(string) site.Site { return c },
		State:  st,
		New:    true,
	}
	res := r.Run(context.Background(), []input.Link{{URL: "https://creator/jane"}})
	if res[0].Status != Done {
		t.Fatalf("status %s: %v", res[0].Status, res[0].Err)
	}
	if !st.PostSeen("creator", "https://creator/jane", "text-only") {
		t.Error("a post without files must count as listed, or pages holding one never stop early")
	}
}

func TestRunCountsDeadLinks(t *testing.T) {
	st, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	s := &fakeSite{name: "alpha", albums: map[string][]string{}}
	r := &Runner{Match: func(string) site.Site { return s }, State: st}
	for want := 1; want <= 2; want++ {
		res := r.Run(context.Background(), []input.Link{{URL: "https://alpha/gone"}})
		if res[0].NotFoundRuns != want {
			t.Errorf("run %d: NotFoundRuns %d", want, res[0].NotFoundRuns)
		}
	}
}

type fakeForum struct {
	fakeSite
	posts map[string]*site.Expansion
	opts  site.Options
}

func (f *fakeForum) Expands(u string) bool { return strings.Contains(u, "/post/") }
func (f *fakeForum) Expand(_ context.Context, u string, opts site.Options) (*site.Expansion, error) {
	f.opts = opts
	exp, ok := f.posts[u]
	if !ok {
		return nil, site.ErrAuthRequired
	}
	return exp, nil
}

func TestRunExpands(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.TrimPrefix(r.URL.Path, "/")))
	}))
	defer ts.Close()

	alpha := &fakeSite{name: "alpha", server: ts.URL, albums: map[string][]string{
		"https://alpha/1": {"a1"},
		"https://alpha/2": {"a2"},
	}}
	forum := &fakeForum{fakeSite: fakeSite{name: "forum", server: ts.URL}, posts: map[string]*site.Expansion{
		"https://forum/post/1": {
			Name: "Thread",
			Links: []string{"https://alpha/1", "https://gamma/x", "https://alpha/2",
				"https://alpha/1", "https://forum/post/2"},
			Album: &site.Album{Name: "Thread", Files: []site.File{{ID: "att1", Name: "att1.jpg", Size: 4}}},
		},
	}}
	sites := []site.Site{alpha, forum}
	r := &Runner{
		Engine: engine.Engine{OutputDir: t.TempDir(), Retry: engine.RetryPolicy{BaseDelay: time.Millisecond}},
		Match: func(u string) site.Site {
			for _, s := range sites {
				if s.Match(u) {
					return s
				}
			}
			return nil
		},
	}
	links := []input.Link{
		{URL: "https://forum/post/1", Options: site.Options{Password: "secret", Types: []string{"video"}}},
		{URL: "https://forum/post/9"},
	}
	res := r.Run(context.Background(), links)

	var got []string
	for _, x := range res {
		got = append(got, x.Link.URL+" "+string(x.Status))
	}
	want := []string{
		"https://forum/post/1 done",
		"https://forum/post/1 done",
		"https://alpha/1 done",
		"https://alpha/2 done",
		"https://forum/post/9 failed",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("results:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if n := strings.Join(res[0].NotFollowed, " "); n != "https://gamma/x https://forum/post/2" {
		t.Errorf("not followed = %q", n)
	}
	if res[1].Downloaded != 1 || res[1].Site != "forum" || res[2].Downloaded != 1 {
		t.Errorf("own files %d on %q, alpha/1 %d", res[1].Downloaded, res[1].Site, res[2].Downloaded)
	}
	if res[2].Link.From != "https://forum/post/1" {
		t.Errorf("from = %q", res[2].Link.From)
	}
	if o := res[2].Link.Options; o.Password != "" || len(o.Types) != 1 {
		t.Errorf("child options = %+v", o)
	}
	if !errors.Is(res[4].Err, site.ErrAuthRequired) {
		t.Errorf("post/9 err = %v", res[4].Err)
	}
}

type doneEvents struct{ done int }

func (*doneEvents) LinkStarted(*LinkResult)                      {}
func (*doneEvents) LinkResolved(*LinkResult)                     {}
func (e *doneEvents) LinkDone(*LinkResult)                       { e.done++ }
func (*doneEvents) Progress(*LinkResult) engine.ProgressReporter { return engine.NoopReporter{} }

func TestABrokenExpansionIsOneFailure(t *testing.T) {
	forum := &fakeForum{fakeSite: fakeSite{name: "forum"}, posts: map[string]*site.Expansion{"https://forum/post/1": nil}}
	ev := &doneEvents{}
	r := &Runner{Match: func(string) site.Site { return forum }, Events: ev}
	res := r.Run(context.Background(), []input.Link{{URL: "https://forum/post/1"}})
	if len(res) != 1 || res[0].Status != Failed || res[0].Err == nil || ev.done != 1 {
		t.Errorf("%+v, reported %d times", res[0], ev.done)
	}
}
