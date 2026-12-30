package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/Anastylosis/Spolia/internal/config"
	"github.com/Anastylosis/Spolia/internal/library"
	"github.com/Anastylosis/Spolia/internal/run"
	"github.com/Anastylosis/Spolia/site"
)

// fromConfig is --missing given without a value.
const fromConfig = "config"

// librarySource resolves --missing's value to stash, cove or a folder.
func librarySource(flag string, lc config.LibraryConfig) (string, error) {
	src := flag
	if src == fromConfig {
		src = lc.Source
	}
	if src == "" {
		switch {
		case lc.Cove.URL != "":
			src = "cove"
		case lc.Stash.URL != "":
			src = "stash"
		default:
			return "", errors.New("--missing needs a library: set library.stash.url or library.cove.url in the config, or pass --missing=DIR")
		}
	}
	return src, nil
}

func loadLibrary(ctx context.Context, src string, lc config.LibraryConfig) ([]library.Entry, error) {
	switch src {
	case "stash":
		return library.LoadStash(ctx, library.StashConfig{URL: lc.Stash.URL, APIKey: envValue(lc.Stash.APIKeyEnv)})
	case "cove":
		return library.LoadCove(ctx, library.CoveConfig{
			URL:      lc.Cove.URL,
			Username: lc.Cove.Username,
			Password: envValue(lc.Cove.PasswordEnv),
			APIToken: envValue(lc.Cove.APITokenEnv),
		})
	default:
		return library.LoadDir(config.ExpandPath(src))
	}
}

func envValue(name string) string {
	if name == "" {
		return ""
	}
	return os.Getenv(name)
}

// missingFilter builds the run filter, reading the library once.
func missingFilter(ctx context.Context, src string, lc config.LibraryConfig, performer string, fetchMaybe bool, stderr io.Writer) (run.Filter, error) {
	_, _ = fmt.Fprintf(stderr, "Reading %s...\n", library.Describe(src))
	entries, err := loadLibrary(ctx, src, lc)
	if err != nil {
		return nil, err
	}
	scope := library.InScope(performer)
	if performer != "" {
		n := 0
		for i := range entries {
			if scope(&entries[i]) {
				n++
			}
		}
		if n == 0 {
			return nil, fmt.Errorf("no %s entry has the performer %q; check the spelling, or leave the performer out", library.Describe(src), performer)
		}
	}
	_, _ = fmt.Fprintf(stderr, "%s: %d entries.\n", library.Describe(src), len(entries))
	ix := library.NewIndex(entries, scope)

	return func(_ context.Context, _ string, album *site.Album) (run.FilterResult, error) {
		keep := *album
		keep.Files = nil
		fr := run.FilterResult{Album: &keep}
		for _, f := range album.Files {
			if !library.IsVideo(f.Name) {
				keep.Files = append(keep.Files, f)
				continue
			}
			m := ix.Match(f.Name, max(f.Size, 0))
			switch m.Verdict {
			case library.Have:
				fr.Owned++
				fr.OwnedFiles = append(fr.OwnedFiles, run.Judged{File: f, Like: m.Entry.Name(), How: m.How})
			case library.Maybe:
				fr.Maybe = append(fr.Maybe, run.Judged{File: f, Like: m.Entry.Name(), How: m.How})
				if fetchMaybe {
					keep.Files = append(keep.Files, f)
				}
			default:
				keep.Files = append(keep.Files, f)
			}
		}
		return fr, nil
	}, nil
}
