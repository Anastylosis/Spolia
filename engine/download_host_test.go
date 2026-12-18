package engine

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Anastylosis/Spolia/site"
)

// hostSite serves a fixed download URL, standing in for a real site adapter.
type hostSite struct{ url string }

func (h *hostSite) Name() string                        { return "hostsite" }
func (h *hostSite) Match(string) bool                   { return true }
func (h *hostSite) DefaultConcurrency() int             { return 1 }
func (h *hostSite) DefaultResolveDelay() time.Duration  { return 0 }
func (h *hostSite) DefaultDownloadDelay() time.Duration { return 0 }
func (h *hostSite) Resolve(context.Context, string, string) (*site.Album, error) {
	return &site.Album{}, nil
}
func (h *hostSite) DownloadRequest(context.Context, site.File) (*site.DownloadRequest, error) {
	return &site.DownloadRequest{URL: h.url}, nil
}

// A dead CDN node answers 403 for every file on it. The error must name the
// host, otherwise a whole-album failure looks like a generic "HTTP Forbidden"
// and gives no hint that the failures share one origin.
func TestDownloadErrorNamesHost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"forbidden"}`, http.StatusForbidden)
	}))
	defer srv.Close()

	e := &Engine{Retry: RetryPolicy{MaxRetries: 0}}
	err := e.doDownload(context.Background(), &hostSite{url: srv.URL + "/media/x.mp4"},
		site.File{ID: "1", Name: "x.mp4", Size: 100},
		t.TempDir()+"/x.mp4", t.TempDir()+"/x.mp4.part")

	var httpErr *HTTPError
	if !errors.As(err, &httpErr) {
		t.Fatalf("expected *HTTPError, got %T: %v", err, err)
	}
	if httpErr.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d, want 403", httpErr.StatusCode)
	}

	host := mustHost(t, srv.URL)
	if httpErr.Host != host {
		t.Errorf("Host = %q, want %q", httpErr.Host, host)
	}
	if !strings.Contains(err.Error(), host) {
		t.Errorf("error %q does not name host %q", err.Error(), host)
	}
}

// 429 and 404 take sentinel-error paths; wrapping them with the host must not
// break errors.Is, which the retry policy depends on.
func TestSentinelErrorsKeepIdentityAndNameHost(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		want   error
	}{
		{"rate limited", http.StatusTooManyRequests, site.ErrRateLimited},
		{"not found", http.StatusNotFound, site.ErrNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
			}))
			defer srv.Close()

			e := &Engine{Retry: RetryPolicy{MaxRetries: 0}}
			err := e.doDownload(context.Background(), &hostSite{url: srv.URL + "/media/x.mp4"},
				site.File{ID: "1", Name: "x.mp4", Size: 100},
				t.TempDir()+"/x.mp4", t.TempDir()+"/x.mp4.part")

			if !errors.Is(err, tc.want) {
				t.Errorf("errors.Is(%v, %v) = false, want true", err, tc.want)
			}
			if host := mustHost(t, srv.URL); !strings.Contains(err.Error(), host) {
				t.Errorf("error %q does not name host %q", err.Error(), host)
			}
		})
	}
}

// A failed download must not leave a .part file behind, or the next run resumes
// from a byte range the server never sent.
func TestFailedDownloadLeavesNoPartFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()

	dir := t.TempDir()
	partPath := dir + "/x.mp4.part"
	e := &Engine{Retry: RetryPolicy{MaxRetries: 0}}
	_ = e.doDownload(context.Background(), &hostSite{url: srv.URL + "/media/x.mp4"},
		site.File{ID: "1", Name: "x.mp4", Size: 100}, dir+"/x.mp4", partPath)

	if _, err := os.Stat(partPath); !os.IsNotExist(err) {
		t.Errorf("403 response left a .part file at %s", partPath)
	}
}

func mustHost(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	return u.Host
}
