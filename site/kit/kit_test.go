package kit

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Anastylosis/Spolia/site"
)

func TestStatusErrors(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			if r.Header.Get("User-Agent") != UserAgent || r.Header.Get("Referer") != "https://x.example/" {
				http.Error(w, "headers", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"n":1}`))
		case "/bad-json":
			_, _ = w.Write([]byte(`<html>`))
		case "/limited":
			w.WriteHeader(http.StatusTooManyRequests)
		case "/forbidden":
			w.WriteHeader(http.StatusForbidden)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	c := &Client{Site: "x", HTTP: ts.Client(), Header: http.Header{"Referer": {"https://x.example/"}}}
	var out struct{ N int }
	if err := c.JSON(context.Background(), http.MethodGet, ts.URL+"/ok", nil, &out); err != nil || out.N != 1 {
		t.Fatalf("JSON = %v, %+v", err, out)
	}
	for path, want := range map[string]error{
		"/missing":   site.ErrNotFound,
		"/limited":   site.ErrRateLimited,
		"/forbidden": site.ErrAuthRequired,
		"/bad-json":  site.ErrSiteChanged,
	} {
		if err := c.JSON(context.Background(), http.MethodGet, ts.URL+path, nil, &out); !errors.Is(err, want) {
			t.Errorf("%s: err = %v, want %v", path, err, want)
		}
	}
	c.ForbiddenIsRateLimit = true
	resp, err := c.Get(context.Background(), ts.URL+"/forbidden")
	if err == nil {
		_ = resp.Body.Close()
	}
	if !errors.Is(err, site.ErrRateLimited) {
		t.Errorf("forbidden as rate limit: err = %v", err)
	}
}
