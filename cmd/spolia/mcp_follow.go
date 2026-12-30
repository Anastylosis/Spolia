package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Anastylosis/Spolia/internal/config"
	"github.com/Anastylosis/Spolia/internal/state"
	"github.com/Anastylosis/Spolia/site"
)

// The follow list changes in two steps: a preview that is kept here, and a
// second call that takes its id. So nothing can happen that was not shown.

const previewLife = time.Hour

// changesFollows reports whether change_follow_list is offered. Without the
// preview it would have nothing to act on.
func (m *mcpServer) changesFollows() bool {
	return m.cfg.MCP.Allows(config.MCPAllowFollow) && !slices.Contains(m.disable, toolChangeFollow) && !slices.Contains(m.disable, toolPreviewFollow)
}

type followArgs struct {
	Follow   []string `json:"follow,omitempty" jsonschema:"links to follow, as in a browser's address bar"`
	Unfollow []string `json:"unfollow,omitempty" jsonschema:"followed links to take off the list, as list_following shows them"`
	TakeBack []string `json:"take_back,omitempty" jsonschema:"links to follow again as they were, password included, as list_following with unfollowed shows them"`
}

// What a preview says about a link.
const (
	wouldFollow   = "would_follow"
	wouldUnfollow = "would_unfollow"
	wouldTakeBack = "would_take_back"
	followSkipped = "skipped"
)

type followChange struct {
	ID       string   `json:"id"`
	URL      string   `json:"url"`
	Status   string   `json:"status" jsonschema:"would_follow, would_unfollow, would_take_back, or skipped with the reason"`
	Reason   string   `json:"reason,omitempty"`
	Site     string   `json:"site,omitempty"`
	Added    string   `json:"added,omitempty" jsonschema:"since when it was followed"`
	LastDone string   `json:"last_fetched,omitempty"`
	Password bool     `json:"has_password,omitempty" jsonschema:"an album password is kept with it, which is never shown"`
	Similar  []string `json:"similar,omitempty" jsonschema:"links on the list that may be meant or may be the same page"`
	Command  string   `json:"command,omitempty" jsonschema:"what the person can run in a terminal instead"`

	do func(*state.DB) error
}

type followPreview struct {
	PreviewID string         `json:"preview_id,omitempty" jsonschema:"for the tool that makes the changes; works once, for an hour, until the next preview; missing where there is nothing to change or no such tool"`
	Changes   []followChange `json:"changes"`
	Counts    map[string]int `json:"counts"`
	Following int            `json:"following_now" jsonschema:"links on the list now"`
	After     int            `json:"following_after"`
	Notes     []string       `json:"notes,omitempty"`
}

type keptFollow struct {
	n       int
	id      string
	made    time.Time
	changes []followChange
}

func (m *mcpServer) previewFollow(ctx context.Context, _ *mcp.CallToolRequest, in followArgs) (followPreview, error) {
	n := len(in.Follow) + len(in.Unfollow) + len(in.TakeBack)
	if n == 0 || n > mcpLinks {
		return followPreview{}, mcpInvalid("give 1 to %d links in follow, unfollow and take_back together", mcpLinks)
	}
	for _, raw := range slices.Concat(in.Unfollow, in.TakeBack) {
		if len(raw) == 0 || len(raw) > 2000 {
			return followPreview{}, mcpInvalid("a link is empty or too long")
		}
	}
	list, err := m.follows(ctx)
	if err != nil {
		return followPreview{}, err
	}
	out := followPreview{Counts: map[string]int{}, Following: len(list.followed)}
	named := map[string]bool{}
	add := func(c followChange, target string) {
		c.ID = strconv.Itoa(len(out.Changes) + 1)
		if c.Status != followSkipped {
			if named[target] {
				c.Status, c.Reason, c.Command, c.do = followSkipped, "the same link is named above", "", nil
			}
			named[target] = true
		}
		out.Counts[c.Status]++
		out.Changes = append(out.Changes, c)
	}
	for _, raw := range in.Follow {
		c, target, err := m.wouldFollow(raw, list)
		if err != nil {
			return followPreview{}, err
		}
		add(c, target)
	}
	for _, raw := range in.Unfollow {
		add(m.wouldUnfollow(raw, list))
	}
	for _, raw := range in.TakeBack {
		add(m.wouldTakeBack(raw, list))
	}
	more := out.Counts[wouldFollow] + out.Counts[wouldTakeBack]
	out.After = out.Following + more - out.Counts[wouldUnfollow]
	m.followNotes(&out, more)
	return out, nil
}

// followNotes says what the changes lead to, and how they can be made.
func (m *mcpServer) followNotes(out *followPreview, more int) {
	note := func(s string) { out.Notes = append(out.Notes, s) }
	if more > 0 {
		note("following fetches nothing now, but every later sync does, also one that a timer runs; the first fetches everything on a new link, so see preview_download for how much that is")
	}
	if out.Counts[wouldUnfollow] > 0 {
		note("syncs no longer look at an unfollowed link; its files stay, and it can be taken back with its password")
	}
	todo := more + out.Counts[wouldUnfollow]
	switch {
	case todo == 0:
		note("there is nothing to change")
	case m.changesFollows():
		out.PreviewID = m.keepFollow(out.Changes)
		for i := range out.Changes {
			out.Changes[i].Command = ""
		}
	default:
		note("this server cannot change the list; the person can run the commands in a terminal")
		if slices.ContainsFunc(out.Changes, func(c followChange) bool { return c.Status != followSkipped && c.Command == "" }) {
			note("a link without a command has something in it that is hidden here or that a shell could misread; `" + m.followingCommand() + "` in a terminal shows it as it is")
		}
	}
}

func (m *mcpServer) followingCommand() string {
	if c := m.command("following"); c != "" {
		return c
	}
	return "spolia following"
}

// keepFollow remembers the changes under a new id, in place of the preview before.
func (m *mcpServer) keepFollow(changes []followChange) string {
	m.previewMu.Lock()
	defer m.previewMu.Unlock()
	m.previewed++
	m.followed = &keptFollow{n: m.previewed, id: rand.Text(), made: m.now(), changes: slices.Clone(changes)}
	return m.followed.id
}

func skipped(url, reason string) followChange {
	return followChange{URL: url, Status: followSkipped, Reason: reason}
}

func (m *mcpServer) wouldFollow(raw string, list followList) (followChange, string, error) {
	s, err := supported(raw)
	if err != nil {
		return followChange{}, "", err
	}
	raw = strings.TrimRight(raw, "?#")
	shown := m.shownURL(raw)
	switch {
	case s == nil:
		return skipped(shown, "no supported site takes this link; check_link says which do"), "", nil
	case maskURL(raw) != raw:
		return skipped(shown, "the part shown as hidden may be a password, which this server does not take; leave it out, or the person follows the link in a terminal"), "", nil
	}
	for _, f := range list.followed {
		if sameLink(f.URL, raw) {
			return skipped(m.shownURL(f.URL), "it is followed already"), "", nil
		}
	}
	for _, a := range list.aside {
		if sameLink(a.URL, raw) {
			c, target := m.takeBack(a, list)
			return c, target, nil
		}
	}
	c := followChange{
		URL: shown, Status: wouldFollow, Site: s.Name(), Command: m.command("follow", raw),
		do: func(st *state.DB) error { return st.FollowNew(raw) },
	}
	page := func(u string) string {
		if i := strings.IndexAny(u, "?#"); i >= 0 {
			u = u[:i]
		}
		return strings.ToLower(plainLink(u))
	}
	for _, f := range list.followed {
		// One with a hidden part is likely the same page, but nobody can see that.
		if len(c.Similar) < mcpDetails && (strings.EqualFold(plainLink(f.URL), plainLink(raw)) || maskURL(f.URL) != f.URL && page(f.URL) == page(raw)) {
			c.Similar = append(c.Similar, m.shownURL(f.URL))
		}
	}
	return c, plainLink(raw), nil
}

func (m *mcpServer) wouldUnfollow(raw string, list followList) (followChange, string) {
	i, similar := m.pick(raw, len(list.followed), func(i int) string { return list.followed[i].URL })
	if i < 0 {
		return m.unknown(raw, "it is not followed; list_following shows what is", similar), ""
	}
	f := list.followed[i]
	c := m.describe(f)
	c.Status, c.Command = wouldUnfollow, m.command("unfollow", f.URL)
	c.LastDone = when(f.LastDone)
	c.do = func(st *state.DB) error { return st.SetAside(f) }
	return c, plainLink(f.URL)
}

func (m *mcpServer) wouldTakeBack(raw string, list followList) (followChange, string) {
	i, similar := m.pick(raw, len(list.aside), func(i int) string { return list.aside[i].URL })
	if i < 0 {
		return m.unknown(raw, "it was not unfollowed here; list_following with unfollowed shows what can be taken back", similar), ""
	}
	return m.takeBack(list.aside[i], list)
}

func (m *mcpServer) takeBack(a state.Aside, list followList) (followChange, string) {
	c := m.describe(a.Followed)
	if slices.ContainsFunc(list.followed, func(f state.Followed) bool { return f.URL == a.URL }) {
		c.Status, c.Reason = followSkipped, "it is followed already"
		return c, ""
	}
	c.Status, c.Command = wouldTakeBack, m.command("follow --take-back", a.URL)
	c.do = func(st *state.DB) error { return st.PutBack(a) }
	return c, plainLink(a.URL)
}

func (m *mcpServer) describe(f state.Followed) followChange {
	c := followChange{URL: m.shownURL(f.URL), Added: when(f.Added), Password: passwordOf(f.Line) != ""}
	if s := site.Match(f.URL); s != nil {
		c.Site = s.Name()
	}
	return c
}

func (m *mcpServer) unknown(raw, reason string, similar []string) followChange {
	c := skipped(m.shownURL(raw), reason)
	if len(similar) > 0 {
		c.Reason, c.Similar = "several links on the list fit it, so none is chosen", similar
	}
	return c
}

// pick finds the link that raw names: as answers show it, or written a little
// differently. If several fit, it returns -1 and those. What is hidden is never
// compared, or it could be guessed here.
func (m *mcpServer) pick(raw string, n int, url func(int) string) (int, []string) {
	masked := maskURL(raw)
	for _, fits := range []func(string) bool{
		func(u string) bool { return u == raw && masked == raw },
		func(u string) bool { return m.shownURL(u) == m.shownURL(raw) },
		func(u string) bool { return sameLink(maskURL(u), masked) },
		func(u string) bool { return strings.EqualFold(plainLink(maskURL(u)), plainLink(masked)) },
	} {
		found := -1
		var all []string
		for i := range n {
			if fits(url(i)) {
				found, all = i, append(all, m.shownURL(url(i)))
			}
		}
		if len(all) == 1 {
			return found, nil
		}
		if len(all) > 1 {
			return -1, all[:min(len(all), mcpDetails)]
		}
	}
	return -1, nil
}

func sameLink(a, b string) bool { return plainLink(a) == plainLink(b) }

// plainLink is a link without what does not tell pages apart.
func plainLink(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	host := strings.TrimPrefix(strings.ToLower(u.Host), "www.")
	out := host + strings.TrimRight(u.EscapedPath(), "/")
	if u.RawQuery != "" {
		out += "?" + u.RawQuery
	}
	if u.Fragment != "" {
		out += "#" + u.Fragment
	}
	return out
}

type changeArgs struct {
	PreviewID string   `json:"preview_id" jsonschema:"the preview_id of the preview that the person has agreed to"`
	Only      []string `json:"only,omitempty" jsonschema:"make only these changes of the preview, by their id; without it all of them"`
}

type followDone struct {
	ID     string `json:"id"`
	URL    string `json:"url"`
	Status string `json:"status" jsonschema:"followed, unfollowed, taken_back, changed (the list changed since the preview, so it was left alone), failed or not_done"`
	Reason string `json:"reason,omitempty"`
}

type followResult struct {
	Changes   []followDone   `json:"changes"`
	Counts    map[string]int `json:"counts"`
	Following int            `json:"following_now"`
	Notes     []string       `json:"notes,omitempty"`
}

var errStateHalf = &mcpError{Code: "folder_unavailable", Message: "Spolia's state file does not answer, so it is not known whether the changes were made, or still will be; list_following shows it once the file answers"}

func (m *mcpServer) changeFollow(ctx context.Context, _ *mcp.CallToolRequest, in changeArgs) (followResult, error) {
	todo, kept, err := m.claimFollow(in)
	if err != nil {
		return followResult{}, err
	}
	var began atomic.Bool
	out, err := withState(ctx, m, errStateHalf, func(ctx context.Context) (followResult, error) {
		began.Store(true)
		// It may have waited for its turn. Past the hour, or once the call is
		// given up, nothing may happen any more.
		if err := ctx.Err(); err != nil {
			m.giveBack(kept)
			return followResult{}, err
		}
		if m.now().Sub(kept.made) > previewLife {
			return followResult{}, errNoPreview
		}
		st, err := m.openState(false, true)
		if err != nil {
			m.giveBack(kept)
			return followResult{}, err
		}
		defer func() { _ = st.Close() }()
		out := followResult{Counts: map[string]int{}}
		stopped := ""
		for _, c := range todo {
			row := followDone{ID: c.ID, URL: c.URL, Status: map[string]string{wouldFollow: "followed", wouldUnfollow: "unfollowed", wouldTakeBack: "taken_back"}[c.Status]}
			if stopped == "" && ctx.Err() != nil {
				stopped = "the call was stopped"
			}
			if stopped != "" {
				row.Status, row.Reason = "not_done", stopped
			} else if err := c.do(st); errors.Is(err, state.ErrChanged) {
				row.Status, row.Reason = "changed", "the list changed since the preview; make a new one"
			} else if err != nil {
				row.Status, row.Reason = "failed", m.text(err.Error(), mcpText)
				stopped = "a change before it failed"
			}
			out.Counts[row.Status]++
			out.Changes = append(out.Changes, row)
		}
		list, err := st.Follows()
		if err != nil {
			out.Notes = append(out.Notes, "the list could not be read again: "+m.text(err.Error(), mcpText))
		}
		out.Following = len(list)
		if out.Counts["unfollowed"] > 0 {
			out.Notes = append(out.Notes, "to undo the unfollowing, call preview_follow_list with take_back")
		}
		if out.Counts["followed"] > 0 {
			note := "nothing was fetched yet"
			if !slices.Contains(m.disable, toolPreviewSync) {
				note += "; " + toolPreviewSync + " says what the next sync would fetch"
			}
			out.Notes = append(out.Notes, note)
		}
		return out, nil
	})
	if err != nil && !began.Load() {
		// Another look at the state never came back, so this one had no turn.
		m.giveBack(kept)
		err = errStateStuck
	}
	return out, err
}

var errNoPreview = &mcpError{Code: "no_preview", Message: "there is no preview with this id: it was used, is older than an hour, or a newer one replaced it; call preview_follow_list again and show the person the new one"}

// claimFollow takes the preview out, so that it works once. A call that is
// wrong in itself leaves it.
func (m *mcpServer) claimFollow(in changeArgs) ([]followChange, *keptFollow, error) {
	m.previewMu.Lock()
	defer m.previewMu.Unlock()
	kept := m.followed
	if kept == nil || in.PreviewID != kept.id || m.now().Sub(kept.made) > previewLife {
		return nil, nil, errNoPreview
	}
	var todo []followChange
	for _, c := range kept.changes {
		if c.do != nil && (in.Only == nil || slices.Contains(in.Only, c.ID)) {
			todo = append(todo, c)
		}
	}
	if in.Only != nil {
		if len(in.Only) == 0 {
			return nil, nil, mcpInvalid("only is empty: name at least one change, or leave it out for all of them")
		}
		for i, id := range in.Only {
			if slices.Contains(in.Only[:i], id) || !slices.ContainsFunc(todo, func(c followChange) bool { return c.ID == id }) {
				return nil, nil, mcpInvalid("only: the preview has no change with the id %q, or it is named twice", clip(id, 50))
			}
		}
	}
	m.followed = nil
	return todo, kept, nil
}

// giveBack returns a preview that nothing was done with, unless a newer one
// was made meanwhile, used or not.
func (m *mcpServer) giveBack(kept *keptFollow) {
	m.previewMu.Lock()
	defer m.previewMu.Unlock()
	if m.previewed == kept.n {
		m.followed = kept
	}
}

// followHint names the command that adds links, for an empty list.
func (m *mcpServer) followHint() string {
	c := m.command("follow")
	if c == "" {
		c = "spolia follow"
	}
	return fmt.Sprintf("the person adds them with `%s <link>` in a terminal", c)
}
