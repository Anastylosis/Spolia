package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/term"

	"github.com/Anastylosis/Spolia/engine"
	"github.com/Anastylosis/Spolia/internal/run"
	"github.com/Anastylosis/Spolia/site"
)

// display reports a run to a person on stderr: a line per link and, on a
// terminal, one status line kept at the bottom.
type display struct {
	mu     sync.Mutex
	w      io.Writer
	tty    bool
	dryRun bool
	root   string
	json   *jsonWriter

	total, finished int
	filesDone       int
	active          map[*linkProgress]bool
	statusShown     bool
	lastDraw        time.Time
}

func newDisplay(w io.Writer, tty, dryRun bool, root string) *display {
	return &display{w: w, tty: tty, dryRun: dryRun, root: root, active: map[*linkProgress]bool{}}
}

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

func (d *display) start(total int) {
	d.mu.Lock()
	d.total = total
	d.mu.Unlock()
}

func (d *display) LinkStarted(*run.LinkResult) {}

func (d *display) LinkResolved(r *run.LinkResult) {
	if r.Expansion != nil {
		d.expanded(r)
		return
	}
	var b strings.Builder
	_, _ = fmt.Fprintf(&b, "→ %s: %d file%s", label(r), r.Files, plural(r.Files))
	var notes []string
	if r.Duplicates > 0 {
		notes = append(notes, fmt.Sprintf("%d already in an earlier link", r.Duplicates))
	}
	if r.Before > 0 {
		notes = append(notes, fmt.Sprintf("%d fetched before", r.Before))
	}
	if r.Excluded > 0 {
		notes = append(notes, fmt.Sprintf("%d outside --since/--until/--type", r.Excluded))
	}
	if r.Owned > 0 {
		notes = append(notes, fmt.Sprintf("%d in your library", r.Owned))
	}
	if len(notes) > 0 {
		_, _ = fmt.Fprintf(&b, " (skipping %s)", strings.Join(notes, ", "))
	}
	if r.StoppedEarly {
		b.WriteString("; listing stopped at posts seen before")
	}
	for _, m := range r.Maybe {
		fmt.Fprintf(&b, "\n    maybe owned: %s\n      looks like %q (%s)", m.File.Name, m.Like, m.How)
	}
	if d.dryRun && r.Album != nil {
		var total int64
		for i, p := range r.Paths {
			size := "unknown"
			if s := r.Album.Files[i].Size; s > 0 {
				size = formatSize(s)
				total += s
			}
			_, _ = fmt.Fprintf(&b, "\n    %-70s %s", d.rel(p), size)
		}
		if total > 0 {
			_, _ = fmt.Fprintf(&b, "\n    Total: %s", formatSize(total))
		}
	}
	d.println(b.String())
}

// expanded reports a link that turned into other links, which the run adds
// after it.
func (d *display) expanded(r *run.LinkResult) {
	own := 0
	if r.Expansion.Album != nil {
		own = len(r.Expansion.Album.Files)
	}
	added := len(r.Links)
	if own > 0 {
		added++
	}
	d.mu.Lock()
	d.total += added
	d.mu.Unlock()
	var b strings.Builder
	_, _ = fmt.Fprintf(&b, "→ %s: %d link%s", label(r), len(r.Links), plural(len(r.Links)))
	if own > 0 {
		_, _ = fmt.Fprintf(&b, " and %d file%s of its own", own, plural(own))
	}
	if n := len(r.NotFollowed); n > 0 {
		_, _ = fmt.Fprintf(&b, " (%d not followed: no handler takes them)", n)
		for _, u := range r.NotFollowed {
			_, _ = fmt.Fprintf(&b, "\n    not followed: %s", u)
		}
	}
	d.println(b.String())
}

func (d *display) LinkDone(r *run.LinkResult) {
	if d.json != nil {
		d.json.link(r)
	}
	d.mu.Lock()
	d.finished++
	d.mu.Unlock()

	if r.Expansion != nil && r.Status == run.Done {
		d.redraw(true)
		return
	}

	if d.dryRun && r.Status == run.Done {
		d.redraw(true)
		return
	}
	var b strings.Builder
	switch r.Status {
	case run.Done:
		_, _ = fmt.Fprintf(&b, "✓ %s: %s", label(r), counts(r))
	case run.Partial:
		_, _ = fmt.Fprintf(&b, "! %s: %s, %d failed", label(r), counts(r), r.Failed)
	case run.Skipped:
		_, _ = fmt.Fprintf(&b, "- %s: not started", r.Link.URL)
	case run.Interrupted:
		_, _ = fmt.Fprintf(&b, "- %s: interrupted, %s", label(r), counts(r))
	default:
		if r.Failed > 0 {
			_, _ = fmt.Fprintf(&b, "✗ %s: all %d files failed", label(r), r.Failed)
		} else {
			_, _ = fmt.Fprintf(&b, "✗ %s: %s", r.Link.URL, humanError(r.Err))
			if r.NotFoundRuns > 1 {
				_, _ = fmt.Fprintf(&b, " (not found on the last %d runs, since %s)", r.NotFoundRuns, r.NotFoundSince.Local().Format("2006-01-02"))
			}
		}
	}
	for _, f := range r.Failures {
		_, _ = fmt.Fprintf(&b, "\n    %s: %s", f.File.Name, humanError(f.Err))
	}
	if r.StateErr != nil {
		_, _ = fmt.Fprintf(&b, "\n    state not updated: %v", r.StateErr)
	}
	for _, f := range r.RecordFailures {
		_, _ = fmt.Fprintf(&b, "\n    no source record for %s: %v", f.File.Name, f.Err)
	}
	d.println(b.String())
}

func (d *display) Progress(*run.LinkResult) engine.ProgressReporter {
	return &linkProgress{d: d, files: map[string]int64{}}
}

func (d *display) finish(results []*run.LinkResult) {
	if d.json != nil {
		d.json.summary(results)
	}
	var done, partial, failed, skipped, downloaded, present int
	var bytes int64
	for _, r := range results {
		downloaded += r.Downloaded
		present += r.Present
		bytes += r.Bytes
		switch r.Status {
		case run.Done:
			done++
		case run.Partial:
			partial++
		case run.Skipped, run.Interrupted:
			skipped++
		default:
			failed++
		}
	}
	d.mu.Lock()
	d.clearStatus()
	d.mu.Unlock()

	parts := []string{fmt.Sprintf("%d done", done)}
	if partial > 0 {
		parts = append(parts, fmt.Sprintf("%d partial", partial))
	}
	if failed > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", failed))
	}
	if skipped > 0 {
		parts = append(parts, fmt.Sprintf("%d interrupted", skipped))
	}
	line := fmt.Sprintf("\n%d link%s: %s", len(results), plural(len(results)), strings.Join(parts, ", "))
	if !d.dryRun {
		line += fmt.Sprintf(". %d downloaded (%s), %d already here.", downloaded, formatSize(bytes), present)
	}
	_, _ = fmt.Fprintln(d.w, line)
}

func (d *display) println(s string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.clearStatus()
	_, _ = fmt.Fprintln(d.w, s)
	d.drawLocked()
}

func (d *display) redraw(force bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !force && time.Since(d.lastDraw) < 200*time.Millisecond {
		return
	}
	d.clearStatus()
	d.drawLocked()
}

func (d *display) clearStatus() {
	if d.statusShown {
		_, _ = fmt.Fprint(d.w, "\r\033[K")
		d.statusShown = false
	}
}

func (d *display) drawLocked() {
	if !d.tty || d.dryRun {
		return
	}
	var files int
	var got int64
	for lp := range d.active {
		files += len(lp.files)
		for _, n := range lp.files {
			got += n
		}
	}
	line := fmt.Sprintf("[%d/%d links] %d file%s done, %d downloading (%s so far)",
		d.finished, d.total, d.filesDone, plural(d.filesDone), files, formatSize(got))
	if w, _, err := term.GetSize(int(os.Stderr.Fd())); err == nil && w > 1 && len(line) >= w {
		line = line[:w-1]
	}
	_, _ = fmt.Fprint(d.w, line)
	d.statusShown = true
	d.lastDraw = time.Now()
}

func (d *display) rel(p string) string {
	if r, err := filepath.Rel(d.root, p); err == nil {
		return r
	}
	return p
}

// linkProgress tracks one link's transfers for the status line.
type linkProgress struct {
	d     *display
	files map[string]int64
}

func (p *linkProgress) OnFileStart(f site.File) {
	p.d.mu.Lock()
	p.d.active[p] = true
	p.files[f.ID] = 0
	p.d.mu.Unlock()
}

func (p *linkProgress) OnFileProgress(f site.File, done, _ int64) {
	p.d.mu.Lock()
	p.files[f.ID] = done
	p.d.mu.Unlock()
	p.d.redraw(false)
}

func (p *linkProgress) OnFileComplete(f site.File, err error) {
	p.d.mu.Lock()
	delete(p.files, f.ID)
	if err == nil {
		p.d.filesDone++
	}
	p.d.mu.Unlock()
	p.d.redraw(false)
}

func (p *linkProgress) OnAlbumComplete(site.Album, int, int) {
	p.d.mu.Lock()
	delete(p.d.active, p)
	p.d.mu.Unlock()
}

func label(r *run.LinkResult) string {
	name := r.Link.URL
	if r.Album != nil && r.Album.Name != "" {
		name = r.Album.Name
	}
	if r.Expansion != nil && r.Expansion.Name != "" {
		name = r.Expansion.Name
	}
	if r.Site == "" {
		return name
	}
	return r.Site + " · " + name
}

func counts(r *run.LinkResult) string {
	s := fmt.Sprintf("%d downloaded", r.Downloaded)
	if r.Bytes > 0 {
		s += " (" + formatSize(r.Bytes) + ")"
	}
	if r.Present > 0 {
		s += fmt.Sprintf(", %d already here", r.Present)
	}
	return s
}

func humanError(err error) string {
	switch errorCode(err) {
	case "unsupported_url":
		return "no site handler matches this URL"
	case "not_found":
		return "not found or empty; check the URL"
	case "auth_required":
		return "authentication required; give the link a password or configure site credentials (" + err.Error() + ")"
	case "rate_limited":
		return "rate limited by the site; try again later"
	default:
		return err.Error()
	}
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func formatSize(b int64) string {
	const (
		kB = 1024
		mB = 1024 * kB
		gB = 1024 * mB
	)
	switch {
	case b >= gB:
		return fmt.Sprintf("%.2f GB", float64(b)/float64(gB))
	case b >= mB:
		return fmt.Sprintf("%.2f MB", float64(b)/float64(mB))
	case b >= kB:
		return fmt.Sprintf("%.1f KB", float64(b)/float64(kB))
	default:
		return fmt.Sprintf("%d B", b)
	}
}
