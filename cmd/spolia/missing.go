package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	cove "github.com/Anastylosis/cove-go"
	stash "github.com/Anastylosis/stash-go"

	"github.com/Anastylosis/Spolia/internal/config"
	"github.com/Anastylosis/Spolia/internal/library"
	"github.com/Anastylosis/Spolia/internal/run"
	"github.com/Anastylosis/Spolia/site"
)

// fromConfig is --missing given without a value.
const fromConfig = "config"

// source is one place --missing reads: a server, or a folder.
type source struct {
	name   string
	server *config.ServerConfig
}

func (s source) String() string { return library.Describe(s.name) }

// librarySources resolves --missing's value, or library.source, to the places
// to read.
func librarySources(flag string, lc config.LibraryConfig) ([]source, error) {
	values := []string{flag}
	if flag == fromConfig {
		values = lc.Source
	}
	var names []string
	for _, v := range values {
		names = append(names, splitSource(v)...)
	}
	if len(names) == 0 {
		switch {
		case lc.Cove.URL != "":
			names = []string{config.LibraryCove}
		case lc.Stash.URL != "":
			names = []string{config.LibraryStash}
		case len(lc.Servers) > 0:
			names = []string{config.LibraryAll}
		default:
			return nil, errors.New("--missing needs a library: set library.stash.url or library.cove.url in the config, or pass --missing=DIR")
		}
	}

	var out []source
	seen := map[string]bool{}
	add := func(key string, s source) {
		if !seen[key] {
			seen[key] = true
			out = append(out, s)
		}
	}
	for _, name := range names {
		if name == config.LibraryAll {
			all := lc.All()
			if len(all) == 0 {
				return nil, errors.New("there is no Stash or Cove in the config, so \"all\" has nothing to read")
			}
			for _, s := range all {
				add(s.Name, source{s.Name, &s.ServerConfig})
			}
			continue
		}
		if s, ok := lc.Server(name); ok {
			add(name, source{name, &s.ServerConfig})
			continue
		}
		add("folder "+config.ExpandPath(name), source{name: name})
	}
	return out, nil
}

// splitSource splits a list at its commas, unless a folder has that very name.
func splitSource(v string) []string {
	if strings.Contains(v, ",") {
		if fi, err := os.Stat(config.ExpandPath(v)); err == nil && fi.IsDir() {
			return []string{v}
		}
	}
	var out []string
	for _, name := range strings.Split(v, ",") {
		if name = strings.TrimSpace(name); name != "" {
			out = append(out, name)
		}
	}
	return out
}

func loadLibrary(ctx context.Context, src source, lc config.LibraryConfig) ([]library.Entry, error) {
	if src.server == nil {
		dir := config.ExpandPath(src.name)
		if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) && !strings.ContainsAny(src.name, `/\`) {
			return nil, fmt.Errorf("%q is neither a folder nor a library in the config, which has: %s", src.name, serverNames(lc))
		}
		return library.LoadDir(dir)
	}
	s := src.server
	var entries []library.Entry
	var err error
	if s.Type == config.LibraryStash {
		entries, err = library.LoadStash(ctx, library.StashConfig{URL: s.URL, APIKey: envValue(s.APIKeyEnv)})
	} else {
		entries, err = library.LoadCove(ctx, library.CoveConfig{
			URL:      s.URL,
			Username: s.Username,
			Password: envValue(s.PasswordEnv),
			APIToken: envValue(s.APITokenEnv),
		})
	}
	if err != nil && src.name != s.Type {
		err = fmt.Errorf("%s: %w", src.name, err)
	}
	return entries, err
}

func serverNames(lc config.LibraryConfig) string {
	var names []string
	for _, s := range lc.All() {
		names = append(names, s.Name)
	}
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}

// pingServer asks a server for a sign of life, with its login.
func pingServer(ctx context.Context, s config.ServerConfig) error {
	if s.Type == config.LibraryStash {
		var opts []stash.Option
		if k := envValue(s.APIKeyEnv); k != "" {
			opts = append(opts, stash.WithAPIKey(k))
		}
		return stash.NewClient(s.URL, opts...).Ping(ctx)
	}
	var opts []cove.Option
	switch {
	case s.Username != "":
		opts = append(opts, cove.WithLogin(s.Username, envValue(s.PasswordEnv)))
	case s.APITokenEnv != "":
		opts = append(opts, cove.WithAPIToken(envValue(s.APITokenEnv)))
	}
	_, err := cove.NewClient(s.URL, opts...).Status(ctx)
	return err
}

func envValue(name string) string {
	if name == "" {
		return ""
	}
	return os.Getenv(name)
}

// missingFilter builds the run filter, reading each library once. One that
// cannot be read fails them all: its videos would be downloaded again.
func missingFilter(ctx context.Context, srcs []source, lc config.LibraryConfig, performer string, fetchMaybe bool, stderr io.Writer) (run.Filter, error) {
	var entries []library.Entry
	var names []string
	for _, src := range srcs {
		_, _ = fmt.Fprintf(stderr, "Reading %s...\n", src)
		got, err := loadLibrary(ctx, src, lc)
		if err != nil {
			return nil, err
		}
		_, _ = fmt.Fprintf(stderr, "%s: %d entries.\n", src, len(got))
		entries = append(entries, got...)
		names = append(names, src.String())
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
			return nil, fmt.Errorf("no %s entry has the performer %q; check the spelling, or leave the performer out", strings.Join(names, " or "), performer)
		}
	}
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
