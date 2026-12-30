// Package run downloads a list of links: one queue per site at that site's own
// pace, the sites in parallel, under one cap on connections.
package run

import (
	"context"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"sync"
	"time"

	"golang.org/x/sync/semaphore"
	"golang.org/x/time/rate"

	"github.com/Anastylosis/Spolia/engine"
	"github.com/Anastylosis/Spolia/internal/input"
	"github.com/Anastylosis/Spolia/internal/state"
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
	Before     int // fetched by an earlier run (New)
	Excluded   int // left out by Select
	// StoppedEarly says the listing ended at posts an earlier run listed.
	StoppedEarly bool
	// Expansion is set on a link that was expanded (site.Expander): Links
	// are the links it added to the run, NotFollowed the ones it found that
	// no handler takes, or that would need expanding again.
	Expansion   *site.Expansion
	Links       []string
	NotFollowed []string
	// NotFoundRuns counts runs in a row, this one included, in which the
	// link was not found, since NotFoundSince. Zero when it was found.
	NotFoundRuns  int
	NotFoundSince time.Time
	Owned         int // in the library already (Filter)
	Maybe         []Judged
	// LeftOut names every listed file that is not in Files, and why.
	LeftOut []LeftOut

	engine.Result

	Paths   []string // where Files go, in Album order; set on dry runs
	Elapsed time.Duration

	// StateErr is the first error writing the state; downloads still count.
	StateErr error
	stateMu  sync.Mutex
}

// Why a file was left out.
const (
	OtherType      = "other_type"
	OutsideDates   = "outside_dates"
	FetchedBefore  = "fetched_before"
	InEarlierLink  = "in_an_earlier_link"
	InLibrary      = "in_the_library"
	MaybeInLibrary = "maybe_in_the_library"
)

type LeftOut struct {
	Name string
	Why  string
	Like string // the library entry it matches or resembles
}

func (r *LinkResult) setStateErr(err error) {
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	if r.StateErr == nil {
		r.StateErr = err
	}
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
	Album      *site.Album // what is left to fetch
	OwnedFiles []Judged
	Owned      int
	Maybe      []Judged // possibly owned; fetched only if still in Album
}

// Judged is a file that matches or resembles a library entry.
type Judged struct {
	File site.File
	Like string // the library entry
	How  string
}

type Runner struct {
	// Engine is copied for each link; Progress, Gate and OnDone are set per run.
	Engine         engine.Engine
	MaxConnections int
	Filter         Filter
	Select         Select
	DryRun         bool
	Events         Events
	Match          func(url string) site.Site

	// State, when set, records every file that ends complete.
	State *state.DB
	// New skips files State has from earlier runs, and lets creator links
	// stop paging at posts fetched before.
	New bool
	// Full walks every listing even when stopping early would be safe.
	Full bool
	// Filters names the options that change which files a run fetches, so a
	// link stops early only after a clean run with the same ones.
	Filters string
}

// Run processes links and returns one result per link, in input order. A
// link that expands (site.Expander) is followed by the results of the links
// it found.
func (r *Runner) Run(ctx context.Context, links []input.Link) []*LinkResult {
	var gate *semaphore.Weighted
	if r.MaxConnections > 0 {
		gate = semaphore.NewWeighted(int64(r.MaxConnections))
	}

	var results []*LinkResult
	type job struct {
		s     site.Site
		res   *LinkResult
		album *site.Album // already resolved, from an expansion
	}
	var order []string
	queues := map[string][]job{}
	queue := func(s site.Site, res *LinkResult, album *site.Album) {
		res.Site = s.Name()
		if _, ok := queues[res.Site]; !ok {
			order = append(order, res.Site)
		}
		queues[res.Site] = append(queues[res.Site], job{s, res, album})
	}
	expandPace := map[string]*rate.Limiter{}
	for _, l := range links {
		res := &LinkResult{Link: l}
		results = append(results, res)
		s := r.match(l.URL)
		if s == nil {
			res.Status, res.Err = Failed, ErrUnsupported
			r.started(res)
			r.done(res)
			continue
		}
		ex, ok := s.(site.Expander)
		if !ok || !ex.Expands(l.URL) {
			queue(s, res, nil)
			continue
		}
		res.Site = s.Name()
		var found []string
		if err := guard(func() { found = r.expand(ctx, ex, s, res, expandPace) }); err != nil {
			res.Status, res.Err = Failed, err
			r.done(res)
			continue
		}
		opts := childOptions(l.Options)
		if res.Expansion != nil && res.Expansion.Album != nil && len(res.Expansion.Album.Files) > 0 {
			child := &LinkResult{Link: input.Link{URL: l.URL, Options: opts, From: l.URL}}
			results = append(results, child)
			queue(s, child, res.Expansion.Album)
		}
		for _, u := range found {
			child := &LinkResult{Link: input.Link{URL: u, Options: opts, From: l.URL}}
			results = append(results, child)
			queue(r.match(u), child, nil)
		}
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
				if err := guard(func() { r.link(ctx, j.s, j.res, j.album, gate, seen) }); err != nil {
					j.res.Status, j.res.Err = Failed, err
					r.done(j.res)
				}
			}
		}(queues[name])
	}
	wg.Wait()
	return results
}

// guard turns a panic in a handler into an error, so that one link's bug does
// not stop the others.
func guard(f func()) (err error) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("panic: %v\n%s", p, debug.Stack())
			err = fmt.Errorf("unexpected failure: %v", p)
		}
	}()
	f()
	return nil
}

// expand turns an expanding link into the links it holds, and reports the
// link as done: its own files, if any, are among those links.
func (r *Runner) expand(ctx context.Context, ex site.Expander, s site.Site, res *LinkResult, pace map[string]*rate.Limiter) []string {
	start := time.Now()
	r.started(res)
	finished := false
	defer func() {
		res.Elapsed = time.Since(start)
		if finished {
			r.done(res)
		}
	}()
	lim, ok := pace[res.Site]
	if !ok {
		if d := s.Limits().ResolveDelay; d > 0 {
			lim = rate.NewLimiter(rate.Every(d), 1)
		}
		pace[res.Site] = lim
	}
	if ctx.Err() != nil || (lim != nil && lim.Wait(ctx) != nil) {
		res.Status, res.Err = Skipped, ctx.Err()
		finished = true
		return nil
	}
	exp, err := ex.Expand(ctx, res.Link.URL, res.Link.Options)
	if err != nil {
		finished = true
		res.Status, res.Err = failure(ctx, err), err
		return nil
	}
	res.Expansion = exp
	seen := map[string]bool{}
	for _, u := range exp.Links {
		if seen[u] {
			continue
		}
		seen[u] = true
		m := r.match(u)
		if e, ok := m.(site.Expander); m == nil || ok && e.Expands(u) {
			res.NotFollowed = append(res.NotFollowed, u)
			continue
		}
		res.Links = append(res.Links, u)
	}
	res.Status = Done
	r.resolved(res)
	finished = true
	return res.Links
}

func (r *Runner) match(u string) site.Site {
	if r.Match != nil {
		return r.Match(u)
	}
	return site.Match(u)
}

// childOptions passes a link's choices on to the links found in it, except
// what belongs to the link itself.
func childOptions(o site.Options) site.Options {
	o.Password = ""
	o.Seen = nil
	return o
}

func (r *Runner) link(ctx context.Context, s site.Site, res *LinkResult, album *site.Album, gate *semaphore.Weighted, seen *seenFiles) {
	start := time.Now()
	r.started(res)
	done := func() {
		res.Elapsed = time.Since(start)
		r.trackDead(res)
		r.done(res)
	}

	opts := res.Link.Options
	if r.New && !r.Full && r.State.CleanSince(res.Site, res.Link.URL, r.Filters) {
		siteName := res.Site
		link := res.Link.URL
		opts.Seen = func(postID string) bool { return r.State.PostSeen(siteName, link, postID) }
	}
	var err error
	if album == nil {
		album, err = s.Resolve(ctx, res.Link.URL, opts)
	}
	if err != nil {
		res.Status, res.Err = failure(ctx, err), err
		done()
		return
	}
	if album.URL == "" {
		album.URL = res.Link.URL
	}
	res.Album = album
	res.StoppedEarly = album.StoppedEarly

	listed := postIDs(album)
	files := album.Files[:0:0]
	leave := func(f site.File, why, like string) { res.LeftOut = append(res.LeftOut, LeftOut{f.Name, why, like}) }
	for _, f := range album.Files {
		why := r.Select.why(f)
		switch {
		case why != "":
			res.Excluded++
			leave(f, why, "")
		case r.New && r.State.Fetched(res.Site, f.ID):
			res.Before++
			leave(f, FetchedBefore, "")
		case !seen.add(res.Site, f.ID):
			res.Duplicates++
			leave(f, InEarlierLink, "")
		default:
			files = append(files, f)
		}
	}
	album.Files = files

	if r.Filter != nil && len(album.Files) > 0 {
		fr, err := r.Filter(ctx, res.Site, album)
		if err != nil {
			res.Status, res.Err = failure(ctx, err), err
			done()
			return
		}
		album, res.Owned, res.Maybe = fr.Album, fr.Owned, fr.Maybe
		for _, j := range fr.OwnedFiles {
			leave(j.File, InLibrary, j.Like)
			if !r.DryRun {
				r.record(res, album, j.File, "", state.Owned)
			}
		}
		kept := make(map[string]bool, len(album.Files))
		for _, f := range album.Files {
			kept[f.ID] = true
		}
		for _, j := range fr.Maybe {
			if !kept[j.File.ID] {
				leave(j.File, MaybeInLibrary, j.Like)
			}
		}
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
		done()
		return
	}
	r.resolved(res)
	if err := r.State.Begin(res.Site, res.Link.URL, r.Filters); err != nil {
		res.setStateErr(err)
	}
	if len(album.Files) == 0 {
		res.Status = Done
		r.finish(res, listed)
		done()
		return
	}

	e.Gate = gate
	e.OnDone = func(f site.File, path string, present bool) {
		status := state.Downloaded
		if present {
			status = state.Present
		}
		r.record(res, album, f, path, status)
	}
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
		r.finish(res, listed)
	}
	done()
}

func (r *Runner) trackDead(res *LinkResult) {
	switch {
	case res.Status == Failed && errors.Is(res.Err, site.ErrNotFound):
		runs, since, err := r.State.LinkNotFound(res.Site, res.Link.URL)
		if err != nil {
			res.setStateErr(err)
			return
		}
		res.NotFoundRuns, res.NotFoundSince = runs, since
	case res.Status == Done && !r.DryRun:
		if err := r.State.LinkFound(res.Site, res.Link.URL); err != nil {
			res.setStateErr(err)
		}
	}
}

func (r *Runner) record(res *LinkResult, album *site.Album, f site.File, path, status string) {
	if err := r.State.Record(res.Link.URL, res.Site, album, f, path, status); err != nil {
		res.setStateErr(err)
	}
}

func (r *Runner) finish(res *LinkResult, posts []string) {
	if err := r.State.Finish(res.Site, res.Link.URL, posts); err != nil {
		res.setStateErr(err)
	}
}

func postIDs(album *site.Album) []string {
	seen := map[string]bool{}
	var ids []string
	for _, id := range album.PostIDs {
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, f := range album.Files {
		if f.Post != nil && f.Post.ID != "" && !seen[f.Post.ID] {
			seen[f.Post.ID] = true
			ids = append(ids, f.Post.ID)
		}
	}
	return ids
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
