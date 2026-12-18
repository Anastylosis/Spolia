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
