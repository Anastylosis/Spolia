package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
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
	}{{false, []string{"3"}}, {true, []string{"2", "3"}}} {
		f, err := missingFilter(context.Background(), dir, config.LibraryConfig{}, "", tt.maybe, io.Discard)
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
		if len(got) != len(tt.want) || got[0] != tt.want[0] {
			t.Errorf("maybe=%v: kept %v, want %v", tt.maybe, got, tt.want)
		}
		if fr.Owned != 1 || fr.NotVideo != 1 || len(fr.Maybe) != 1 {
			t.Errorf("owned %d, notVideo %d, maybe %d; want 1, 1, 1", fr.Owned, fr.NotVideo, len(fr.Maybe))
		}
	}
}

func TestLibrarySource(t *testing.T) {
	lc := config.LibraryConfig{}
	if _, err := librarySource(fromConfig, lc); err == nil {
		t.Error("no library configured should be an error")
	}
	lc.Stash.URL = "http://stash"
	if src, _ := librarySource(fromConfig, lc); src != "stash" {
		t.Errorf("source = %q, want stash", src)
	}
	lc.Cove.URL = "http://cove"
	if src, _ := librarySource(fromConfig, lc); src != "cove" {
		t.Errorf("source = %q, want cove when both are set", src)
	}
	if src, _ := librarySource("/srv/videos", lc); src != "/srv/videos" {
		t.Errorf("source = %q, want the folder", src)
	}
}
