package site

import (
	"context"
	"errors"
	"net/http"
	"time"
)

var (
	ErrSiteChanged  = errors.New("site structure changed")
	ErrRateLimited  = errors.New("rate limited")
	ErrAuthRequired = errors.New("authentication required")
	ErrNotFound     = errors.New("album or file not found")
)

func IsNotFound(err error) bool     { return errors.Is(err, ErrNotFound) }
func IsAuthRequired(err error) bool { return errors.Is(err, ErrAuthRequired) }
func IsRateLimited(err error) bool  { return errors.Is(err, ErrRateLimited) }

// Kind says what a resolved URL was, which picks its output layout.
type Kind int

const (
	KindHost Kind = iota
	KindCreator
	KindStudio
)

func (k Kind) String() string {
	switch k {
	case KindCreator:
		return "creator"
	case KindStudio:
		return "studio"
	default:
		return "host"
	}
}

// Options carries per-link input to Resolve.
type Options struct {
	Password string
	// Thumbnails asks creator handlers for previews instead of originals,
	// where the site has them.
	Thumbnails bool
	// Types, when set, lists the kinds of file wanted ("video", "image",
	// "other"), so a handler can skip listing the rest.
	Types []string
	// Quality picks a studio rendition: "" or "best", "smallest", or a
	// maximum height such as "720".
	Quality string
	// Cookies are the user's browser cookies, for sites that need a login;
	// a handler sends each site only its own (kit.CookiesFor).
	Cookies []*http.Cookie
	// Seen, when set, reports posts an earlier run fetched. A creator handler
	// that lists newest first may stop after a whole page of seen posts; one
	// seen post is not enough, since pinned posts come first.
	Seen func(postID string) bool
}

type Limits struct {
	Concurrency   int
	ResolveDelay  time.Duration
	DownloadDelay time.Duration
}

type Post struct {
	ID    string
	Title string
	URL   string
	Text  string
	Date  time.Time
}

type File struct {
	ID   string
	Name string
	Size int64 // -1 if unknown
	// URL is the file's public page, never a download link.
	URL string
	// Folder is the file's "/"-separated path inside the album, if nested.
	Folder string
	Post   *Post
	// Ref is handler-private data for DownloadRequest, such as a resolved
	// link. It is never shown or written to disk.
	Ref string
}

type Album struct {
	ID        string
	Name      string
	URL       string
	Kind      Kind
	Files     []File
	PostLinks []string
	// PostIDs lists every post a creator handler listed, files or not. A
	// post without files still counts when a later run looks for seen pages.
	PostIDs []string
	// StoppedEarly is set when Options.Seen ended the listing.
	StoppedEarly bool
}

type DownloadRequest struct {
	URL     string
	Headers http.Header
	Cookies []*http.Cookie
}

// Site is one handler. A single instance serves every URL it matches, possibly
// concurrently, so per-resolve state belongs on Album and File, not the handler.
type Site interface {
	Name() string
	Match(url string) bool
	Resolve(ctx context.Context, url string, opts Options) (*Album, error)
	DownloadRequest(ctx context.Context, file File) (*DownloadRequest, error)
	Limits() Limits
}

// AllSeen reports whether every one of a page's post IDs was seen before,
// which is when a creator handler may stop paging.
func AllSeen(seen func(postID string) bool, ids []string) bool {
	if seen == nil || len(ids) == 0 {
		return false
	}
	for _, id := range ids {
		if !seen(id) {
			return false
		}
	}
	return true
}

// Expander is a handler for pages that only point at files on other sites,
// such as a forum post. The run expands such a link before resolving
// anything, and resolves each link it finds with that link's own handler.
type Expander interface {
	// Expands reports whether url is a page to expand; the handler's other
	// URLs are resolved as usual.
	Expands(url string) bool
	Expand(ctx context.Context, url string, opts Options) (*Expansion, error)
}

// Expansion is what an expanded page holds: links to other pages, in page
// order, and the files the page's own site serves, if any.
type Expansion struct {
	Name  string
	Links []string
	// Album holds the page's own files; the run downloads it as a link of
	// its own, without resolving it again.
	Album *Album
}
