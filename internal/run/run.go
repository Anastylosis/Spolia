// Package run downloads a list of links: one queue per site at that site's own
// pace, the sites in parallel, under one cap on connections.
package run

import (
	"context"
	"errors"
	"sync"
	"time"

	"golang.org/x/sync/semaphore"
	"golang.org/x/time/rate"

	"github.com/Anastylosis/Spolia/engine"
	"github.com/Anastylosis/Spolia/internal/input"
	"github.com/Anastylosis/Spolia/site"
)

var ErrUnsupported = errors.New("no site handler matches this URL")

type Status string

const (
	Done        Status = "done"
	Partial     Status = "partial"
	Failed      Status = "failed"
	Interrupted Status = "interrupted"
	Skipped     Status = "skipped"
)

// OK reports whether the link ended without anything left to fetch.
func (s Status) OK() bool { return s == Done }

type LinkResult struct {
	Link   input.Link
	Site   string
	Album  *site.Album
	Status Status
	Err    error

	Files      int // files this link was asked to fetch, after the skips below
	Duplicates int // already handled by an earlier link of this run
	Owned      int // in the library already (Filter)
	NotVideo   int // left out by Filter, which judges videos only
	Maybe      []Judged

	engine.Result

	Paths   []string // where Files go, in Album order; set on dry runs
	Elapsed time.Duration
}

// Events lets the caller follow a run. Calls for different sites can arrive
// concurrently.
type Events interface {
	LinkStarted(r *LinkResult)
	LinkResolved(r *LinkResult)
	LinkDone(r *LinkResult)
	Progress(r *LinkResult) engine.ProgressReporter
}

// Filter drops files the user already has.
type Filter func(ctx context.Context, siteName string, album *site.Album) (FilterResult, error)

type FilterResult struct {
	Album    *site.Album // what is left to fetch
	Owned    int
	NotVideo int
	Maybe    []Judged // possibly owned; fetched only if still in Album
}

// Judged is a file that resembles a library entry.
type Judged struct {
	File site.File
	Like string // the library entry it resembles
	How  string
}

type Runner struct {
	// Engine is copied for each link; Progress and Gate are set per run.
	Engine         engine.Engine
	MaxConnections int
	Filter         Filter
	DryRun         bool
	Events         Events
	Match          func(url string) site.Site
}

// Run processes links and returns one result per link, in input order.
func (r *Runner) Run(ctx context.Context, links []input.Link) []*LinkResult {
	match := r.Match
	if match == nil {
		match = site.Match
	}
	var gate *semaphore.Weighted
	if r.MaxConnections > 0 {
		gate = semaphore.NewWeighted(int64(r.MaxConnections))
	}

	results := make([]*LinkResult, len(links))
	type job struct {
		s   site.Site
		res *LinkResult
	}
	var order []string
	queues := map[string][]job{}
	for i, l := range links {
		res := &LinkResult{Link: l}
		results[i] = res
		s := match(l.URL)
		if s == nil {
			res.Status, res.Err = Failed, ErrUnsupported
			r.started(res)
			r.done(res)
			continue
		}
		res.Site = s.Name()
		if _, ok := queues[res.Site]; !ok {
			order = append(order, res.Site)
		}
		queues[res.Site] = append(queues[res.Site], job{s, res})
	}

	seen := &seenFiles{m: map[string]bool{}}
	var wg sync.WaitGroup
	for _, name := range order {
		wg.Add(1)
		go func(q []job) {
			defer wg.Done()
			var pace *rate.Limiter
			if d := q[0].s.Limits().ResolveDelay; d > 0 {
				pace = rate.NewLimiter(rate.Every(d), 1)
			}
			for _, j := range q {
				if ctx.Err() != nil {
					j.res.Status, j.res.Err = Skipped, ctx.Err()
					r.done(j.res)
					continue
				}
				if pace != nil && pace.Wait(ctx) != nil {
					j.res.Status, j.res.Err = Skipped, ctx.Err()
					r.done(j.res)
					continue
				}
				r.link(ctx, j.s, j.res, gate, seen)
			}
		}(queues[name])
	}
	wg.Wait()
	return results
}

func (r *Runner) link(ctx context.Context, s site.Site, res *LinkResult, gate *semaphore.Weighted, seen *seenFiles) {
	start := time.Now()
	defer func() { res.Elapsed = time.Since(start) }()
	r.started(res)

	album, err := s.Resolve(ctx, res.Link.URL, res.Link.Options)
	if err != nil {
		res.Status, res.Err = failure(ctx, err), err
		r.done(res)
		return
	}
	if album.URL == "" {
		album.URL = res.Link.URL
	}
	res.Album = album

	files := album.Files[:0:0]
	for _, f := range album.Files {
		if seen.add(res.Site, f.ID) {
			files = append(files, f)
		} else {
			res.Duplicates++
		}
	}
	album.Files = files

	if r.Filter != nil && len(album.Files) > 0 {
		fr, err := r.Filter(ctx, res.Site, album)
		if err != nil {
			res.Status, res.Err = failure(ctx, err), err
			r.done(res)
			return
		}
		album, res.Owned, res.NotVideo, res.Maybe = fr.Album, fr.Owned, fr.NotVideo, fr.Maybe
	}
	res.Files = len(album.Files)

	e := r.Engine
	if r.DryRun {
		res.Paths, res.Err = e.Paths(res.Site, album)
		res.Album = album
		res.Status = Done
		if res.Err != nil {
			res.Status = Failed
		}
		r.resolved(res)
		r.done(res)
		return
	}
	r.resolved(res)
	if len(album.Files) == 0 {
		res.Status = Done
		r.done(res)
		return
	}

	e.Gate = gate
	if r.Events != nil {
		e.Progress = r.Events.Progress(res)
	}
	res.Result, err = e.Run(ctx, s, album)
	switch {
	case ctx.Err() != nil:
		res.Status, res.Err = Interrupted, ctx.Err()
	case err != nil && res.Downloaded+res.Present > 0:
		res.Status, res.Err = Partial, err
	case err != nil:
		res.Status, res.Err = Failed, err
	default:
		res.Status = Done
	}
	r.done(res)
}

func failure(ctx context.Context, err error) Status {
	if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		return Interrupted
	}
	return Failed
}

func (r *Runner) started(res *LinkResult) {
	if r.Events != nil {
		r.Events.LinkStarted(res)
	}
}

func (r *Runner) resolved(res *LinkResult) {
	if r.Events != nil {
		r.Events.LinkResolved(res)
	}
}

func (r *Runner) done(res *LinkResult) {
	if r.Events != nil {
		r.Events.LinkDone(res)
	}
}

type seenFiles struct {
	mu sync.Mutex
	m  map[string]bool
}

func (s *seenFiles) add(siteName, id string) bool {
	if id == "" {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := siteName + "\x00" + id
	if s.m[key] {
		return false
	}
	s.m[key] = true
	return true
}
