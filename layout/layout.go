// Package layout turns a file of a resolved album into its path on disk.
package layout

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Anastylosis/Spolia/internal/fsutil"
	"github.com/Anastylosis/Spolia/site"
)

// Default patterns for file hosts and creator pages.
const (
	DefaultHost    = "{site}/{album}/{folder}/{file}"
	DefaultCreator = "{site}/{creator}/{file}"
	DefaultStudio  = "{site}/{album}/{folder}/{file}"
)

// fileNameMax leaves room under the usual 255-byte limit for the suffixes
// added to a file's name: " (2)", ".part" and ".spolia.json".
const fileNameMax = 255 - 24

var tokens = map[string]bool{
	"site": true, "album": true, "creator": true, "folder": true,
	"post_id": true, "post_date": true, "post_title": true,
	"file": true, "id": true,
}

// Layout holds one pattern per album kind. Empty fields use the defaults.
type Layout struct {
	Host    string
	Creator string
	Studio  string
}

func (l Layout) pattern(k site.Kind) string {
	if k == site.KindStudio {
		if l.Studio != "" {
			return l.Studio
		}
		return DefaultStudio
	}
	if k == site.KindCreator {
		if l.Creator != "" {
			return l.Creator
		}
		return DefaultCreator
	}
	if l.Host != "" {
		return l.Host
	}
	return DefaultHost
}

// Validate reports the first problem in either pattern.
func (l Layout) Validate() error {
	for _, p := range []string{l.pattern(site.KindHost), l.pattern(site.KindCreator), l.pattern(site.KindStudio)} {
		if err := Validate(p); err != nil {
			return err
		}
	}
	return nil
}

// Validate checks that a pattern names only known tokens and ends in {file}.
func Validate(pattern string) error {
	segs := strings.Split(pattern, "/")
	for i, seg := range segs {
		parts, err := parse(seg)
		if err != nil {
			return fmt.Errorf("layout %q: %w", pattern, err)
		}
		for _, p := range parts {
			if p.token && p.text == "file" && i != len(segs)-1 {
				return fmt.Errorf("layout %q: {file} must be in the last part", pattern)
			}
			if p.token && p.text == "folder" && len(parts) != 1 {
				return fmt.Errorf("layout %q: {folder} must be a whole part of its own", pattern)
			}
		}
	}
	if !strings.Contains(segs[len(segs)-1], "{file}") {
		return fmt.Errorf("layout %q: the last part must contain {file}", pattern)
	}
	return nil
}

// Path returns the file's path relative to the output directory.
func (l Layout) Path(siteName string, album *site.Album, file site.File) (string, error) {
	pattern := l.pattern(album.Kind)
	if err := Validate(pattern); err != nil {
		return "", err
	}
	v := Vars(siteName, album, file)

	var out []string
	segs := strings.Split(pattern, "/")
	for i, seg := range segs {
		parts, _ := parse(seg)
		if len(parts) == 1 && parts[0].token && parts[0].text == "folder" {
			for _, f := range strings.Split(v["folder"], "/") {
				if f != "" {
					out = append(out, fsutil.SanitizeName(f))
				}
			}
			continue
		}
		s := render(parts, v)
		switch {
		case i == len(segs)-1:
			out = append(out, fsutil.SanitizeNameMax(s, fileNameMax))
		case s != "":
			out = append(out, fsutil.SanitizeName(s))
		}
	}
	rel := filepath.Join(out...)
	if !filepath.IsLocal(rel) {
		return "", fmt.Errorf("layout: %q escapes the output directory", rel)
	}
	return rel, nil
}

// Vars returns the token values for one file.
func Vars(siteName string, album *site.Album, file site.File) map[string]string {
	name := trimSite(album.Name, siteName)
	v := map[string]string{
		"site":   siteName,
		"album":  name,
		"folder": file.Folder,
		"file":   file.Name,
		"id":     file.ID,
	}
	if album.Kind == site.KindCreator {
		v["creator"] = name
	}
	if p := file.Post; p != nil {
		v["post_id"] = p.ID
		v["post_title"] = p.Title
		if !p.Date.IsZero() {
			v["post_date"] = p.Date.Format("2006-01-02")
		}
	}
	return v
}

// trimSite drops a leading site name ("redgifs-user-x" under redgifs), which
// the {site} folder already says.
func trimSite(name, siteName string) string {
	if len(name) <= len(siteName)+1 || !strings.EqualFold(name[:len(siteName)], siteName) {
		return name
	}
	if rest := strings.TrimLeft(name[len(siteName):], " _-"); rest != name[len(siteName):] && rest != "" {
		return rest
	}
	return name
}

type part struct {
	text  string
	token bool
}

func parse(seg string) ([]part, error) {
	var parts []part
	for seg != "" {
		open := strings.IndexByte(seg, '{')
		if open < 0 {
			parts = append(parts, part{text: seg})
			break
		}
		if open > 0 {
			parts = append(parts, part{text: seg[:open]})
		}
		end := strings.IndexByte(seg[open:], '}')
		if end < 0 {
			return nil, fmt.Errorf("unclosed {")
		}
		name := seg[open+1 : open+end]
		if !tokens[name] {
			return nil, fmt.Errorf("unknown token {%s}", name)
		}
		parts = append(parts, part{text: name, token: true})
		seg = seg[open+end+1:]
	}
	return parts, nil
}

const separators = " _-."

// render fills the tokens; next to an empty token it drops one neighbouring
// literal made only of separators, so "{post_date}_{file}" degrades to "{file}".
func render(parts []part, v map[string]string) string {
	drop := make([]bool, len(parts))
	for i, p := range parts {
		if !p.token || v[p.text] != "" {
			continue
		}
		if i+1 < len(parts) && isSeparator(parts[i+1]) && !drop[i+1] {
			drop[i+1] = true
		} else if i > 0 && isSeparator(parts[i-1]) {
			drop[i-1] = true
		}
	}
	var b strings.Builder
	for i, p := range parts {
		switch {
		case drop[i]:
		case p.token:
			b.WriteString(v[p.text])
		default:
			b.WriteString(p.text)
		}
	}
	return b.String()
}

func isSeparator(p part) bool {
	return !p.token && strings.Trim(p.text, separators) == ""
}
