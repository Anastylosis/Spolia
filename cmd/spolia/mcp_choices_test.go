package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Anastylosis/Spolia/internal/config"
)

func callOf(tool string, in args) *mcp.CallToolParams {
	return &mcp.CallToolParams{Name: tool, Arguments: in}
}

func with(in args, more args) args {
	out := args{}
	for _, m := range []args{in, more} {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

func TestMCPChoicesThatMakeNoSense(t *testing.T) {
	lab := newMCPLab(t, nil)
	lab.follows(t, mcpHost+"ok")
	for _, bad := range []args{
		{"include_maybe": true}, {"performer": "Hester Prynne"}, {"quality": "good"}, {"quality": "-1"}, {"types": []string{"--type"}},
		{"since": "2026-02-02", "until": "2026-02-01"}, {"until": "tomorrow"},
	} {
		lab.wantCode(t, "invalid_args", toolPreview, with(links("ok"), bad))
		lab.wantCode(t, "invalid_args", toolDownload, with(links("ok"), bad))
		lab.wantCode(t, "invalid_args", toolPreviewSync, bad)
		lab.wantCode(t, "invalid_args", toolSync, bad)
	}
	lab.wantCode(t, "invalid_args", toolPreview, with(links("ok"), args{"full": true}))
	lab.wantCode(t, "invalid_args", toolStatus, args{"left_out": true, "left_out_why": "nope"})
	lab.wantCode(t, "invalid_args", toolStatus, args{"left_out_why": "failed"})
	if len(mcpSite.seen) != 0 {
		t.Error("requests were made")
	}
}

func TestMCPPassesQualityAndThumbnailsOn(t *testing.T) {
	lab := newMCPLab(t, nil)
	mcpInto[mcpJob](t, lab, toolPreview, with(links("ok"), args{"quality": "720p", "thumbnails": true}))
	mcpSite.mu.Lock()
	defer mcpSite.mu.Unlock()
	if o := mcpSite.opts; o.Quality != "720" || !o.Thumbnails {
		t.Errorf("%+v", o)
	}
}

func TestMCPSaysWhyFilesAreLeftOut(t *testing.T) {
	lab := newMCPLab(t, func(c *mcpConfig) {
		videos := filepath.Join(filepath.Dir(c.state), "videos")
		c.cfg.Library.Source = config.Names{videos}
		if err := os.Mkdir(videos, 0o755); err != nil {
			t.Fatal(err)
		}
		for name, size := range map[string]int{"one.mp4": 5, "There Goes The Long Market Day.mp4": 99} {
			if err := os.WriteFile(filepath.Join(videos, name), make([]byte, size), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	})
	dir := filepath.Join(lab.dir, "fakehost", "mixed")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"there.mp4": "there", "other.mp4": "the person's own", "held.mp4.spolia-part": "ho"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	j := mcpInto[mcpJob](t, lab, toolPreview, links("mixed", "ok", "post"))
	want := map[string]int{alreadyThere: 1, nameTaken: 1, "in_an_earlier_link": 2, notSupported: 1}
	for why, n := range want {
		if j.LeftOut[why] != n {
			t.Errorf("%s: %d, want %d (%v)", why, j.LeftOut[why], n, j.LeftOut)
		}
	}
	// "panics" and "held" of mixed, and both files of ok.
	if j.Planned != 4 || len(j.PlannedFiles) != 4 || j.PlannedBytes != 9+4+11 || j.Started != 2 || j.FreeBytes <= 0 || j.Free == "" {
		t.Errorf("%+v", j)
	}
	rows := mcpInto[mcpJob](t, lab, toolStatus, args{"left_out": true})
	if len(rows.LeftOutFiles) != 5 || len(rows.Results) != 0 || len(rows.PlannedFiles) != 0 {
		t.Errorf("%+v", rows)
	}
	rows = mcpInto[mcpJob](t, lab, toolStatus, args{"left_out": true, "left_out_why": nameTaken})
	if len(rows.LeftOutFiles) != 1 || rows.LeftOutFiles[0].File != "fakehost/mixed/other.mp4" {
		t.Errorf("%+v", rows.LeftOutFiles)
	}

	j = mcpInto[mcpJob](t, lab, toolPreview, with(links("ok"), args{"only_missing": true, "types": []string{"video"}}))
	if j.LeftOut["in_the_library"] != 1 || j.LeftOut["other_type"] != 1 || j.Planned != 0 {
		t.Errorf("%+v", j)
	}
	j = mcpInto[mcpJob](t, lab, toolPreview, with(links("posts"), args{"since": "2026-01-15", "until": "2026-02-15"}))
	if j.LeftOut["outside_dates"] != 2 || j.Planned != 1 {
		t.Errorf("%+v", j)
	}
	lab.wantCode(t, "invalid_args", toolPreview, with(links("ok"), args{"only_missing": true, "performer": "Hester Prynne"}))
}

func TestMCPPreviewSync(t *testing.T) {
	lab := newMCPLab(t, nil)
	lab.wantCode(t, "nothing_followed", toolPreviewSync, args{})
	lab.follows(t, mcpHost+"posts")
	before := mcpTree(t, filepath.Dir(lab.dir))
	j := mcpInto[mcpJob](t, lab, toolPreviewSync, args{})
	if j.Planned != 3 || j.PlannedBytes != 6 || j.Kind != toolPreviewSync || mcpTree(t, filepath.Dir(lab.dir)) != before {
		t.Errorf("%+v", j)
	}
	if j = mcpInto[mcpJob](t, lab, toolSync, args{"since": "2026-02-01"}); j.Downloaded != 2 {
		t.Errorf("%+v", j)
	}
	if j = mcpInto[mcpJob](t, lab, toolSync, args{}); j.Downloaded != 1 {
		t.Errorf("%+v", j)
	}
	// Now the listing ends at the first page, unless it is asked for in full.
	if j = mcpInto[mcpJob](t, lab, toolDownload, with(links("posts"), args{"only_new": true})); !j.Results[0].StoppedEarly {
		t.Errorf("%+v", j)
	}
	if j = mcpInto[mcpJob](t, lab, toolPreview, with(links("posts"), args{"only_new": true, "full": true})); j.Results[0].StoppedEarly || j.LeftOut["fetched_before"] != 3 {
		t.Errorf("%+v", j)
	}
}

func TestMCPSaysWhenSpaceIsShort(t *testing.T) {
	lab := newMCPLab(t, nil)
	j := mcpInto[mcpJob](t, lab, toolPreview, links("huge"))
	if len(j.Notes) != 1 || !slices.ContainsFunc(j.Notes, func(s string) bool { return s[:16] == "not enough space" }) {
		t.Errorf("%+v", j.Notes)
	}
	lab = newMCPLab(t, func(c *mcpConfig) { c.cfg.DownloadDir = filepath.Join(c.cfg.DownloadDir, "nas") })
	if j = mcpInto[mcpJob](t, lab, toolPreview, links("ok")); len(j.Notes) != 1 || j.Free != "" {
		t.Errorf("an offline folder: %+v", j)
	}
}

// Links in a post are held to the same rules as those an AI gives.
func TestMCPLinksInAPost(t *testing.T) {
	lab := newMCPLab(t, nil)
	j := mcpInto[mcpJob](t, lab, toolDownload, links("loose/post"))
	if j.LeftOut[notSupported] != 3 || j.Links != 1 || lab.hits.Load() != 0 {
		t.Errorf("%+v", j)
	}
}
