package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"path/filepath"
	"sync"
	"time"

	"github.com/Anastylosis/Spolia/engine"
	"github.com/Anastylosis/Spolia/internal/run"
	"github.com/Anastylosis/Spolia/site"
)

// The shapes follow FSS's JSON output; docs/json-output.md describes them.
const formatVersion = 1

type envelope struct {
	FormatVersion int        `json:"formatVersion"`
	Command       string     `json:"command"`
	Type          string     `json:"type"`
	OK            bool       `json:"ok"`
	Result        any        `json:"result"`
	Error         *jsonError `json:"error"`
}

type jsonError struct {
	Code       string `json:"code"`
	Message    string `json:"message"`
	HTTPStatus int    `json:"httpStatus,omitempty"`
}

type linkJSON struct {
	URL           string      `json:"url"`
	Site          string      `json:"site,omitempty"`
	Album         string      `json:"album,omitempty"`
	Kind          string      `json:"kind,omitempty"`
	Status        run.Status  `json:"status"`
	Files         int         `json:"files"`
	Downloaded    int         `json:"downloaded"`
	Present       int         `json:"present"`
	Failed        int         `json:"failed"`
	Duplicates    int         `json:"duplicates"`
	Before        int         `json:"before"`
	Excluded      int         `json:"excluded"`
	StoppedEarly  bool        `json:"stoppedEarly,omitempty"`
	NotFoundRuns  int         `json:"notFoundRuns,omitempty"`
	NotFoundSince string      `json:"notFoundSince,omitempty"`
	StateError    string      `json:"stateError,omitempty"`
	Owned         int         `json:"owned"`
	Maybe         []maybeJSON `json:"maybe,omitempty"`
	Bytes         int64       `json:"bytes"`
	Failures      []fileJSON  `json:"failures,omitempty"`
	NoRecord      []fileJSON  `json:"recordFailures,omitempty"`
	Planned       []fileJSON  `json:"planned,omitempty"`
	Links         []string    `json:"links,omitempty"`
	NotFollowed   []string    `json:"notFollowed,omitempty"`
	Elapsed       float64     `json:"elapsedSeconds"`
}

type maybeJSON struct {
	Name string `json:"name"`
	URL  string `json:"url,omitempty"`
	Like string `json:"like"`
	How  string `json:"how"`
}

type fileJSON struct {
	Name  string `json:"name"`
	URL   string `json:"url,omitempty"`
	Path  string `json:"path"`
	Size  int64  `json:"size,omitempty"`
	Error string `json:"error,omitempty"`
}

type summaryJSON struct {
	Links       int   `json:"links"`
	Done        int   `json:"done"`
	Partial     int   `json:"partial"`
	Failed      int   `json:"failed"`
	Skipped     int   `json:"skipped"`
	Interrupted bool  `json:"interrupted"`
	Downloaded  int   `json:"downloaded"`
	Present     int   `json:"present"`
	Bytes       int64 `json:"bytes"`
}

type jsonWriter struct {
	mu   sync.Mutex
	enc  *json.Encoder
	root string
}

func newJSONWriter(w io.Writer, root string) *jsonWriter {
	return &jsonWriter{enc: json.NewEncoder(w), root: root}
}

func (j *jsonWriter) write(e envelope) {
	j.mu.Lock()
	defer j.mu.Unlock()
	_ = j.enc.Encode(e)
}

func (j *jsonWriter) link(r *run.LinkResult) {
	out := linkJSON{
		URL: r.Link.URL, Site: r.Site, Status: r.Status,
		Files: r.Files, Downloaded: r.Downloaded, Present: r.Present, Failed: r.Failed,
		Duplicates: r.Duplicates, Before: r.Before, Excluded: r.Excluded, StoppedEarly: r.StoppedEarly, Owned: r.Owned, Bytes: r.Bytes,
		Elapsed: r.Elapsed.Seconds(),
	}
	if r.Album != nil {
		out.Album, out.Kind = r.Album.Name, r.Album.Kind.String()
		for i, p := range r.Paths {
			f := r.Album.Files[i]
			out.Planned = append(out.Planned, fileJSON{Name: f.Name, URL: f.URL, Path: j.rel(p), Size: max(f.Size, 0)})
		}
	}
	if r.Expansion != nil {
		out.Album, out.Links, out.NotFollowed = r.Expansion.Name, r.Links, r.NotFollowed
	}
	if r.StateErr != nil {
		out.StateError = r.StateErr.Error()
	}
	if r.NotFoundRuns > 0 {
		out.NotFoundRuns = r.NotFoundRuns
		out.NotFoundSince = r.NotFoundSince.UTC().Format(time.RFC3339)
	}
	for _, f := range r.RecordFailures {
		out.NoRecord = append(out.NoRecord, fileJSON{Name: f.File.Name, Path: j.rel(f.Path), Error: f.Err.Error()})
	}
	for _, m := range r.Maybe {
		out.Maybe = append(out.Maybe, maybeJSON{Name: m.File.Name, URL: m.File.URL, Like: m.Like, How: m.How})
	}
	for _, f := range r.Failures {
		out.Failures = append(out.Failures, fileJSON{Name: f.File.Name, Path: j.rel(f.Path), Error: f.Err.Error()})
	}
	j.write(envelope{FormatVersion: formatVersion, Command: "download", Type: "link", OK: r.Status.OK(), Result: out, Error: errorJSON(r.Err)})
}

func (j *jsonWriter) summary(results []*run.LinkResult) {
	var s summaryJSON
	var firstErr error
	s.Links = len(results)
	for _, r := range results {
		s.Downloaded += r.Downloaded
		s.Present += r.Present
		s.Bytes += r.Bytes
		switch r.Status {
		case run.Done:
			s.Done++
		case run.Partial:
			s.Partial++
		case run.Failed:
			s.Failed++
		case run.Skipped:
			s.Skipped++
			s.Interrupted = true
		case run.Interrupted:
			s.Interrupted = true
		}
		if r.Err != nil && firstErr == nil {
			firstErr = r.Err
		}
	}
	var e *jsonError
	switch {
	case s.Interrupted:
		e = &jsonError{Code: "interrupted", Message: "run interrupted"}
	case firstErr != nil:
		e = errorJSON(runError(results))
		e.Code = errorJSON(firstErr).Code
	}
	j.write(envelope{FormatVersion: formatVersion, Command: "download", Type: "summary", OK: exitCode(results) == exitOK, Result: s, Error: e})
}

func (j *jsonWriter) rel(p string) string {
	if r, err := filepath.Rel(j.root, p); err == nil {
		return filepath.ToSlash(r)
	}
	return p
}

// writeJSONError reports an error raised before any link ran.
func writeJSONError(w io.Writer, err error) {
	e := errorJSON(err)
	var ue usageError
	var ce configError
	var le libraryError
	switch {
	case errors.As(err, &ce):
		e.Code = "config"
	case errors.As(err, &le):
		e.Code = "library"
	case errors.As(err, &ue) || e.Code == "error":
		e.Code = "invalid_args"
	}
	_ = json.NewEncoder(w).Encode(envelope{FormatVersion: formatVersion, Command: "download", Type: "summary", Result: summaryJSON{}, Error: e})
}

func errorJSON(err error) *jsonError {
	if err == nil {
		return nil
	}
	e := &jsonError{Code: errorCode(err), Message: err.Error()}
	var he *engine.HTTPError
	if errors.As(err, &he) {
		e.HTTPStatus = he.StatusCode
	}
	return e
}

func errorCode(err error) string {
	var he *engine.HTTPError
	var ne net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return "interrupted"
	case errors.Is(err, run.ErrUnsupported):
		return "unsupported_url"
	case site.IsNotFound(err):
		return "not_found"
	case site.IsAuthRequired(err):
		return "auth_required"
	case site.IsRateLimited(err):
		return "rate_limited"
	case errors.Is(err, site.ErrSiteChanged):
		return "site_changed"
	case errors.As(err, &he), errors.As(err, &ne):
		return "transport"
	default:
		return "error"
	}
}
