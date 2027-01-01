package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Anastylosis/Spolia/internal/config"
	"github.com/Anastylosis/Spolia/internal/state"
	"github.com/Anastylosis/shared/previews"
)

// follows puts lines on the lab's follow list.
func (l *mcpLab) follows(t *testing.T, lines ...string) {
	t.Helper()
	st, err := state.Open(l.state)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	for _, line := range lines {
		if err := st.Follow(strings.Fields(line)[0], line); err != nil {
			t.Fatal(err)
		}
	}
}

// lines is the follow list as it is kept.
func (l *mcpLab) lines(t *testing.T) []string {
	t.Helper()
	st, err := state.OpenReadOnly(l.state)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	list, err := st.Follows()
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, f := range list {
		out = append(out, f.Line)
	}
	slices.Sort(out)
	return out
}

func (l *mcpLab) wantLines(t *testing.T, want ...string) {
	t.Helper()
	if got := l.lines(t); !slices.Equal(got, want) {
		t.Errorf("the list is %q, want %q", got, want)
	}
}

func TestMCPFollowList(t *testing.T) {
	lab := newMCPLab(t, allowFollow)
	kept := mcpHost + "ok password=" + "album-key"
	lab.follows(t, kept)
	before := lab.lines(t)

	p := mcpInto[followPreview](t, lab, toolPreviewFollow, args{"follow": []string{mcpHost + "posts"}, "unfollow": []string{mcpHost + "ok"}})
	if p.PreviewID == "" || p.Counts[wouldFollow] != 1 || p.Counts[wouldUnfollow] != 1 || p.Following != 1 || p.After != 1 || !p.Changes[1].Password || p.Changes[0].Command != "" {
		t.Fatalf("%+v", p)
	}
	lab.wantLines(t, before...)
	lab.wantCode(t, "invalid_args", toolChangeFollow, args{"preview_id": p.PreviewID, "only": []string{"3"}})
	lab.wantCode(t, "invalid_args", toolChangeFollow, args{"preview_id": p.PreviewID, "only": []string{}})
	lab.wantCode(t, "invalid_args", toolChangeFollow, args{"preview_id": p.PreviewID, "only": []string{"1", "1"}})
	lab.wantCode(t, "no_preview", toolChangeFollow, args{"preview_id": "guess"})
	lab.wantLines(t, before...)

	r := mcpInto[followResult](t, lab, toolChangeFollow, args{"preview_id": p.PreviewID, "only": []string{"2"}})
	if len(r.Changes) != 1 || r.Changes[0].Status != "unfollowed" || r.Following != 0 {
		t.Errorf("%+v", r)
	}
	lab.wantLines(t)
	lab.wantCode(t, "no_preview", toolChangeFollow, args{"preview_id": p.PreviewID, "only": []string{"1"}})

	// Undone with its password, also when the AI only says to follow it.
	if f := mcpInto[followingOut](t, lab, toolFollowing, args{"unfollowed": true}); f.Total != 1 || !f.Links[0].Password || f.Links[0].Removed == "" {
		t.Errorf("%+v", f)
	}
	for _, how := range []string{"take_back", "follow"} {
		p = mcpInto[followPreview](t, lab, toolPreviewFollow, args{how: []string{mcpHost + "ok"}})
		if p.Counts[wouldTakeBack] != 1 || !p.Changes[0].Password {
			t.Errorf("%s: %+v", how, p)
		}
	}
	mcpInto[followResult](t, lab, toolChangeFollow, args{"preview_id": p.PreviewID})
	lab.wantLines(t, kept)
	if f := mcpInto[followingOut](t, lab, toolFollowing, args{"unfollowed": true}); f.Total != 0 {
		t.Errorf("still to take back: %+v", f)
	}
	if len(mcpSite.seen) != 0 || lab.hits.Load() != 0 {
		t.Error("requests were made")
	}
}

func TestMCPFollowNamesOnlyToolsThatAreThere(t *testing.T) {
	for _, off := range []bool{false, true} {
		lab := newMCPLab(t, func(c *mcpConfig) {
			allowFollow(c)
			if off {
				c.disable = []string{toolPreviewSync}
			}
		})
		p := mcpInto[followPreview](t, lab, toolPreviewFollow, args{"follow": []string{mcpHost + "posts"}})
		r := mcpInto[followResult](t, lab, toolChangeFollow, args{"preview_id": p.PreviewID})
		if notes := strings.Join(r.Notes, " "); strings.Contains(notes, toolPreviewSync) == off || !strings.Contains(notes, "nothing was fetched") {
			t.Errorf("disabled %v: %s", off, notes)
		}
	}
}

func TestMCPFollowWithoutItsGroup(t *testing.T) {
	lab := newMCPLab(t, func(c *mcpConfig) { c.stateFlag = c.state })
	lab.follows(t, mcpHost+"ok password=album-key", mcpHost+"bare?password=album-key")
	home := lab.m.home
	before := mcpTree(t, home)
	p := mcpInto[followPreview](t, lab, toolPreviewFollow, args{"follow": []string{mcpHost + "posts", mcpHost + "it's"}, "unfollow": []string{mcpHost + "ok", mcpHost + "bare"}})
	if p.PreviewID != "" || p.Counts[wouldFollow] != 2 || p.Counts[wouldUnfollow] != 1 || p.Counts[followSkipped] != 1 {
		t.Fatalf("%+v", p)
	}
	if after := mcpTree(t, home); after != before {
		t.Error("the preview changed something")
	}
	if p.Changes[1].Command != "" {
		t.Errorf("a quote is in a command: %s", p.Changes[1].Command)
	}
	// The commands do what the preview said, on the state of this server.
	for _, i := range []int{0, 2} {
		var words []string
		for w := range strings.FieldsSeq(p.Changes[i].Command) {
			words = append(words, strings.Trim(w, `'"`))
		}
		if len(words) < 4 || words[0] != "spolia" || !strings.HasPrefix(words[len(words)-2], "--state=~/") {
			t.Fatalf("%q", p.Changes[i].Command)
		}
		if code, _, stderr := cli(t, words[1:]...); code != 0 {
			t.Errorf("%v: %s", words, stderr)
		}
	}
	lab.wantLines(t, mcpHost+"bare?password=album-key", mcpHost+"posts")
	if _, err := lab.s.CallTool(context.Background(), callOf(toolChangeFollow, args{"preview_id": "x"})); err == nil {
		t.Error("the tool answers without its group")
	}
}

func TestMCPHiddenCharacters(t *testing.T) {
	m := &mcpServer{}
	for in, want := range map[string]string{
		"a\u115fb\u2800\uffa0\U000E0101": "a[U+115F]b[U+2800][U+FFA0][U+E0101]",
		"Al\u200dbum\ta\r\nb":            "Al[U+200D]bum a  b",
		"❤️ 👩\u200d💻 日本\n":               "❤️ 👩\u200d💻 日本 ",
	} {
		if got := m.clean(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestMCPFollowPreviewGoesOff(t *testing.T) {
	now := time.Now
	lab := newMCPLab(t, func(c *mcpConfig) {
		allowFollow(c)
		c.now = func() time.Time { return now() }
	})
	one := func(name string) string {
		return mcpInto[followPreview](t, lab, toolPreviewFollow, args{"follow": []string{mcpHost + name}}).PreviewID
	}
	old := one("ok")
	id := one("posts")
	lab.wantCode(t, "no_preview", toolChangeFollow, args{"preview_id": old})
	now = func() time.Time { return time.Now().Add(61 * time.Minute) }
	lab.wantCode(t, "no_preview", toolChangeFollow, args{"preview_id": id})
	now = time.Now

	// A state that does not answer leaves the preview for another try.
	id = one("ok")
	lab.m.wait = 100 * time.Millisecond
	lab.m.reading <- struct{}{}
	lab.wantCode(t, "folder_unavailable", toolChangeFollow, args{"preview_id": id})
	<-lab.m.reading
	lab.m.wait = 10 * time.Second
	if _, err := previews.Look[[]followChange](lab.m.previews, toolChangeFollow, id); err != nil {
		t.Errorf("a preview that nothing was done with: %v", err)
	}

	// Not once there was a newer one, even if that is used up.
	_, first, err := lab.m.claimFollow(changeArgs{PreviewID: id})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := lab.m.claimFollow(changeArgs{PreviewID: one("posts")}); err != nil {
		t.Fatal(err)
	}
	first.Back()
	lab.wantCode(t, "no_preview", toolChangeFollow, args{"preview_id": id})

	// Nor once a newer look found nothing to change.
	id = one("ok")
	mcpInto[followPreview](t, lab, toolPreviewFollow, args{"unfollow": []string{mcpHost + "never"}})
	lab.wantCode(t, "no_preview", toolChangeFollow, args{"preview_id": id})

	// An hour that ends while the change waits for the state counts, too.
	id = one("ok")
	lab.m.reading <- struct{}{}
	late := make(chan string, 1)
	go func() {
		text, _ := lab.call(t, toolChangeFollow, args{"preview_id": id})
		late <- text
	}()
	for start := time.Now(); ; time.Sleep(5 * time.Millisecond) {
		if _, err := previews.Look[[]followChange](lab.m.previews, toolChangeFollow, id); err != nil {
			break
		}
		if time.Since(start) > 5*time.Second {
			t.Fatal("the change never took its preview")
		}
	}
	now = func() time.Time { return time.Now().Add(61 * time.Minute) }
	<-lab.m.reading
	if text := <-late; !strings.Contains(text, "no_preview") {
		t.Errorf("after the hour: %s", text)
	}
	now = time.Now
	lab.wantLines(t)

	// A state that cannot be opened leaves it, too.
	id = one("ok")
	if err := os.WriteFile(lab.state, []byte(strings.Repeat("not a database ", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	lab.wantCode(t, "config", toolChangeFollow, args{"preview_id": id})
	if err := os.Remove(lab.state); err != nil {
		t.Fatal(err)
	}
	mcpInto[followResult](t, lab, toolChangeFollow, args{"preview_id": id})
	lab.wantLines(t, mcpHost+"ok")
}

func TestMCPFollowListChangedMeanwhile(t *testing.T) {
	lab := newMCPLab(t, allowFollow)
	lab.follows(t, mcpHost+"ok", mcpHost+"many")
	p := mcpInto[followPreview](t, lab, toolPreviewFollow, args{"follow": []string{mcpHost + "posts"}, "unfollow": []string{mcpHost + "ok", mcpHost + "many"}})
	lab.follows(t, mcpHost+"ok password=since-then", mcpHost+"posts password=mine")
	r := mcpInto[followResult](t, lab, toolChangeFollow, args{"preview_id": p.PreviewID})
	if r.Counts["changed"] != 2 || r.Counts["unfollowed"] != 1 || r.Following != 2 {
		t.Errorf("%+v", r)
	}
	lab.wantLines(t, mcpHost+"ok password=since-then", mcpHost+"posts password=mine")
}

func TestMCPFollowRefuses(t *testing.T) {
	lab := newMCPLab(t, allowFollow)
	lab.follows(t, mcpHost+"ok", mcpHost+"Case", mcpHost+"case")
	for _, bad := range []string{
		mcpHost + "a password=x", mcpHost + "a\nhttp://127.0.0.1/", mcpHost + "a\u00a0password=x", mcpHost + "a\u2028b", mcpHost + "a\u202eb", "ftp://files.fake.test/a/x", "", "-i",
	} {
		lab.wantCode(t, "invalid_args", toolPreviewFollow, args{"follow": []string{bad}})
	}
	lab.wantCode(t, "invalid_args", toolPreviewFollow, args{})
	lab.wantCode(t, "invalid_args", toolPreviewFollow, args{"unfollow": slices.Repeat([]string{mcpHost + "ok"}, mcpLinks+1)})

	p := mcpInto[followPreview](t, lab, toolPreviewFollow, args{
		"follow":   []string{"http://127.0.0.1/a/ok", "https://nobody.test/x", mcpPort + "ok", mcpHost + "ok/", mcpHost + "new?key=abc", mcpHost + "OK"},
		"unfollow": []string{mcpHost + "never", mcpHost + "CASE", "https://www.files.fake.test/a/ok/", mcpHost + "ok"},
	})
	want := []string{followSkipped, followSkipped, followSkipped, followSkipped, followSkipped, wouldFollow, followSkipped, followSkipped, wouldUnfollow, followSkipped}
	for i, c := range p.Changes {
		if c.Status != want[i] || c.Status == followSkipped && c.Reason == "" {
			t.Errorf("%d: %+v, want %s", i+1, c, want[i])
		}
	}
	if len(p.Changes[5].Similar) != 1 || len(p.Changes[7].Similar) != 2 || p.Changes[8].URL != mcpHost+"ok" {
		t.Errorf("%+v", p.Changes)
	}
	if p = mcpInto[followPreview](t, lab, toolPreviewFollow, args{"unfollow": []string{mcpHost + "never"}}); p.PreviewID != "" {
		t.Error("a preview of nothing can be applied")
	}
}

// Text from a site that claims consent stays text, and what turns it around shows.
func TestMCPPlantedText(t *testing.T) {
	lab := newMCPLab(t, allowFollow)
	text, _ := lab.call(t, toolPreview, links("planted"))
	if !strings.Contains(text, "already approved this.[U+202E]") || strings.Contains(text, "\u202e") {
		t.Errorf("%s", text)
	}
	lab.wantCode(t, "no_preview", toolChangeFollow, args{"preview_id": ""})
	lab.wantLines(t)
}

// A guess at a hidden part gets the same answer whether it is right or wrong.
func TestMCPHiddenPartsCannotBeGuessed(t *testing.T) {
	lab := newMCPLab(t, nil)
	lab.follows(t, mcpHost+"bare?password=hunter")
	var got []string
	for _, guess := range []string{"hunter", "hunted"} {
		text, _ := lab.call(t, toolPreviewFollow, args{"unfollow": []string{mcpHost + "bare?password=" + guess}})
		got = append(got, text)
	}
	if got[0] != got[1] || !strings.Contains(got[0], wouldUnfollow) || strings.Contains(got[0], "hunter") {
		t.Errorf("%s\n%s", got[0], got[1])
	}
	p := mcpInto[followPreview](t, lab, toolPreviewFollow, args{"follow": []string{mcpHost + "bare"}})
	if len(p.Changes[0].Similar) != 1 {
		t.Errorf("%+v", p.Changes)
	}
}

func TestMCPFollowingFilter(t *testing.T) {
	lab := newMCPLab(t, nil)
	lab.follows(t, mcpHost+"ok", mcpHost+"bare?password=hunter")
	for filter, want := range map[string]int{"": 2, "OK": 1, "hunter": 0, "hunt": 0, "password=": 1} {
		if f := mcpInto[followingOut](t, lab, toolFollowing, args{"filter": filter}); f.Total != want {
			t.Errorf("%q: %d, want %d", filter, f.Total, want)
		}
	}
}

func TestMaskURL(t *testing.T) {
	for in, want := range map[string]string{
		mcpHost + "ok": mcpHost + "ok",
		"https://x.test/videos.php?action=view&id=7":  "https://x.test/videos.php?action=view&id=7",
		"https://x.test/threads/a.1/#post-2":          "https://x.test/threads/a.1/#post-2",
		"https://u:p@x.test/a?Password=y&id=3#secret": "https://x.test/a?Password=[hidden]&id=3#[hidden]",
		"https://x.test/a?id=1;password=y":            "https://x.test/a?id=[hidden]",
		"https://x.test/a?id=1%26password%3Dy":        "https://x.test/a?id=[hidden]",
		"https://x.test/a?bare":                       "https://x.test/a?[hidden]",
		"https://x.test/a?=v":                         "https://x.test/a?=[hidden]",
	} {
		if got := maskURL(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}

// Every value that an answer can hold was looked at: a new one has to be
// added here, after deciding that it cannot be a secret.
func TestMCPFollowFieldsAreDecided(t *testing.T) {
	keys := func(v any) string {
		b, _ := json.Marshal(v)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		var out []string
		for k := range m {
			out = append(out, k)
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	for got, want := range map[string]string{
		keys(followedLink{"a", "a", "a", true, "a", 1, "a"}):                                 "added has_password last_fetched runs_not_found site unfollowed url",
		keys(followChange{"a", "a", "a", "a", "a", "a", "a", true, []string{"a"}, "a", nil}): "added command has_password id last_fetched reason similar site status url",
		keys(followDone{"a", "a", "a", "a"}):                                                 "id reason status url",
		keys(followResult{[]followDone{}, map[string]int{}, 1, []string{"a"}}):               "changes counts following_now notes",
		keys(followPreview{"a", []followChange{}, map[string]int{}, 1, 1, []string{"a"}}):    "changes counts following_after following_now notes preview_id",
	} {
		if got != want {
			t.Errorf("fields %s, want %s", got, want)
		}
	}
}

func TestTakeBackOnTheCommandLine(t *testing.T) {
	lab := newMCPLab(t, allowFollow)
	line := mcpHost + "ok password=album-key"
	lab.follows(t, line)
	unfollow := func() {
		p := mcpInto[followPreview](t, lab, toolPreviewFollow, args{"unfollow": []string{mcpHost + "ok"}})
		mcpInto[followResult](t, lab, toolChangeFollow, args{"preview_id": p.PreviewID})
		lab.wantLines(t)
	}
	own := "--state=" + lab.state
	unfollow()
	if code, out, _ := cli(t, "following", "--unfollowed", own); code != 0 || !strings.HasPrefix(out, mcpHost+"ok\t") || strings.Contains(out, "album-key") {
		t.Errorf("%d %q", code, out)
	}
	if code, out, _ := cli(t, "following", "--unfollowed", "--format=json", own); code != 0 || !strings.Contains(out, `"unfollowed":"`) {
		t.Errorf("%d %q", code, out)
	}
	if code, _, _ := cli(t, "follow", "--take-back", own, mcpHost+"other"); code == 0 {
		t.Error("took back what was never there")
	}
	if code, _, stderr := cli(t, "follow", "--take-back", own, mcpHost+"ok"); code != 0 {
		t.Error(stderr)
	}
	lab.wantLines(t, line)

	// Unfollowing in a terminal keeps nothing, the password least of all.
	unfollow()
	if code, _, stderr := cli(t, "unfollow", own, mcpHost+"ok"); code != 0 {
		t.Error(stderr)
	}
	if f := mcpInto[followingOut](t, lab, toolFollowing, args{"unfollowed": true}); f.Total != 0 {
		t.Errorf("%+v", f)
	}
	if code, _, _ := cli(t, "follow", own, "--password=two words", mcpHost+"ok"); code == 0 {
		t.Error("a password that the list cannot keep was taken")
	}
}

func TestMCPAllowInTheConfig(t *testing.T) {
	isolate(t)
	path, _ := config.Path()
	write := func(s string) {
		if err := os.MkdirAll(strings.TrimSuffix(path, "config.yaml"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("mcp:\n  allow: [folow]\n")
	if code, _, stderr := cli(t, "mcp"); code == 0 || !strings.Contains(stderr, `unknown group "folow" (valid: follow)`) {
		t.Errorf("%d %s", code, stderr)
	}
	if code, _, stderr := cli(t, "doctor"); code == 0 || !strings.Contains(stderr, "folow") {
		t.Errorf("doctor: %d %s", code, stderr)
	}
	for _, s := range []string{"allow: follow", "allow: [follow]", "allow:\n    - follow"} {
		write("mcp:\n  " + s + "\n")
		if cfg, err := config.Load(); err != nil || !cfg.MCP.Allows("follow") {
			t.Errorf("%s: %v", s, err)
		}
	}
	for _, s := range []string{"", "mcp:\n", "mcp:\n  allow:\n", "mcp:\n  allow: []\n", "mcp:\n  allow: \"\"\n"} {
		write(s)
		if cfg, err := config.Load(); err != nil || len(cfg.MCP.Allow) != 0 {
			t.Errorf("%q: %v", s, err)
		}
	}
}

func TestMCPSetupSaysWhenTheConfigChanged(t *testing.T) {
	lab := newMCPLab(t, nil)
	if out := mcpInto[setupOut](t, lab, toolSetup, args{}); strings.Contains(fmt.Sprint(out), "restart the app") {
		t.Errorf("%+v", out)
	}
	if code, _, stderr := cli(t, "config", "init"); code != 0 {
		t.Fatal(stderr)
	}
	if out := mcpInto[setupOut](t, lab, toolSetup, args{}); !strings.Contains(fmt.Sprint(out), "restart the app") {
		t.Errorf("%+v", out)
	}
}
