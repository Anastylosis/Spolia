package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Anastylosis/Spolia/internal/input"
	"github.com/Anastylosis/Spolia/internal/state"
	"github.com/Anastylosis/Spolia/site"
)

type noArgs struct{}

func relPath(root, p string) string {
	if r, err := filepath.Rel(root, p); err == nil {
		return filepath.ToSlash(r)
	}
	return filepath.Base(p)
}

// supported is the handler for a link an AI gave. Stricter than site.Match:
// no port and no login, which no supported site's links have.
func supported(raw string) (site.Site, error) {
	if len(raw) > 2000 {
		return nil, mcpInvalid("a link is too long")
	}
	if err := input.Check(raw); err != nil {
		return nil, mcpInvalid("%v", errors.New(clip(err.Error(), mcpText)))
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
		row := checkedLink{URL: clip(m.clean(raw), 2*mcpText), Supported: s != nil}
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

type downloadArgs struct {
	linksArgs
	OnlyNew     bool     `json:"only_new,omitempty" jsonschema:"skip files any earlier run fetched, even if they have been moved since"`
	OnlyMissing bool     `json:"only_missing,omitempty" jsonschema:"skip videos the person's Stash, Cove or video folder already has"`
	Since       string   `json:"since,omitempty" jsonschema:"only creator posts from this date on, YYYY-MM-DD"`
	Until       string   `json:"until,omitempty" jsonschema:"only creator posts up to this date, YYYY-MM-DD"`
	Types       []string `json:"types,omitempty" jsonschema:"only these kinds of file: video, image, other"`
}

func (a downloadArgs) read() ([]input.Link, choice, error) {
	if err := a.check(); err != nil {
		return nil, choice{}, err
	}
	how := choice{onlyNew: a.OnlyNew, missing: a.OnlyMissing, since: a.Since, until: a.Until}
	for _, t := range a.Types {
		how.types = append(how.types, strings.ToLower(strings.TrimSpace(t)))
	}
	var err error
	if how.sel, err = newSelect("", a.Since, a.Until, how.types); err != nil {
		return nil, choice{}, mcpInvalid("%s", clip(err.Error(), mcpText))
	}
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

func (m *mcpServer) readFollows() ([]state.Followed, error) {
	st, err := m.openState(true, true)
	if err != nil {
		return nil, err
	}
	defer func() { _ = st.Close() }()
	list, err := st.Follows()
	if err != nil {
		return nil, configError{fmt.Errorf("the state cannot be read: %w", err)}
	}
	return list, nil
}

// follows is readFollows for no longer than a call may take.
func (m *mcpServer) follows(ctx context.Context) ([]state.Followed, error) {
	type read struct {
		list []state.Followed
		err  error
	}
	r, ok := bounded(ctx, m.reading, m.wait, func(context.Context) (r read) {
		defer func() {
			if p := recover(); p != nil {
				r.err = errors.New("reading the state failed unexpectedly")
			}
		}()
		r.list, r.err = m.readFollows()
		return r
	})
	if !ok {
		return nil, errStateStuck
	}
	return r.list, r.err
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

func (m *mcpServer) sync(ctx context.Context, req *mcp.CallToolRequest, _ noArgs) (mcpJob, error) {
	list, err := m.follows(ctx)
	if err != nil {
		return mcpJob{}, err
	}
	if len(list) == 0 {
		return mcpJob{}, &mcpError{Code: "nothing_followed", Message: "no links are followed; the person adds them with `spolia follow <link>`"}
	}
	links, err := followedLinks(list)
	if err != nil {
		// The error may quote a line with its password.
		return mcpJob{}, configError{errors.New("the follow list has a line that cannot be read; `spolia following` shows it")}
	}
	links, _ = input.Dedupe(links)
	return m.start(ctx, req, toolSync, len(links), func(ctx context.Context, j *job) error {
		return m.runLinks(ctx, j, links, choice{onlyNew: true})
	})
}

type followingArgs struct {
	Offset int `json:"offset,omitempty" jsonschema:"next_offset of the part before"`
}

type followedLink struct {
	URL      string `json:"url"`
	Site     string `json:"site,omitempty"`
	Added    string `json:"added"`
	LastDone string `json:"last_fetched,omitempty" jsonschema:"when it was last fetched completely; missing if never"`
	NotFound int    `json:"runs_not_found,omitempty" jsonschema:"runs in a row in which the site no longer had it"`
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
	for _, f := range list {
		row := followedLink{URL: clip(m.clean(urlLogin.ReplaceAllString(f.URL, "://")), 2*mcpText), Added: f.Added.UTC().Format(time.RFC3339), NotFound: f.NotFoundRuns}
		if s := site.Match(f.URL); s != nil {
			row.Site = s.Name()
		}
		if !f.LastDone.IsZero() {
			row.LastDone = f.LastDone.UTC().Format(time.RFC3339)
		}
		rows = append(rows, row)
	}
	room := mcpAnswer
	out := followingOut{Total: len(rows)}
	out.Links, out.NextOffset = page(rows, in.Offset, &room)
	return out, nil
}

type statusArgs struct {
	Job   string `json:"job,omitempty" jsonschema:"the job's id; the latest one when left out"`
	Wait  int    `json:"wait_seconds,omitempty" jsonschema:"how long to wait for a running job to end, at most 50"`
	Links int    `json:"links_offset,omitempty" jsonschema:"next_links_offset of the part before"`
	Files int    `json:"files_offset,omitempty" jsonschema:"next_files_offset of the part before"`
}

func (m *mcpServer) status(ctx context.Context, req *mcp.CallToolRequest, in statusArgs) (mcpJob, error) {
	if in.Links < 0 || in.Files < 0 || in.Wait < 0 {
		return mcpJob{}, mcpInvalid("offsets and wait_seconds cannot be negative")
	}
	j, err := m.find(in.Job)
	if err != nil {
		return mcpJob{}, err
	}
	if in.Wait > 0 {
		m.follow(ctx, req, j, min(time.Duration(min(in.Wait, 1000))*time.Second, mcpMostWait))
		if ctx.Err() != nil {
			return mcpJob{}, ctx.Err()
		}
	}
	return m.view(j, in.Links, in.Files), nil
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
	out := m.view(j, 0, 0)
	if out.State == "running" {
		out.State = "stopping"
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
	out := setupOut{OK: true, Checks: []check{}}
	for _, c := range checks {
		out.OK = out.OK && c.OK
		c.Detail = m.text(c.Detail, mcpText)
		out.Checks = append(out.Checks, c)
	}
	return out, nil
}
