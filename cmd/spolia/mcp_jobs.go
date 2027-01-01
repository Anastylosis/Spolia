package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Anastylosis/Spolia/engine"
	"github.com/Anastylosis/Spolia/internal/config"
	"github.com/Anastylosis/Spolia/internal/input"
	"github.com/Anastylosis/Spolia/internal/run"
	"github.com/Anastylosis/Spolia/site"
	sitegofile "github.com/Anastylosis/Spolia/site/gofile"
	"github.com/Anastylosis/shared/jobs"
	"github.com/Anastylosis/shared/mcpserve"
	"github.com/Anastylosis/shared/previews"
)

// job is what one preview, download or sync has found and done so far. It is
// the Detail of a job of the registry.
type job struct {
	kind string

	mu      sync.Mutex
	total   int // links, counting the ones found in posts
	links   []mcpLink
	planned []mcpFile
	notes   []string
	leftOut []mcpLeftOut
	why     map[string]int // leftOut by reason
	same    int            // links of a sync with nothing new
	files   int
	sum     mcpSums
	free    int64 // on the disk of the download folder, or -1
	active  map[*jobProgress]bool
}

// looks reports whether the job only previews.
func (j *job) looks() bool { return j.kind == toolPreview || j.kind == toolPreviewSync }

// start runs work as a job and waits a little for it. A call that is
// cancelled while it waits takes its job with it.
func (m *mcpServer) start(ctx context.Context, req *mcp.CallToolRequest, kind string, links int, work func(context.Context, *job) error) (mcpJob, error) {
	d := &job{kind: kind, total: links, active: map[*jobProgress]bool{}, why: map[string]int{}, free: -1}
	j, err := m.jobs.Run(ctx, kind, jobs.Spec{Detail: d}, patience(ctx, req, m.wait), func(ctx context.Context, _ *jobs.Job) (any, error) {
		return nil, work(ctx, d)
	})
	var full *jobs.FullError
	switch {
	case errors.As(err, &full):
		b := full.Jobs[0]
		return mcpJob{}, &mcpError{Code: "busy", Message: fmt.Sprintf("job %s (%s) is still running; look with %s, or end it with %s", b.ID, b.Kind, toolStatus, toolStop)}
	case errors.Is(err, jobs.ErrClosed):
		return mcpJob{}, context.Canceled
	case err != nil:
		return mcpJob{}, err
	}
	if v := j.View(); v.Err != nil {
		return mcpJob{}, v.Err
	}
	return m.view(j, statusArgs{}), nil
}

// patience waits for a job, telling the app how it goes if the app wants that.
func patience(ctx context.Context, req *mcp.CallToolRequest, most time.Duration) jobs.Patience {
	p := jobs.Patience{Most: most}
	if tell := mcpserve.Progress(ctx, req); tell != nil {
		p.Tell = func(v jobs.View) {
			d := v.Detail.(*job)
			d.mu.Lock()
			line, done, files := d.line(), d.done(), d.files
			d.mu.Unlock()
			tell(line, done, files)
		}
	}
	return p
}

// end stops a job and gives it a moment to close its files. A write to a dead
// network folder can hold it longer.
func (m *mcpServer) end(ctx context.Context, j *jobs.Job) {
	m.jobs.Stop(j)
	select {
	case <-j.Over():
	case <-ctx.Done():
	case <-time.After(mcpStopWait):
	}
}

func (m *mcpServer) find(id string) (*jobs.Job, error) {
	if id == "" {
		j, err := m.jobs.Latest()
		if err != nil {
			return nil, &mcpError{Code: "not_found", Message: "nothing has been started since Spolia's server started"}
		}
		return j, nil
	}
	j, err := m.jobs.Find(id)
	if err != nil {
		return nil, &mcpError{Code: "not_found", Message: "no job has that id; the oldest are forgotten, and all of them when the app restarts"}
	}
	return j, nil
}

// runLinks does the work of every kind of job.
func (m *mcpServer) runLinks(ctx context.Context, j *job, links []input.Link, how choice) error {
	if m.loginErr != nil {
		return configError{m.loginErr}
	}
	dry := j.looks()
	if err := folderThere(m.cfg.DownloadDir); err != nil {
		if !dry {
			return err
		}
		j.note("the download folder is not there now, so this cannot tell what is already in it, and a download would be refused")
	}
	cookies, err := readCookies(m.cfg.Cookies)
	if err != nil {
		return configError{err}
	}
	m.learnCookies(cookies)
	for _, s := range site.List() {
		if g, ok := s.(*sitegofile.Gofile); ok {
			// The handler drops a token that one link was refused with.
			g.SetAccountToken(m.cfg.Sites.Gofile.AccountToken)
		}
	}
	own := map[string]bool{}
	for i := range links {
		own[links[i].URL] = true
		m.learnLink(links[i].URL, links[i].Options.Password)
		links[i].Options.Cookies = cookies
		links[i].Options.Types = how.types
		links[i].Options.Quality = how.quality
		links[i].Options.Thumbnails = how.thumbnails
	}
	r := newRunner(m.cfg, m.lay)
	r.Engine.HTTPClient = m.client
	r.Engine.KeepExisting = true
	r.DryRun, r.New, r.Full, r.Select, r.Filters, r.Events = dry, how.onlyNew, how.full, how.sel, how.key(), &jobEvents{m: m, j: j}
	r.Match = func(u string) site.Site {
		if own[u] {
			return site.Match(u)
		}
		s, _ := supported(u) // found in a post
		return s
	}
	if r.State, err = m.openState(dry, how.onlyNew); err != nil {
		return err
	}
	defer func() { _ = r.State.Close() }()
	if r.State == nil {
		j.note("the state cannot be opened, so only_new will not know this run; check_setup says why")
	}
	if how.missing {
		if err := m.cfg.Library.Check(); err != nil {
			return configError{err}
		}
		for _, name := range how.libraries {
			if s, ok := m.cfg.Library.Server(name); name != config.LibraryAll && (!ok || s.URL == "") {
				return mcpInvalid("there is no library %q; the config has: %s", clip(name, 50), serverNames(m.cfg.Library))
			}
		}
		srcs, err := librarySources(how.library(), m.cfg.Library)
		if err != nil {
			return &mcpError{Code: "library", Message: "only_missing needs a library: the person can set library.stash.url or library.cove.url in Spolia's config"}
		}
		if how.performer != "" && !slices.ContainsFunc(srcs, func(s source) bool { return s.server != nil }) {
			return mcpInvalid("performer needs Stash or Cove as the library; the configured one is a folder, which knows no performers")
		}
		if r.Filter, err = missingFilter(ctx, srcs, m.cfg.Library, how.performer, how.maybe, log.Writer()); err != nil {
			return libraryError{err}
		}
	}
	r.Run(ctx, links)
	if dry {
		free := freeSpace(m.cfg.DownloadDir)
		j.mu.Lock()
		j.free = free
		j.mu.Unlock()
	}
	return nil
}

// passwordCommand is what the person types for a link with a password.
func (m *mcpServer) passwordCommand() string {
	words := "spolia --password <password>"
	if m.folderFlag {
		words += " -o <download folder>"
	}
	return words + " <link>"
}

func (j *job) note(s string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.notes = append(j.notes, s)
}

func folderThere(dir string) error {
	fi, err := os.Stat(dir)
	if err == nil && !fi.IsDir() {
		err = errors.New("it is not a folder")
	}
	if err != nil {
		return &mcpError{Code: "folder_unavailable", Message: "the download folder is not there; if it is on another disk or a NAS, that may be offline, else the person has to create it"}
	}
	return nil
}

// jobEvents turns a run's events into the job's rows.
type jobEvents struct {
	m *mcpServer
	j *job
}

func (e *jobEvents) LinkStarted(*run.LinkResult) {}

func (e *jobEvents) LinkResolved(r *run.LinkResult) {
	e.j.mu.Lock()
	defer e.j.mu.Unlock()
	e.j.files += r.Files
	if r.Expansion != nil {
		e.j.total += len(r.Links)
		if r.Expansion.Album != nil && len(r.Expansion.Album.Files) > 0 {
			e.j.total++
		}
	}
}

func (e *jobEvents) LinkDone(r *run.LinkResult) {
	row := e.m.link(r)
	var files []mcpFile
	var out []mcpLeftOut
	leave := func(name, why, detail string) {
		out = append(out, mcpLeftOut{Link: row.URL, File: name, Why: why, Detail: detail})
	}
	for _, l := range r.LeftOut {
		leave(e.m.text(l.Name, mcpText), l.Why, e.m.text(l.Like, mcpText))
	}
	for _, u := range r.NotFollowed {
		leave(e.m.foundURL(u), notSupported, "")
	}
	for _, f := range r.Failures {
		leave(e.m.text(f.File.Name, mcpText), whyFailed, e.m.text(f.Err.Error(), mcpText))
	}
	for i, p := range r.Paths {
		f := r.Album.Files[i]
		path := e.m.text(relPath(e.m.cfg.DownloadDir, p), 2*mcpText)
		found := engine.Look(p, f)
		switch {
		case found.Complete:
			row.Present++
			leave(path, alreadyThere, "")
			continue
		case found.Taken:
			row.Taken++
			leave(path, nameTaken, "another file has this name here; a download leaves it alone and reports a failure")
			continue
		}
		files = append(files, mcpFile{Link: row.URL, Path: path, Bytes: max(f.Size, 0), Started: found.Started})
		row.Planned++
		row.PlannedBytes += max(f.Size, 0)
	}
	j := e.j
	j.mu.Lock()
	defer j.mu.Unlock()
	for p := range j.active {
		if p.r == r {
			delete(j.active, p)
		}
	}
	s := &j.sum
	s.Downloaded += r.Downloaded
	s.Present += row.Present
	s.Failed += r.Failed
	s.Bytes += r.Bytes
	s.Planned += len(files)
	for _, l := range out {
		j.why[l.Why]++
	}
	j.leftOut = append(j.leftOut, out...)
	for _, f := range files {
		s.PlannedBytes += f.Bytes
		s.Started += f.Started
		if f.Bytes == 0 {
			s.UnknownSizes++
		}
	}
	j.planned = append(j.planned, files...)
	if (j.kind == toolSync || j.kind == toolPreviewSync) && r.Status == run.Done && r.Files == 0 && r.Expansion == nil && len(row.MaybeOwned) == 0 && len(row.Notes) == 0 {
		j.same++
		return
	}
	j.links = append(j.links, row)
}

func (e *jobEvents) Progress(r *run.LinkResult) engine.ProgressReporter {
	p := &jobProgress{j: e.j, r: r, now: map[string]jobFile{}, there: map[string]bool{}}
	e.j.mu.Lock()
	defer e.j.mu.Unlock()
	e.j.active[p] = true
	return p
}

type jobFile struct {
	name        string
	bytes, size int64
}

// jobProgress follows the files of one link while they download.
type jobProgress struct {
	j      *job
	r      *run.LinkResult
	done   int
	failed int
	have   int
	now    map[string]jobFile
	there  map[string]bool
}

func (p *jobProgress) OnFileStart(f site.File) { p.OnFileProgress(f, 0, f.Size) }

func (p *jobProgress) OnFileProgress(f site.File, bytes, size int64) {
	p.j.mu.Lock()
	defer p.j.mu.Unlock()
	p.now[f.ID] = jobFile{f.Name, bytes, size}
}

func (p *jobProgress) OnFilePresent(f site.File) {
	p.j.mu.Lock()
	defer p.j.mu.Unlock()
	p.there[f.ID] = true
}

func (p *jobProgress) OnFileComplete(f site.File, err error) {
	p.j.mu.Lock()
	defer p.j.mu.Unlock()
	delete(p.now, f.ID)
	switch {
	case err != nil:
		p.failed++
	case p.there[f.ID]:
		p.have++
	default:
		p.done++
	}
}

func (p *jobProgress) OnAlbumComplete(site.Album, int, int) {}

// done counts files that are finished, whatever came of them. The caller
// holds j.mu.
func (j *job) done() int {
	n := j.sum.Downloaded + j.sum.Present + j.sum.Failed
	for p := range j.active {
		n += p.done + p.failed + p.have
	}
	return n
}

func (j *job) line() string {
	return fmt.Sprintf("%d of %d links, %d of %d files", len(j.links)+j.same, j.total, j.done(), j.files)
}

type mcpJob struct {
	Job   string `json:"job"`
	Kind  string `json:"kind"`
	State string `json:"state" jsonschema:"running, stopping, stopped or finished; finished says nothing about success, which is per link"`
	// Seconds is how long it ran, or has run.
	Seconds   int       `json:"seconds"`
	Links     int       `json:"links"`
	LinksDone int       `json:"links_done"`
	Files     int       `json:"files" jsonschema:"found so far on the links looked at"`
	FilesDone int       `json:"files_done"`
	Error     *mcpError `json:"error,omitempty"`
	mcpSums
	Now          []string  `json:"downloading_now,omitempty"`
	Unchanged    int       `json:"links_without_news,omitempty" jsonschema:"followed links with nothing new, not listed"`
	Results      []mcpLink `json:"results" jsonschema:"finished links"`
	NextLinks    int       `json:"next_links_offset,omitempty"`
	PlannedFiles []mcpFile `json:"planned_files,omitempty"`
	NextPlanned  int       `json:"next_files_offset,omitempty"`
	// LeftOut counts what a download would not fetch, or did not.
	LeftOut      map[string]int `json:"left_out,omitempty" jsonschema:"how many files or links were left out or failed, by reason; job_status with left_out names them"`
	LeftOutFiles []mcpLeftOut   `json:"left_out_files,omitempty"`
	NextLeftOut  int            `json:"next_left_out_offset,omitempty"`
	Folder       string         `json:"folder" jsonschema:"where the paths start"`
	Free         string         `json:"free_space,omitempty" jsonschema:"free on the disk of that folder"`
	FreeBytes    int64          `json:"free_bytes,omitempty"`
	Notes        []string       `json:"notes,omitempty"`
}

type mcpSums struct {
	Downloaded   int    `json:"downloaded"`
	Present      int    `json:"already_there"`
	Failed       int    `json:"failed"`
	Bytes        int64  `json:"bytes_downloaded"`
	Planned      int    `json:"to_download,omitempty" jsonschema:"files that a download would fetch"`
	PlannedBytes int64  `json:"planned_bytes,omitempty" jsonschema:"their size, as far as the sites give it"`
	PlannedSize  string `json:"planned_size,omitempty"`
	Started      int64  `json:"bytes_fetched_before,omitempty" jsonschema:"part of planned_bytes that is here already, in unfinished files"`
	UnknownSizes int    `json:"files_of_unknown_size,omitempty"`
}

// Reasons beside those of a run.
const (
	alreadyThere = "already_there"
	nameTaken    = "name_taken"
	notSupported = "link_not_supported"
	whyFailed    = "failed"
)

var leftOutReasons = []string{
	run.OtherType, run.OutsideDates, run.FetchedBefore, run.InEarlierLink, run.InLibrary, run.MaybeInLibrary,
	alreadyThere, nameTaken, notSupported, whyFailed,
}

type mcpLeftOut struct {
	Link   string `json:"link"`
	File   string `json:"file" jsonschema:"the file; for link_not_supported the link that was found"`
	Why    string `json:"why"`
	Detail string `json:"detail,omitempty" jsonschema:"the library entry it resembles, or what went wrong"`
}

type mcpLink struct {
	URL    string     `json:"url"`
	Site   string     `json:"site,omitempty"`
	Album  string     `json:"album,omitempty"`
	Status run.Status `json:"status"`
	Files  int        `json:"files"`

	Downloaded int `json:"downloaded,omitempty"`
	Present    int `json:"already_there,omitempty"`
	Failed     int `json:"failed,omitempty"`
	Before     int `json:"fetched_before,omitempty"`
	Excluded   int `json:"filtered_out,omitempty"`
	Duplicates int `json:"in_an_earlier_link,omitempty"`
	Owned      int `json:"in_the_library,omitempty"`
	Taken      int `json:"name_taken,omitempty" jsonschema:"another file has the name, so these would fail"`

	Planned      int   `json:"to_download,omitempty"`
	PlannedBytes int64 `json:"planned_bytes,omitempty"`
	StoppedEarly bool  `json:"stopped_early,omitempty" jsonschema:"the listing ended at posts that an earlier run saw; full looks further"`
	NotFoundRuns int   `json:"runs_not_found,omitempty" jsonschema:"runs in a row in which the site did not have it"`

	Error        *mcpError    `json:"error,omitempty"`
	Failures     []mcpFailure `json:"failures,omitempty"`
	MoreFailures int          `json:"more_failures,omitempty"`
	MaybeOwned   []string     `json:"maybe_in_the_library,omitempty" jsonschema:"they resemble a video there; left out unless include_maybe was given"`
	MoreMaybe    int          `json:"more_maybe_in_the_library,omitempty"`
	Found        int          `json:"links_found,omitempty" jsonschema:"links this post held; each has its own row"`
	NotFollowed  []string     `json:"links_not_supported,omitempty"`
	MoreNot      int          `json:"more_links_not_supported,omitempty"`
	Notes        []string     `json:"notes,omitempty"`
}

type mcpFailure struct {
	File string `json:"file"`
	Why  string `json:"why"`
}

type mcpFile struct {
	Link  string `json:"link"`
	Path  string `json:"path"`
	Bytes int64  `json:"bytes,omitempty" jsonschema:"missing when the site does not say"`
	// Started is what an unfinished download left.
	Started int64 `json:"bytes_fetched_before,omitempty"`
}

func (m *mcpServer) link(r *run.LinkResult) mcpLink {
	out := mcpLink{
		URL: m.shownURL(r.Link.URL), Site: r.Site, Status: r.Status, Files: r.Files,
		Downloaded: r.Downloaded, Present: r.Present, Failed: r.Failed,
		Before: r.Before, Excluded: r.Excluded, Duplicates: r.Duplicates, Owned: r.Owned,
		StoppedEarly: r.StoppedEarly, NotFoundRuns: r.NotFoundRuns, Error: m.explain(r.Err),
	}
	if r.Album != nil {
		out.Album = m.text(r.Album.Name, mcpText)
	}
	for i, f := range r.Failures {
		if i == mcpDetails {
			out.MoreFailures = len(r.Failures) - i
			break
		}
		out.Failures = append(out.Failures, mcpFailure{m.text(f.File.Name, mcpText), m.text(f.Err.Error(), mcpText)})
	}
	for i, f := range r.Maybe {
		if i == mcpDetails {
			out.MoreMaybe = len(r.Maybe) - i
			break
		}
		out.MaybeOwned = append(out.MaybeOwned, m.text(f.File.Name, mcpText)+" resembles "+m.text(f.Like, mcpText))
	}
	if r.StateErr != nil {
		out.Notes = append(out.Notes, "the state was not updated, so only_new will not know this run: "+m.text(r.StateErr.Error(), mcpText))
	}
	if n := len(r.RecordFailures); n > 0 {
		out.Notes = append(out.Notes, fmt.Sprintf("%d source records could not be written: %s", n, m.text(r.RecordFailures[0].Err.Error(), mcpText)))
	}
	if r.Expansion != nil {
		out.Album, out.Found = m.text(r.Expansion.Name, mcpText), len(r.Links)
		out.NotFollowed = make([]string, 0, mcpDetails)
		for i, u := range r.NotFollowed {
			if i == mcpDetails {
				out.MoreNot = len(r.NotFollowed) - i
				break
			}
			out.NotFollowed = append(out.NotFollowed, m.foundURL(u))
		}
	}
	return out
}

// view is a job as an answer shows it: a page of its links and files, or with
// in.LeftOut one of what it left out.
func (m *mcpServer) view(of *jobs.Job, in statusArgs) mcpJob {
	v := of.View()
	j := v.Detail.(*job)
	j.mu.Lock()
	defer j.mu.Unlock()
	out := mcpJob{
		Job: v.ID, Kind: j.kind, State: "finished", Seconds: int(v.Elapsed.Seconds()), Links: j.total, LinksDone: len(j.links) + j.same,
		Files: j.files, FilesDone: j.done(), Error: m.explain(v.Err), mcpSums: j.sum, Unchanged: j.same,
		Folder: m.text(m.cfg.DownloadDir, 2*mcpText), Notes: slices.Clone(j.notes),
	}
	switch {
	case !v.State.Final():
		out.State = string(v.State)
	case v.Told != nil: // a run that is stopped ends without an error
		out.State = "stopped"
	}
	if out.PlannedBytes > 0 {
		out.PlannedSize = formatSize(out.PlannedBytes)
	}
	if len(j.why) > 0 {
		out.LeftOut = maps.Clone(j.why)
	}
	if j.free >= 0 {
		out.Free, out.FreeBytes = formatSize(j.free), j.free
		if need := out.PlannedBytes - out.Started; need > j.free {
			out.Notes = append(out.Notes, fmt.Sprintf("not enough space: %s to fetch, %s free", formatSize(need), formatSize(j.free)))
		}
	}
	for p := range j.active {
		out.Downloaded += p.done
		out.Failed += p.failed
		out.Present += p.have
		for _, f := range p.now {
			line := m.text(f.name, mcpText)
			if f.size > 0 {
				line += fmt.Sprintf(" (%d%% of %s)", f.bytes*100/f.size, formatSize(f.size))
			} else if f.bytes > 0 {
				line += " (" + formatSize(f.bytes) + " so far)"
			}
			out.Now = append(out.Now, line)
		}
	}
	slices.Sort(out.Now)
	out.Now = out.Now[:min(len(out.Now), mcpDetails)]

	room := mcpAnswer
	switch {
	case in.LeftOut:
		rows := j.leftOut
		if in.Why != "" {
			rows = nil
			for _, l := range j.leftOut {
				if l.Why == in.Why {
					rows = append(rows, l)
				}
			}
		}
		out.Results = []mcpLink{}
		out.LeftOutFiles, out.NextLeftOut = previews.Part(rows, in.LeftOutFrom, mcpRows, &room)
	case j.looks():
		out.FilesDone = 0
		out.Results, out.NextLinks = previews.Part(j.links, in.Links, mcpRows, &room)
		room = max(room, mcpAnswer/2)
		out.PlannedFiles, out.NextPlanned = previews.Part(j.planned, in.Files, mcpRows, &room)
	default:
		out.Results, out.NextLinks = previews.Part(j.links, in.Links, mcpRows, &room)
	}
	if slices.ContainsFunc(out.Results, func(l mcpLink) bool { return l.Error != nil && l.Error.Code == "auth_required" }) {
		out.Notes = append(out.Notes, "a link that needs a password, login or cookies is for the person: `"+m.passwordCommand()+"` in a terminal, or `logins` and `cookies` in Spolia's config")
	}
	return out
}

// choice is what an AI may choose about a run.
type choice struct {
	onlyNew, full  bool
	missing, maybe bool
	libraries      []string
	performer      string
	since, until   string
	types          []string
	quality        string
	thumbnails     bool
	sel            run.Select
}

// library is the value --missing has for the same choice.
func (c choice) library() string {
	if len(c.libraries) == 0 {
		return fromConfig
	}
	return strings.Join(c.libraries, ",")
}

// key names the choices as filterKey does, so that a link fetched here and on
// the command line with the same ones counts as the same.
func (c choice) key() string {
	var parts []string
	add := func(name, value string) {
		if value != "" {
			parts = append(parts, name+"="+value)
		}
	}
	if c.missing {
		add("missing", c.library())
	}
	if c.maybe {
		add("maybe", "true")
	}
	if c.thumbnails {
		add("thumbnails", "true")
	}
	if len(c.types) > 0 {
		add("type", "["+strings.Join(c.types, ",")+"]")
	}
	add("performer", c.performer)
	add("quality", c.quality)
	add("since", c.since)
	add("until", c.until)
	slices.Sort(parts)
	return strings.Join(parts, " ")
}
