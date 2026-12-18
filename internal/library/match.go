package library

import (
	"html"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Matching never fuzzes by character ratio: near-identical titles are often
// different releases. Only provable classes count as owned (same byte size, or
// equal keys after normalising). Truncations, dropped words and word overlap
// are reported as "maybe" for a human to judge.

var (
	bracketRe = regexp.MustCompile(`\[[^\]]*\]|\([^)]*\)`)
	domainRe  = regexp.MustCompile(`\b[a-z0-9-]+\.(?:com|net|org|xxx)\b`)
	fmtRe     = regexp.MustCompile(`\b(?:full\s*hd|uhd|4k|sd|hd|hq|sdwm|\d{3,4}p|2160|1080|720|480|360|wmv|mov|mp4|avi|mpg|m4v|mkv)\b`)
	dateRe    = regexp.MustCompile(`^\s*(?:\d{4}[ ._:-]\d{1,2}[ ._:-]\d{1,2}|\d{1,2}[ ._:-]\d{1,2}[ ._:-](?:\d{4}|\d{2}))\b`)
	// Uploaders glue a stray "1" to the front and spell "&" as "amp".
	leadingOne = regexp.MustCompile(`^1 ?`)
	ampWord    = regexp.MustCompile(` ?\bamp\b`)
	nonAlnum   = regexp.MustCompile(`[^a-z0-9]+`)
	uploadID   = regexp.MustCompile(`-([A-Za-z0-9]{8})$`)
	kinRe      = regexp.MustCompile(`\bstep\s*((?:mom|mommy|mother|son|daughter|dad|daddy|father|sis|sister|bro|brother|aunt|uncle|grandma|granny|grandpa|niece|nephew|cousin)s?)\b`)
	videoExts  = map[string]bool{".mp4": true, ".mkv": true, ".wmv": true, ".mov": true, ".avi": true, ".m4v": true, ".mpg": true, ".mpeg": true, ".webm": true, ".flv": true, ".ts": true}
)

func IsVideo(name string) bool { return videoExts[strings.ToLower(path.Ext(name))] }

// normalize reduces a title or filename to space-separated lowercase words.
func normalize(s string) string {
	s = html.UnescapeString(html.UnescapeString(s))
	if videoExts[strings.ToLower(path.Ext(s))] {
		s = strings.TrimSuffix(s, path.Ext(s))
	}
	s = stripUploadID(s)
	s = strings.NewReplacer("+", " ", "_", " ", "’", "'", "‘", "'", "–", "-", "—", "-").Replace(s)
	var b strings.Builder
	for _, r := range norm.NFKD.String(s) {
		if !unicode.Is(unicode.Mn, r) {
			b.WriteRune(r)
		}
	}
	s = strings.ToLower(b.String())
	s = strings.ReplaceAll(s, "'", "")
	s = bracketRe.ReplaceAllString(s, " ")
	s = domainRe.ReplaceAllString(s, " ")
	s = dateRe.ReplaceAllString(s, " ")
	s = nonAlnum.ReplaceAllString(s, " ")
	s = fmtRe.ReplaceAllString(s, " ")
	s = kinRe.ReplaceAllString(s, "$1")
	return strings.Join(strings.Fields(s), " ")
}

// stripUploadID drops the random "-GLlzR2JA" some hosts append to a name. A
// capitalised word ("-Tonights") has no digit or inner capital and is kept.
func stripUploadID(s string) string {
	m := uploadID.FindStringSubmatchIndex(s)
	if m == nil {
		return s
	}
	id := s[m[2]:m[3]]
	if strings.ContainsAny(id, "0123456789") || strings.ToLower(id[1:]) != id[1:] {
		return s[:m[0]]
	}
	return s
}

// keys returns the compact (space-free) forms of name, with every leading
// performer name peeled off as an extra variant. Space-free comparison makes
// "BeSuretoStopbytheCockKissingBooth" equal "Be Sure to Stop by the ...".
func keys(name string, performers []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, v := range variants(normalize(name), performers) {
		if c := strings.ReplaceAll(v, " ", ""); len(c) >= 4 && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

// variants are n plus the forms with uploader junk and leading performer names
// removed. Each is an extra candidate; none replaces the original.
func variants(n string, performers []string) []string {
	base := []string{n}
	if m := ampWord.ReplaceAllString(n, ""); m != n {
		base = append(base, m)
	}
	for _, b := range base {
		if m := leadingOne.ReplaceAllString(b, ""); m != b {
			base = append(base, m)
		}
	}
	var out []string
	for _, v := range base {
		out = append(out, v)
		for changed := true; changed; {
			changed = false
			for _, p := range performers {
				if rest, ok := strings.CutPrefix(v, p+" "); ok {
					v = rest
					out = append(out, v)
					changed = true
				}
			}
		}
	}
	return out
}

// stopwords carry no identity; digits are dropped too because some uploaders
// replace words with numbers ("What Your 1 s Boss" for "Mother's").
var stopwords = map[string]bool{}

func init() {
	for _, w := range strings.Fields("a an the to of and or you your youre my me i im is in on for with it its be are at by this that s re ll t ve d") {
		stopwords[w] = true
	}
}

func contentWords(n string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(n) {
		if !stopwords[w] && strings.Trim(w, "0123456789") != "" {
			out[w] = true
		}
	}
	return out
}

// minPrefix keeps short keys from "matching" every title that starts with them.
const minPrefix = 12

type Verdict int

const (
	Missing Verdict = iota
	Maybe
	Have
)

type Match struct {
	Verdict Verdict
	How     string
	Entry   *Entry
}

type Index struct {
	performers []string
	bySize     map[int64]*Entry
	byKey      map[string][]*Entry
	sorted     []string
	scope      []scopedScene
	// inScope limits "maybe" candidates; exact matches use the whole library
	// because a file is owned even when its scene lacks the performer tag.
	inScope func(*Entry) bool
}

// NewIndex indexes scenes. A nil inScope lets every scene be a "maybe".
func NewIndex(scenes []Entry, inScope func(*Entry) bool) *Index {
	if inScope == nil {
		inScope = func(*Entry) bool { return true }
	}
	ix := &Index{bySize: map[int64]*Entry{}, byKey: map[string][]*Entry{}, inScope: inScope}
	seen := map[string]bool{}
	for _, s := range scenes {
		for _, p := range s.Performers {
			if n := normalize(p); n != "" && !seen[n] {
				seen[n] = true
				ix.performers = append(ix.performers, n)
			}
		}
	}
	// Longest first so "jane example smith" peels before "jane example".
	sort.Slice(ix.performers, func(i, j int) bool { return len(ix.performers[i]) > len(ix.performers[j]) })

	for i := range scenes {
		s := &scenes[i]
		names := []string{s.Title}
		for _, f := range s.Files {
			names = append(names, f.Basename)
			if f.Size > 0 {
				ix.bySize[f.Size] = s
			}
		}
		added := map[string]bool{}
		for _, n := range names {
			if n == "" {
				continue
			}
			for _, k := range keys(n, ix.performers) {
				if added[k] {
					continue
				}
				added[k] = true
				if _, ok := ix.byKey[k]; !ok {
					ix.sorted = append(ix.sorted, k)
				}
				ix.byKey[k] = append(ix.byKey[k], s)
			}
		}
		if inScope(s) {
			sc := scopedScene{scene: s, words: map[string]bool{}}
			for k := range added {
				sc.keys = append(sc.keys, k)
			}
			for _, n := range names {
				for _, v := range variants(normalize(n), ix.performers) {
					for w := range contentWords(v) {
						sc.words[w] = true
					}
				}
			}
			ix.scope = append(ix.scope, sc)
		}
	}
	sort.Strings(ix.sorted)
	return ix
}

// scopedScene holds what the looser "maybe" rules need for one in-scope scene.
type scopedScene struct {
	scene *Entry
	keys  []string
	words map[string]bool
}

// has reports whether w is one of the scene's words or, from three letters
// up, the start of one: a dash-split name gives "wife s" and "don t" where
// the title has "wifes" and "dont".
func (sc scopedScene) has(w string) bool {
	if sc.words[w] {
		return true
	}
	if len(w) < 3 {
		return false
	}
	for sw := range sc.words {
		if strings.HasPrefix(sw, w) {
			return true
		}
	}
	return false
}

func (ix *Index) scoped(k string) *Entry {
	for _, s := range ix.byKey[k] {
		if ix.inScope(s) {
			return s
		}
	}
	return nil
}

// Match judges one remote file by its name and size (0 when unknown).
func (ix *Index) Match(name string, size int64) Match {
	if s, ok := ix.bySize[size]; ok && size > 0 {
		return Match{Have, "same size", s}
	}
	ks := keys(name, ix.performers)
	for _, k := range ks {
		if ss := ix.byKey[k]; len(ss) > 0 {
			return Match{Have, "same title", ss[0]}
		}
	}
	for _, k := range ks {
		if len(k) < minPrefix {
			continue
		}
		// Album name truncated: some library key starts with it.
		for i := sort.SearchStrings(ix.sorted, k); i < len(ix.sorted) && strings.HasPrefix(ix.sorted[i], k); i++ {
			if s := ix.scoped(ix.sorted[i]); s != nil {
				return Match{Maybe, "album name is a prefix of", s}
			}
		}
	}
	for _, k := range ks {
		// Album name has extra words (e.g. "part 2"): a library key is its prefix.
		for n := len(k) - 1; n >= minPrefix; n-- {
			if s := ix.scoped(k[:n]); s != nil {
				return Match{Maybe, "library title is a prefix of album name", s}
			}
		}
	}
	for _, k := range ks {
		if len(k) < minPrefix {
			continue
		}
		// Leading words dropped: "Wet in Her Panties" inside "Auntie's Wet in ...".
		for _, sc := range ix.scope {
			for _, lk := range sc.keys {
				if strings.Contains(lk, k) {
					return Match{Maybe, "album name is inside", sc.scene}
				}
			}
		}
	}
	if s := ix.coveringScene(name); s != nil {
		return Match{Maybe, "every word of the album name is in", s}
	}
	return Match{Verdict: Missing}
}

// coveringScene finds the in-scope scene whose words include every content
// word of name, preferring the one with the fewest words beyond them. Two
// words is the floor: one word is in far too many titles.
func (ix *Index) coveringScene(name string) *Entry {
	var best *Entry
	bestExtra := -1
	for _, v := range variants(normalize(name), ix.performers) {
		want := contentWords(v)
		if len(want) < 2 {
			continue
		}
	scenes:
		for _, sc := range ix.scope {
			for w := range want {
				if !sc.has(w) {
					continue scenes
				}
			}
			if extra := len(sc.words) - len(want); best == nil || extra < bestExtra {
				best, bestExtra = sc.scene, extra
			}
		}
	}
	return best
}
