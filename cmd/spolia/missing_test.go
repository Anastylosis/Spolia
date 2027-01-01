package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Anastylosis/Spolia/internal/config"
	"github.com/Anastylosis/Spolia/site"
)

func TestMissingFilter(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Rainy Day at the Lighthouse.mp4"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	album := &site.Album{Files: []site.File{
		{ID: "1", Name: "Rainy.Day.at.the.Lighthouse.1080p.mp4"},
		{ID: "2", Name: "Rainy Day at the Lighthouse Part 2.mp4"},
		{ID: "3", Name: "Something Else Entirely.mp4"},
		{ID: "4", Name: "cover.jpg"},
	}}

	for _, tt := range []struct {
		maybe bool
		want  []string
	}{{false, []string{"3", "4"}}, {true, []string{"2", "3", "4"}}} {
		f, err := missingFilter(context.Background(), []source{{name: dir}}, config.LibraryConfig{}, "", tt.maybe, io.Discard)
		if err != nil {
			t.Fatalf("missingFilter: %v", err)
		}
		fr, err := f(context.Background(), "x", album)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, file := range fr.Album.Files {
			got = append(got, file.ID)
		}
		if strings.Join(got, ",") != strings.Join(tt.want, ",") {
			t.Errorf("maybe=%v: kept %v, want %v", tt.maybe, got, tt.want)
		}
		if fr.Owned != 1 || len(fr.Maybe) != 1 {
			t.Errorf("owned %d, maybe %d; want 1 and 1", fr.Owned, len(fr.Maybe))
		}
	}
}

// fakeCove serves these videos, as JSON, to a library that reads it.
func fakeCove(t *testing.T, videos ...string) config.ServerConfig {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `{"totalCount":%d,"items":[%s]}`, len(videos), strings.Join(videos, ","))
	}))
	t.Cleanup(ts.Close)
	return config.ServerConfig{Type: "cove", URL: ts.URL}
}

func TestMissingFromSeveralLibraries(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Rainy Day at the Lighthouse.mp4"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	lc := config.LibraryConfig{Servers: map[string]config.ServerConfig{
		"attic": fakeCove(t, `{"id":1,"title":"Moonlit Picnic","performers":[{"id":1,"name":"Ada Placeholder"}]}`),
		"barn":  fakeCove(t, `{"id":1,"title":"Long Market Day"}`),
	}}
	album := &site.Album{Files: []site.File{
		{ID: "folder", Name: "Rainy Day at the Lighthouse.mp4"},
		{ID: "attic", Name: "Moonlit.Picnic.720p.mp4"},
		{ID: "barn", Name: "Long Market Day.mp4"},
		{ID: "new", Name: "Something Else Entirely.mp4"},
	}}
	for flag, want := range map[string]string{
		"attic":                "folder,barn,new",
		"attic,barn":           "folder,new",
		"all":                  "folder,new",
		"barn, " + dir:         "attic,new",
		"all,attic,," + dir:    "new",
		filepath.Join(dir, ""): "attic,barn,new",
	} {
		srcs, err := librarySources(flag, lc)
		if err != nil {
			t.Fatalf("%s: %v", flag, err)
		}
		f, err := missingFilter(context.Background(), srcs, lc, "", false, io.Discard)
		if err != nil {
			t.Fatalf("%s: %v", flag, err)
		}
		fr, err := f(context.Background(), "x", album)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, file := range fr.Album.Files {
			got = append(got, file.ID)
		}
		if strings.Join(got, ",") != want {
			t.Errorf("--missing=%s: kept %v, want %s", flag, got, want)
		}
	}

	srcs, _ := librarySources("all", lc)
	if _, err := missingFilter(context.Background(), srcs, lc, "Ada Placeholder", false, io.Discard); err != nil {
		t.Errorf("a performer only one library has: %v", err)
	}
	if _, err := missingFilter(context.Background(), srcs, lc, "Nobody", false, io.Discard); err == nil || !strings.Contains(err.Error(), "attic or barn") {
		t.Errorf("a performer no library has: %v", err)
	}
}

func TestMissingStopsWhenOneLibraryIsAway(t *testing.T) {
	away := httptest.NewServer(http.NotFoundHandler())
	away.Close()
	lc := config.LibraryConfig{Servers: map[string]config.ServerConfig{
		"attic": fakeCove(t, `{"id":1,"title":"Moonlit Picnic"}`),
		"barn":  {Type: "stash", URL: away.URL},
	}}
	srcs, err := librarySources("all", lc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := missingFilter(context.Background(), srcs, lc, "", false, io.Discard); err == nil || !strings.HasPrefix(err.Error(), "barn: ") {
		t.Errorf("err = %v, want one that names barn", err)
	}
	srcs, _ = librarySources("atic", lc)
	if _, err := missingFilter(context.Background(), srcs, lc, "", false, io.Discard); err == nil || !strings.Contains(err.Error(), "attic, barn") {
		t.Errorf("a mistyped name: %v", err)
	}
}

func TestLibrarySources(t *testing.T) {
	comma := filepath.Join(t.TempDir(), "one, two")
	if err := os.Mkdir(comma, 0o755); err != nil {
		t.Fatal(err)
	}
	stash, cove := config.StashConfig{URL: "http://stash.test"}, config.CoveConfig{URL: "http://cove.test"}
	attic := map[string]config.ServerConfig{"attic": {Type: "stash", URL: "http://attic.test"}}
	for _, tt := range []struct {
		flag string
		lc   config.LibraryConfig
		want string
	}{
		{fromConfig, config.LibraryConfig{}, "error"},
		{"all", config.LibraryConfig{}, "error"},
		{fromConfig, config.LibraryConfig{Stash: stash}, "stash"},
		{fromConfig, config.LibraryConfig{Stash: stash, Cove: cove, Servers: attic}, "cove"},
		{fromConfig, config.LibraryConfig{Servers: attic}, "attic"},
		{fromConfig, config.LibraryConfig{Stash: stash, Cove: cove, Source: config.Names{"stash", "cove"}}, "stash|cove"},
		{fromConfig, config.LibraryConfig{Stash: stash, Cove: cove, Source: config.Names{"all"}, Servers: attic}, "stash|cove|attic"},
		{"stash", config.LibraryConfig{Stash: stash, Source: config.Names{"all"}}, "stash"},
		{"attic,all", config.LibraryConfig{Cove: cove, Servers: attic}, "attic|cove"},
		{"/srv/videos", config.LibraryConfig{Cove: cove}, "/srv/videos"},
		{"cove,/srv/videos,/srv/videos/", config.LibraryConfig{Cove: cove}, "cove|/srv/videos"},
		{comma, config.LibraryConfig{}, comma},
	} {
		srcs, err := librarySources(tt.flag, tt.lc)
		var got []string
		for _, s := range srcs {
			got = append(got, s.name)
		}
		if err != nil {
			got = []string{"error"}
		}
		if strings.Join(got, "|") != tt.want {
			t.Errorf("--missing=%s with %+v: %v, want %s (%v)", tt.flag, tt.lc, got, tt.want, err)
		}
	}
}
