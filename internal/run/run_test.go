package run

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Anastylosis/Spolia/engine"
	"github.com/Anastylosis/Spolia/internal/input"
	"github.com/Anastylosis/Spolia/site"
)

type fakeSite struct {
	name   string
	server string
	albums map[string][]string // URL -> file IDs
}

func (f *fakeSite) Name() string        { return f.name }
func (f *fakeSite) Match(u string) bool { return strings.Contains(u, f.name) }
func (f *fakeSite) Limits() site.Limits { return site.Limits{Concurrency: 2} }
func (f *fakeSite) Resolve(_ context.Context, u string, _ site.Options) (*site.Album, error) {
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
