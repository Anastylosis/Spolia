// Package library reads what the user already has, from Stash, Cove or a
// folder, and judges remote files against it.
package library

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	cove "github.com/Anastylosis/cove-go"
	stash "github.com/Anastylosis/stash-go"

	"github.com/Anastylosis/Spolia/record"
)

// Entry is one scene or video in a library.
type Entry struct {
	ID         string
	Title      string
	Performers []string
	Files      []File
}

type File struct {
	Basename string
	Size     int64
}

// Name is how an entry is shown to a person.
func (e *Entry) Name() string {
	if e.Title != "" {
		return e.Title
	}
	if len(e.Files) > 0 {
		return e.Files[0].Basename
	}
	return e.ID
}

type StashConfig struct {
	URL    string
	APIKey string
}

type CoveConfig struct {
	URL      string
	Username string
	Password string
	APIToken string
}

const stashSelection = `id title files { basename size } performers { name }`

func LoadStash(ctx context.Context, c StashConfig) ([]Entry, error) {
	if c.URL == "" {
		return nil, errors.New("stash: no URL configured (library.stash.url)")
	}
	var opts []stash.Option
	if c.APIKey != "" {
		opts = append(opts, stash.WithAPIKey(c.APIKey))
	}
	scenes, err := stash.NewClient(c.URL, opts...).FindAllScenesSelecting(ctx, stash.SceneFilter{}, stashSelection, 1000, nil)
	if err != nil {
		return nil, fmt.Errorf("stash: %w", err)
	}
	out := make([]Entry, 0, len(scenes))
	for _, s := range scenes {
		e := Entry{ID: s.ID, Title: s.Title}
		for _, p := range s.Performers {
			e.Performers = append(e.Performers, p.Name)
		}
		for _, f := range s.Files {
			e.Files = append(e.Files, File{Basename: f.Basename, Size: f.Size})
		}
		out = append(out, e)
	}
	return out, nil
}

func LoadCove(ctx context.Context, c CoveConfig) ([]Entry, error) {
	if c.URL == "" {
		return nil, errors.New("cove: no URL configured (library.cove.url)")
	}
	var opts []cove.Option
	switch {
	case c.Username != "":
		opts = append(opts, cove.WithLogin(c.Username, c.Password))
	case c.APIToken != "":
		opts = append(opts, cove.WithAPIToken(c.APIToken))
	}
	videos, err := cove.NewClient(c.URL, opts...).FindAllVideos(ctx, cove.VideoFilter{}, nil)
	if err != nil {
		return nil, fmt.Errorf("cove: %w", err)
	}
	out := make([]Entry, 0, len(videos))
	for _, v := range videos {
		e := Entry{ID: strconv.Itoa(v.ID)}
		if v.Title != nil {
			e.Title = *v.Title
		}
		for _, p := range v.Performers {
			e.Performers = append(e.Performers, p.Name)
		}
		for _, f := range v.Files {
			e.Files = append(e.Files, File{Basename: f.Basename, Size: f.Size})
		}
		out = append(out, e)
	}
	return out, nil
}

// LoadDir reads every video under root. A Spolia source record beside a file
// adds the name the site gave it.
func LoadDir(root string) ([]Entry, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", root)
	}
	var out []Entry
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !IsVideo(d.Name()) {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		e := Entry{ID: p, Files: []File{{Basename: d.Name(), Size: fi.Size()}}}
		if r, err := record.Read(p); err == nil && r.File.Name != "" && r.File.Name != d.Name() {
			e.Files = append(e.Files, File{Basename: r.File.Name})
		}
		out = append(out, e)
		return nil
	})
	return out, err
}

// InScope keeps "maybe" candidates to one performer's entries.
func InScope(performer string) func(*Entry) bool {
	want := normalize(performer)
	if want == "" {
		return nil
	}
	return func(e *Entry) bool {
		for _, p := range e.Performers {
			if normalize(p) == want {
				return true
			}
		}
		return false
	}
}

// Describe names a source for messages.
func Describe(source string) string {
	switch source {
	case "stash", "cove":
		return strings.ToUpper(source[:1]) + source[1:]
	default:
		return source
	}
}
