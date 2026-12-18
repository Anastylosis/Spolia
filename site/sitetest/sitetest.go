// Package sitetest checks site handlers against the rules every handler must
// keep, and serves saved pages to them in tests.
package sitetest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/Anastylosis/Spolia/site"
)

// Serve answers each path in pages (with its query, if one is given) with the
// body; anything else is 404. Bodies starting with { or [ are sent as JSON,
// others as HTML.
func Serve(t testing.TB, pages map[string]string) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := pages[r.URL.RequestURI()]
		if !ok {
			body, ok = pages[r.URL.Path]
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(body, "{") || strings.HasPrefix(body, "[") {
			w.Header().Set("Content-Type", "application/json")
		} else {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(ts.Close)
	return ts
}

// Matches checks which URLs the handler claims.
func Matches(t testing.TB, s site.Site, yes, no []string) {
	t.Helper()
	for _, u := range yes {
		if !s.Match(u) {
			t.Errorf("%s: should match %s", s.Name(), u)
		}
	}
	for _, u := range no {
		if s.Match(u) {
			t.Errorf("%s: should not match %s", s.Name(), u)
		}
	}
}

var (
	nameRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	signedRe = regexp.MustCompile(`(?i)[?&](token|expires?|signature|sig|key|auth)=`)
)

// Contract is Album and Downloads together.
func Contract(t testing.TB, s site.Site, album *site.Album) {
	t.Helper()
	Album(t, s, album)
	Downloads(t, s, album)
}

// Album checks a resolved album against the rules in CONTRIBUTING.md.
func Album(t testing.TB, s site.Site, album *site.Album) {
	t.Helper()
	if !nameRe.MatchString(s.Name()) {
		t.Errorf("Name() = %q: want lowercase letters, digits and dashes", s.Name())
	}
	l := s.Limits()
	if l.Concurrency < 1 || l.ResolveDelay < 0 || l.DownloadDelay < 0 {
		t.Errorf("Limits() = %+v: concurrency must be at least 1, delays not negative", l)
	}
	if album == nil {
		t.Fatal("album is nil")
		return
	}
	if len(album.Files) == 0 {
		t.Error("album has no files; return site.ErrNotFound instead")
	}

	ids := map[string]bool{}
	for i, f := range album.Files {
		where := "file " + f.Name
		if f.ID == "" {
			t.Errorf("file %d (%s): empty ID", i, f.Name)
		} else if ids[f.ID] {
			t.Errorf("%s: ID %q is not unique", where, f.ID)
		}
		ids[f.ID] = true
		if lower := strings.ToLower(f.ID); strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
			t.Errorf("%s: ID %q is a link; IDs go into source records, so put links in Ref", where, f.ID)
		}
		if strings.TrimSpace(f.Name) == "" {
			t.Errorf("file %d: empty Name", i)
		}
		if f.Size == 0 {
			t.Errorf("%s: Size 0; use -1 when unknown", where)
		}
		if f.URL != "" {
			if u, err := url.Parse(f.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") {
				t.Errorf("%s: URL %q is not a web page", where, f.URL)
			} else if signedRe.MatchString(f.URL) {
				t.Errorf("%s: URL %q looks like a signed link; URL is the public page", where, f.URL)
			}
		}
		if strings.HasPrefix(f.Folder, "/") || strings.Contains(f.Folder, `\`) {
			t.Errorf("%s: Folder %q must be relative and use /", where, f.Folder)
		}
		if album.Kind == site.KindCreator && f.Post == nil {
			t.Errorf("%s: creator files must carry their Post", where)
		}
	}
}

// Downloads checks that every file of album gets an http(s) download request.
func Downloads(t testing.TB, s site.Site, album *site.Album) {
	t.Helper()
	for _, f := range album.Files {
		where := "file " + f.Name
		req, err := s.DownloadRequest(context.Background(), f)
		if err != nil {
			t.Errorf("%s: DownloadRequest: %v", where, err)
			continue
		}
		if u, err := url.Parse(req.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			t.Errorf("%s: download URL %q is not http(s)", where, req.URL)
		}
	}
}

// StableIDs checks that resolving the same link twice gives the same file
// IDs; --new and the state rely on it.
func StableIDs(t testing.TB, resolve func() (*site.Album, error)) {
	t.Helper()
	a, err := resolve()
	if err != nil {
		t.Fatalf("first resolve: %v", err)
	}
	b, err := resolve()
	if err != nil {
		t.Fatalf("second resolve: %v", err)
	}
	if len(a.Files) != len(b.Files) {
		t.Fatalf("resolved %d files, then %d", len(a.Files), len(b.Files))
	}
	for i := range a.Files {
		if a.Files[i].ID != b.Files[i].ID {
			t.Errorf("file %d: ID %q, then %q", i, a.Files[i].ID, b.Files[i].ID)
		}
	}
}

// Sample returns the live sample link for a site's integration test: the
// SPOLIA_SAMPLE_<SITE> variable, else fallback. With neither, the test skips,
// since links on file hosts die and a dead one says nothing about the code.
func Sample(t testing.TB, siteName, fallback string) string {
	t.Helper()
	name := "SPOLIA_SAMPLE_" + strings.ToUpper(siteName)
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	if fallback == "" {
		t.Skipf("no live sample: set %s to a public link (see CONTRIBUTING.md)", name)
	}
	return fallback
}
