package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Anastylosis/Spolia/internal/config"
	"github.com/Anastylosis/Spolia/internal/input"
	"github.com/Anastylosis/Spolia/internal/state"
	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/shared/jobs"
	"github.com/Anastylosis/shared/previews"
)

type noArgs struct{}

func relPath(root, p string) string {
	if r, err := filepath.Rel(root, p); err == nil {
		return filepath.ToSlash(r)
	}
	return filepath.Base(p)
}

// supported is the handler for a link an AI gave or a page held. Stricter than
// site.Match: no port and no login, which no supported site's links have, and
// no spaces, which would start an option in a links file. Its errors do not
// repeat the link, which may hold a password.
func supported(raw string) (site.Site, error) {
	switch {
	case len(raw) > 2000:
		return nil, mcpInvalid("a link is too long")
	case strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsGraphic(r) }):
		return nil, mcpInvalid("a link has a space or an invisible character in it; give each link by itself, without options")
	case input.Check(raw) != nil:
		return nil, mcpInvalid("links must start with http:// or https://")
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Port() != "" {
		return nil, nil
	}
	return site.Match(raw), nil
}

type linksArgs struct {
	Links []string `json:"links" jsonschema:"page links as in a browser's address bar, at most 20"`
}

func (a linksArgs) check() error {
	if len(a.Links) == 0 || len(a.Links) > mcpLinks {
		return mcpInvalid("give 1 to %d links", mcpLinks)
	}
	return nil
}

type checkedLink struct {
	URL       string `json:"url"`
	Supported bool   `json:"supported"`
	Site      string `json:"site,omitempty"`
	Login     string `json:"login,omitempty" jsonschema:"for sites with members only: configured, or missing from Spolia's config"`
	Note      string `json:"note,omitempty"`
}

type checkedLinks struct {
	Links []checkedLink `json:"links"`
	Sites []string      `json:"supported_sites,omitempty"`
}

func (m *mcpServer) checkLink(_ context.Context, _ *mcp.CallToolRequest, in linksArgs) (checkedLinks, error) {
	if err := in.check(); err != nil {
		return checkedLinks{}, err
	}
	out := checkedLinks{Links: []checkedLink{}}
	for _, raw := range in.Links {
		s, err := supported(raw)
		if err != nil {
			return checkedLinks{}, err
		}
		row := checkedLink{URL: m.shownURL(raw), Supported: s != nil}
		if s == nil {
			if out.Sites == nil {
				for _, x := range site.List() {
					out.Sites = append(out.Sites, x.Name())
				}
				slices.Sort(out.Sites)
			}
			out.Links = append(out.Links, row)
			continue
		}
		row.Site = s.Name()
		if _, ok := s.(interface{ SetLogin(user, password string) }); ok {
			row.Login = "missing from Spolia's config"
			if user, password, err := m.cfg.Logins[s.Name()].Resolve(); err == nil && user != "" && password != "" {
				row.Login = "configured"
			}
		}
		if e, ok := s.(site.Expander); ok && e.Expands(raw) {
			row.Note = "a post: the links in it are downloaded, each from its own site"
		}
		out.Links = append(out.Links, row)
	}
	return out, nil
}

// choiceArgs choose what is fetched, as the flags of the same purpose do.
type choiceArgs struct {
	OnlyMissing  bool     `json:"only_missing,omitempty" jsonschema:"skip videos the person's Stash, Cove or video folder already has"`
	Libraries    []string `json:"libraries,omitempty" jsonschema:"with only_missing: the libraries to compare with, by name as check_setup lists them (library stash is stash), or all for every one; left out, the ones the person configured"`
	IncludeMaybe bool     `json:"include_maybe,omitempty" jsonschema:"with only_missing: also fetch videos that only resemble one in the library"`
	Performer    string   `json:"performer,omitempty" jsonschema:"with only_missing: look for resembling videos only among this performer's, as Stash or Cove names them"`
	Since        string   `json:"since,omitempty" jsonschema:"only creator posts from this date on, YYYY-MM-DD"`
	Until        string   `json:"until,omitempty" jsonschema:"only creator posts up to this date, YYYY-MM-DD"`
	Types        []string `json:"types,omitempty" jsonschema:"only these kinds of file: video, image, other"`
	Quality      string   `json:"quality,omitempty" jsonschema:"for studio sites: best (the default), smallest, or the largest at most this tall, such as 720"`
	Thumbnails   bool     `json:"thumbnails,omitempty" jsonschema:"fetch small previews instead of the originals, on the creator sites that have them"`
}

func (a choiceArgs) read() (choice, error) {
	how := choice{missing: a.OnlyMissing, maybe: a.IncludeMaybe, performer: strings.TrimSpace(a.Performer), since: a.Since, until: a.Until, thumbnails: a.Thumbnails}
	if !how.missing && (how.maybe || how.performer != "" || len(a.Libraries) > 0) {
		return choice{}, mcpInvalid("libraries, include_maybe and performer need only_missing")
	}
	for _, name := range a.Libraries {
		if name = strings.TrimSpace(name); name == "" || name == fromConfig || strings.Contains(name, ",") {
			return choice{}, mcpInvalid("libraries takes one name in each entry")
		}
		how.libraries = append(how.libraries, name)
	}
	if len(how.performer) > 200 {
		return choice{}, mcpInvalid("performer is too long")
	}
	for _, t := range a.Types {
		t = strings.ToLower(strings.TrimSpace(t))
		if t != "video" && t != "image" && t != "other" {
			return choice{}, mcpInvalid("types takes video, image or other, not %q", clip(t, 50))
		}
		how.types = append(how.types, t)
	}
	var err error
	if how.quality, err = checkQuality(a.Quality); err != nil {
		return choice{}, mcpInvalid("quality %v", err)
	}
	if how.sel, err = newSelect("", a.Since, a.Until, how.types); err != nil {
		return choice{}, mcpInvalid("%s", clip(err.Error(), mcpText))
	}
	if !how.sel.Since.IsZero() && !how.sel.Until.IsZero() && !how.sel.Since.Before(how.sel.Until) {
		return choice{}, mcpInvalid("since is after until, so nothing would fit")
	}
	return how, nil
}

type downloadArgs struct {
	linksArgs
	OnlyNew bool `json:"only_new,omitempty" jsonschema:"skip files any earlier run fetched, even if they have been moved since"`
	Full    bool `json:"full,omitempty" jsonschema:"with only_new: look through the whole listing of a creator, not only down to the posts seen before"`
	choiceArgs
}

func (a downloadArgs) read() ([]input.Link, choice, error) {
	if err := a.check(); err != nil {
		return nil, choice{}, err
	}
	how, err := a.choiceArgs.read()
	if err != nil {
		return nil, choice{}, err
	}
	if a.Full && !a.OnlyNew {
		return nil, choice{}, mcpInvalid("full needs only_new")
	}
	how.onlyNew, how.full = a.OnlyNew, a.Full
	var links []input.Link
	for i, raw := range a.Links {
		s, err := supported(raw)
		if err != nil {
			return nil, choice{}, err
		}
		if s == nil {
			return nil, choice{}, &mcpError{Code: "unsupported_url", Message: fmt.Sprintf("no supported site takes link %d; %s says which links work", i+1, toolCheckLink)}
		}
		links = append(links, input.Link{URL: raw, From: fmt.Sprintf("link %d", i+1)})
	}
	links, _ = input.Dedupe(links)
	return links, how, nil
}

func (m *mcpServer) fetch(ctx context.Context, req *mcp.CallToolRequest, kind string, in downloadArgs) (mcpJob, error) {
	links, how, err := in.read()
	if err != nil {
		return mcpJob{}, err
	}
	return m.start(ctx, req, kind, len(links), func(ctx context.Context, j *job) error {
		return m.runLinks(ctx, j, links, how)
	})
}

func (m *mcpServer) preview(ctx context.Context, req *mcp.CallToolRequest, in downloadArgs) (mcpJob, error) {
	return m.fetch(ctx, req, toolPreview, in)
}

func (m *mcpServer) download(ctx context.Context, req *mcp.CallToolRequest, in downloadArgs) (mcpJob, error) {
	return m.fetch(ctx, req, toolDownload, in)
}

// followList is the follow list and what can be put back on it.
type followList struct {
	followed []state.Followed
	aside    []state.Aside
}

func (m *mcpServer) readFollows() (followList, error) {
	var l followList
	st, err := m.openState(true, true)
	if err != nil {
		return l, err
	}
	defer func() { _ = st.Close() }()
	if l.followed, err = st.Follows(); err == nil {
		l.aside, err = st.SetAsides()
	}
	if err != nil {
		return l, configError{fmt.Errorf("the state cannot be read: %w", err)}
	}
	for _, f := range l.followed {
		m.learnLink(f.URL, passwordOf(f.Line))
	}
	for _, a := range l.aside {
		m.learnLink(a.URL, passwordOf(a.Line))
	}
	return l, nil
}

// passwordOf reads the password from a line of the follow list, also from one
// that no longer parses.
func passwordOf(line string) string {
	_, p, _ := strings.Cut(line, " password=")
	return strings.TrimSpace(p)
}

// follows is readFollows for no longer than a call may take.
func (m *mcpServer) follows(ctx context.Context) (followList, error) {
	return withState(ctx, m, errStateStuck, func(context.Context) (followList, error) { return m.readFollows() })
}

// withState runs f, which uses the state, for no longer than a call may take.
func withState[T any](ctx context.Context, m *mcpServer, stuck error, f func(context.Context) (T, error)) (T, error) {
	type result struct {
		out T
		err error
	}
	r, ok := bounded(ctx, m.reading, m.wait, func(ctx context.Context) (r result) {
		defer func() {
			if p := recover(); p != nil {
				r.err = errors.New("using the state failed unexpectedly")
			}
		}()
		r.out, r.err = f(ctx)
		return r
	})
	if !ok {
		var none T
		return none, stuck
	}
	return r.out, r.err
}

// bounded runs f, one at a time per gate, and gives up on it after wait. f may
// go on, and holds the gate until it is done.
func bounded[T any](ctx context.Context, gate chan struct{}, wait time.Duration, f func(context.Context) T) (T, bool) {
	var none T
	ctx, cancel := context.WithTimeout(ctx, wait)
	select {
	case gate <- struct{}{}:
	case <-ctx.Done():
		cancel()
		return none, false
	}
	done := make(chan T, 1)
	go func() {
		defer cancel()
		out := f(ctx)
		<-gate
		done <- out
	}()
	select {
	case out := <-done:
		return out, true
	case <-ctx.Done():
	}
	select {
	case out := <-done: // it gave up with ctx
		return out, true
	case <-time.After(2 * time.Second):
		return none, false
	}
}

type syncArgs struct {
	Full bool `json:"full,omitempty" jsonschema:"look through the whole listing of every creator, not only down to the posts seen before"`
	choiceArgs
}

func (m *mcpServer) sync(ctx context.Context, req *mcp.CallToolRequest, in syncArgs) (mcpJob, error) {
	return m.syncAs(ctx, req, toolSync, in)
}

func (m *mcpServer) previewSync(ctx context.Context, req *mcp.CallToolRequest, in syncArgs) (mcpJob, error) {
	return m.syncAs(ctx, req, toolPreviewSync, in)
}

func (m *mcpServer) syncAs(ctx context.Context, req *mcp.CallToolRequest, kind string, in syncArgs) (mcpJob, error) {
	how, err := in.read()
	if err != nil {
		return mcpJob{}, err
	}
	how.onlyNew, how.full = true, in.Full
	list, err := m.follows(ctx)
	if err != nil {
		return mcpJob{}, err
	}
	if len(list.followed) == 0 {
		return mcpJob{}, &mcpError{Code: "nothing_followed", Message: "no links are followed; " + m.followHint()}
	}
	links, err := followedLinks(list.followed)
	if err != nil {
		// The error may quote a line with its password.
		return mcpJob{}, configError{errors.New("the follow list has a line that cannot be read; `" + m.followingCommand() + "` shows the links, and following that one again repairs it")}
	}
	links, _ = input.Dedupe(links)
	return m.start(ctx, req, kind, len(links), func(ctx context.Context, j *job) error {
		return m.runLinks(ctx, j, links, how)
	})
}

type followingArgs struct {
	Filter     string `json:"filter,omitempty" jsonschema:"only links that contain this text, whatever its case"`
	Unfollowed bool   `json:"unfollowed,omitempty" jsonschema:"list instead the links that were taken off the list here and can be taken back"`
	Offset     int    `json:"offset,omitempty" jsonschema:"next_offset of the part before"`
}

type followedLink struct {
	URL      string `json:"url"`
	Site     string `json:"site,omitempty"`
	Added    string `json:"added"`
	Password bool   `json:"has_password,omitempty" jsonschema:"an album password is kept with it, which is never shown"`
	LastDone string `json:"last_fetched,omitempty" jsonschema:"when it was last fetched completely; missing if never"`
	NotFound int    `json:"runs_not_found,omitempty" jsonschema:"runs in a row in which the site no longer had it"`
	Removed  string `json:"unfollowed,omitempty" jsonschema:"when it was taken off the list"`
}

type followingOut struct {
	Total      int            `json:"total"`
	Links      []followedLink `json:"links"`
	NextOffset int            `json:"next_offset,omitempty"`
}

func (m *mcpServer) following(ctx context.Context, _ *mcp.CallToolRequest, in followingArgs) (followingOut, error) {
	if in.Offset < 0 {
		return followingOut{}, mcpInvalid("offset cannot be negative")
	}
	list, err := m.follows(ctx)
	if err != nil {
		return followingOut{}, err
	}
	var rows []followedLink
	add := func(f state.Followed, removed time.Time) {
		row := followedLink{
			URL: m.shownURL(f.URL), Added: when(f.Added), LastDone: when(f.LastDone), Removed: when(removed),
			NotFound: f.NotFoundRuns, Password: passwordOf(f.Line) != "",
		}
		if s := site.Match(f.URL); s != nil {
			row.Site = s.Name()
		}
		// Judged as shown, or a filter could be used to guess what is hidden.
		if strings.Contains(strings.ToLower(row.URL), strings.ToLower(in.Filter)) {
			rows = append(rows, row)
		}
	}
	if in.Unfollowed {
		for _, a := range list.aside {
			add(a.Followed, a.Removed)
		}
	} else {
		for _, f := range list.followed {
			add(f, time.Time{})
		}
	}
	room := mcpAnswer
	out := followingOut{Total: len(rows)}
	out.Links, out.NextOffset = previews.Part(rows, in.Offset, mcpRows, &room)
	return out, nil
}

// when is a time as answers write it, or "" for none.
func when(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

type statusArgs struct {
	Job   string `json:"job,omitempty" jsonschema:"the job's id; the latest one when left out"`
	Wait  int    `json:"wait_seconds,omitempty" jsonschema:"how long to wait for a running job to end, at most 50"`
	Links int    `json:"links_offset,omitempty" jsonschema:"next_links_offset of the part before"`
	Files int    `json:"files_offset,omitempty" jsonschema:"next_files_offset of the part before"`
	// LeftOut asks for what was not fetched instead of links and files.
	LeftOut     bool   `json:"left_out,omitempty" jsonschema:"list the files that were left out or failed, with the reason, instead of links and planned files"`
	Why         string `json:"left_out_why,omitempty" jsonschema:"with left_out: only this reason, as the counts in left_out name it"`
	LeftOutFrom int    `json:"left_out_offset,omitempty" jsonschema:"with left_out: next_left_out_offset of the part before"`
}

func (m *mcpServer) status(ctx context.Context, req *mcp.CallToolRequest, in statusArgs) (mcpJob, error) {
	if in.Links < 0 || in.Files < 0 || in.LeftOutFrom < 0 || in.Wait < 0 {
		return mcpJob{}, mcpInvalid("offsets and wait_seconds cannot be negative")
	}
	if !in.LeftOut && (in.Why != "" || in.LeftOutFrom != 0) {
		return mcpJob{}, mcpInvalid("left_out_why and left_out_offset need left_out")
	}
	if in.Why != "" && !slices.Contains(leftOutReasons, in.Why) {
		return mcpJob{}, mcpInvalid("left_out_why takes one of %s", strings.Join(leftOutReasons, ", "))
	}
	j, err := m.find(in.Job)
	if err != nil {
		return mcpJob{}, err
	}
	if in.Wait > 0 {
		most := min(time.Duration(min(in.Wait, 1000))*time.Second, mcpMostWait)
		if err := m.jobs.Wait(ctx, j, patience(ctx, req, most)); err != nil {
			return mcpJob{}, err
		}
	}
	return m.view(j, in), nil
}

type stopArgs struct {
	Job string `json:"job,omitempty" jsonschema:"the job's id; the latest one when left out"`
}

func (m *mcpServer) stopJob(ctx context.Context, _ *mcp.CallToolRequest, in stopArgs) (mcpJob, error) {
	j, err := m.find(in.Job)
	if err != nil {
		return mcpJob{}, err
	}
	m.end(ctx, j)
	out := m.view(j, statusArgs{})
	if out.State == string(jobs.Stopping) {
		out.Notes = append(out.Notes, "it has not stopped yet; the download folder may be on a disk or NAS that does not answer")
	}
	return out, nil
}

type setupOut struct {
	OK     bool    `json:"ok"`
	Checks []check `json:"checks"`
}

var (
	errFolderStuck = &mcpError{Code: "folder_unavailable", Message: "a folder does not answer; a network folder may be offline"}
	errStateStuck  = &mcpError{Code: "folder_unavailable", Message: "Spolia's state file does not answer; if it is on another disk or a NAS, that may be offline"}
)

func (m *mcpServer) setup(ctx context.Context, _ *mcp.CallToolRequest, _ noArgs) (setupOut, error) {
	checks, ok := bounded(ctx, m.checking, m.wait, func(ctx context.Context) (checks []check) {
		defer func() {
			if p := recover(); p != nil {
				checks = []check{{Name: "checks", Detail: "failed unexpectedly"}}
			}
		}()
		return setupChecks(ctx, m.cfg, setup{
			state: m.state, openState: state.OpenReadOnly,
			folder: func(dir string) error {
				var e *mcpError
				if errors.As(folderThere(dir), &e) {
					return errors.New(e.Message)
				}
				return mayWrite(dir)
			},
			logins:  func() error { return m.loginErr },
			noLogin: "not configured; on the command line Spolia asks when a link needs it",
		})
	})
	if !ok {
		return setupOut{}, errFolderStuck
	}
	if was, now := m.configTime, configTime(); !was.Equal(now) {
		checks = append(checks, check{Name: "config", Detail: "the config file was changed since this server started; restart the app to use it"})
	}
	out := setupOut{OK: true, Checks: []check{}}
	for _, c := range checks {
		out.OK = out.OK && c.OK
		c.Detail = m.text(c.Detail, mcpText)
		out.Checks = append(out.Checks, c)
	}
	return out, nil
}

// configTime is when the config file was last changed; zero without one.
func configTime() time.Time {
	path, err := config.Path()
	if err != nil {
		return time.Time{}
	}
	fi, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}
