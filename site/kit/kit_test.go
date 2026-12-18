package kit

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestCookies(t *testing.T) {
	in := "# Netscape HTTP Cookie File\n" +
		".instagram.com\tTRUE\t/\tTRUE\t4102444800\tsessionid\tabc\n" +
		"#HttpOnly_.instagram.com\tTRUE\t/\tTRUE\t4102444800\tcsrftoken\txyz\n" +
		".example.com\tTRUE\t/\tFALSE\t4102444800\tother\t1\n" +
		".instagram.com\tTRUE\t/\tTRUE\t1000\told\tgone\n"
	cookies, err := ParseCookies(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(cookies) != 3 {
		t.Fatalf("got %d cookies, want 3 (the expired one dropped)", len(cookies))
	}
	ig := CookiesFor(cookies, "www.instagram.com")
	if len(ig) != 2 || ig[0].Name != "sessionid" {
		t.Errorf("instagram cookies = %v", ig)
	}
	if len(CookiesFor(cookies, "notinstagram.com")) != 0 {
		t.Error("a cookie must not leak to a host that merely ends in the same letters")
	}
	if _, err := ParseCookies(strings.NewReader("bad line\n")); err == nil {
		t.Error("a malformed line must be an error")
	}
}
