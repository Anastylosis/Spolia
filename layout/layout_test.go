package layout

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Anastylosis/Spolia/site"
)

func TestPath(t *testing.T) {
	post := &site.Post{ID: "42", Title: "Hello", Date: time.Date(2025, 3, 5, 11, 0, 0, 0, time.UTC)}
	tests := []struct {
		name   string
		layout Layout
		album  site.Album
		file   site.File
		want   string
	}{
		{"host default", Layout{}, site.Album{Name: "Trip"}, site.File{Name: "a.mp4"}, "bunkr/Trip/a.mp4"},
		{"host without album name", Layout{}, site.Album{}, site.File{Name: "a.mp4"}, "bunkr/a.mp4"},
		{"nested folder", Layout{}, site.Album{Name: "Trip"}, site.File{Name: "a.mp4", Folder: "Day 1/Beach"}, "bunkr/Trip/Day 1/Beach/a.mp4"},
		{"creator default", Layout{}, site.Album{Name: "jane", Kind: site.KindCreator}, site.File{Name: "2025-03-05 - a.mp4", Post: post}, "bunkr/jane/2025-03-05 - a.mp4"},
		{"date prefix", Layout{Creator: "{creator}/{post_date}_{file}"}, site.Album{Name: "jane", Kind: site.KindCreator}, site.File{Name: "a.mp4", Post: post}, "jane/2025-03-05_a.mp4"},
		{"empty date drops separator", Layout{Creator: "{creator}/{post_date}_{file}"}, site.Album{Name: "jane", Kind: site.KindCreator}, site.File{Name: "a.mp4"}, "jane/a.mp4"},
		{"site prefix dropped", Layout{}, site.Album{Name: "bunkr-onlyfans-jane", Kind: site.KindCreator}, site.File{Name: "a.mp4"}, "bunkr/onlyfans-jane/a.mp4"},
		{"site-like word kept", Layout{}, site.Album{Name: "bunkrfans"}, site.File{Name: "a.mp4"}, "bunkr/bunkrfans/a.mp4"},
		{"bare site name kept", Layout{}, site.Album{Name: "bunkr"}, site.File{Name: "a.mp4"}, "bunkr/bunkr/a.mp4"},
		{"old msd shape", Layout{Host: "{album}/{file}"}, site.Album{Name: "Trip"}, site.File{Name: "a.mp4"}, "Trip/a.mp4"},
		{"unsafe names", Layout{}, site.Album{Name: "../.."}, site.File{Name: "../x.mp4", Folder: "../../etc"}, "bunkr/_/_/_/etc/_x.mp4"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.layout.Path("bunkr", &tt.album, tt.file)
			if err != nil {
				t.Fatalf("Path: %v", err)
			}
			if want := filepath.FromSlash(tt.want); got != want {
				t.Errorf("Path = %q, want %q", got, want)
			}
		})
	}
}

func TestValidate(t *testing.T) {
	for _, p := range []string{DefaultHost, DefaultCreator, "{file}", "{site}/{post_date} {post_title}/{id}_{file}"} {
		if err := Validate(p); err != nil {
			t.Errorf("Validate(%q) = %v", p, err)
		}
	}
	for _, p := range []string{"", "{album}", "{file}/{album}", "{nope}/{file}", "{album/{file}", "x{folder}/{file}"} {
		if err := Validate(p); err == nil {
			t.Errorf("Validate(%q) = nil, want error", p)
		}
	}
}

func TestPathLeavesRoomForSuffixes(t *testing.T) {
	long := strings.Repeat("é", 200) + ".mp4"
	got, err := Layout{}.Path("kemono", &site.Album{Name: "x"}, site.File{Name: long})
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(got)
	if len(name)+len(".spolia.json")+len(" (2)") > 255 || !strings.HasSuffix(name, ".mp4") {
		t.Errorf("name is %d bytes (%q...), want room for suffixes and the extension kept", len(name), name[:20])
	}
}
