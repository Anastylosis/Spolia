// Package kit holds what most site handlers need: requests with the site's
// headers, HTTP failures turned into site errors, and JSON and HTML decoding.
// CONTRIBUTING.md shows it in use.
package kit

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/Anastylosis/Spolia/site"
)

// UserAgent is a current desktop browser's.
const UserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/125.0.0.0 Safari/537.36"

// Agent names Spolia honestly, for sites that ask downloaders to identify
// themselves. The CLI adds its version.
var Agent = "Spolia (+https://github.com/Anastylosis/Spolia)"

// Client sends one site's requests. The zero value works.
type Client struct {
	// Site prefixes every error, such as "bunkr".
	Site string
	// HTTP defaults to http.DefaultClient; tests point it at a fixture server.
	HTTP *http.Client
	// Header is sent with every request. User-Agent defaults to UserAgent.
	Header http.Header
	// ForbiddenIsRateLimit maps 403 to site.ErrRateLimited instead of
	// site.ErrAuthRequired, for hosts that answer throttling with 403.
	ForbiddenIsRateLimit bool
}

// Do sends req with the client's headers. A response of 400 or above becomes
// an error, with the body closed.
func (c *Client) Do(req *http.Request) (*http.Response, error) {
	for k, v := range c.Header {
		if req.Header.Get(k) == "" {
			req.Header[k] = v
		}
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", UserAgent)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", c.Site, err)
	}
	if resp.StatusCode < 400 {
		return resp, nil
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
	return nil, c.StatusError(resp.StatusCode, req.URL.String())
}

// StatusError maps an HTTP status to the matching site error.
func (c *Client) StatusError(code int, url string) error {
	switch code {
	case http.StatusNotFound, http.StatusGone:
		return fmt.Errorf("%s: %w: %s", c.Site, site.ErrNotFound, url)
	case http.StatusTooManyRequests:
		return fmt.Errorf("%s: %w", c.Site, site.ErrRateLimited)
	case http.StatusUnauthorized:
		return fmt.Errorf("%s: %w", c.Site, site.ErrAuthRequired)
	case http.StatusForbidden:
		if c.ForbiddenIsRateLimit {
			return fmt.Errorf("%s: %w: forbidden", c.Site, site.ErrRateLimited)
		}
		return fmt.Errorf("%s: %w: forbidden", c.Site, site.ErrAuthRequired)
	default:
		return fmt.Errorf("%s: unexpected status %d for %s", c.Site, code, url)
	}
}

// Get fetches url. The caller closes the body.
func (c *Client) Get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	return c.Do(req)
}

// JSON sends method to url, with body encoded as JSON when not nil, and
// decodes the answer into dst. A body that does not decode means the site
// changed.
func (c *Client) JSON(ctx context.Context, method, url string, body, dst any) error {
	var r io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, r)
	if err != nil {
		return err
	}
	if c.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "application/json")
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
		return fmt.Errorf("%s: %w: decode %s: %w", c.Site, site.ErrSiteChanged, url, err)
	}
	return nil
}

// HTML fetches and parses a page.
func (c *Client) HTML(ctx context.Context, url string) (*goquery.Document, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if c.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "text/html,application/xhtml+xml")
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	doc, err := goquery.NewDocumentFromReader(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("%s: parse %s: %w", c.Site, url, err)
	}
	return doc, nil
}

// CookiesFor returns the cookies that belong to host: a cookie for
// "instagram.com" or ".instagram.com" goes to www.instagram.com too.
func CookiesFor(cookies []*http.Cookie, host string) []*http.Cookie {
	host = strings.ToLower(host)
	var out []*http.Cookie
	for _, c := range cookies {
		d := strings.TrimPrefix(strings.ToLower(c.Domain), ".")
		if d != "" && (host == d || strings.HasSuffix(host, "."+d)) {
			out = append(out, c)
		}
	}
	return out
}

// ParseCookies reads a Netscape cookies.txt, the format browser extensions
// export. Expired cookies are dropped.
func ParseCookies(r io.Reader) ([]*http.Cookie, error) {
	var out []*http.Cookie
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		line = strings.TrimPrefix(line, "#HttpOnly_")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 7 {
			return nil, fmt.Errorf("cookies line %d: want 7 tab-separated fields, got %d", n, len(f))
		}
		exp, err := strconv.ParseInt(f[4], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("cookies line %d: bad expiry %q", n, f[4])
		}
		if exp > 0 && time.Unix(exp, 0).Before(time.Now()) {
			continue
		}
		out = append(out, &http.Cookie{Domain: f[0], Path: f[2], Secure: strings.EqualFold(f[3], "TRUE"), Name: f[5], Value: f[6]})
	}
	return out, sc.Err()
}
