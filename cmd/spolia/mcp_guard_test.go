package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Anastylosis/Spolia/site"
)

func noProxy(t *testing.T) {
	t.Helper()
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		t.Setenv(name, "")
	}
}

func TestMCPLocalNames(t *testing.T) {
	for host, local := range map[string]bool{
		"localhost": true, "LOCALHOST.": true, "a.localhost": true, "nas": true, "nas.local": true, "metadata.google.internal": true, "router.home.arpa": true,
		"127.0.0.1": true, "127.1": true, "2130706433": true, "0x7f.0.0.1": true, "0x7f000001": true, "::1": true, "fe80::1%eth0": true, "::ffff:10.0.0.1": true, "": true,
		"files.fake.test": false, "bunkr.cr": false, "1.1.1.1": false, "cdn1.example": false, "localhost.example": false, "x.0xabc.example": false,
	} {
		if got := localName(host); got != local {
			t.Errorf("%q: %v", host, got)
		}
	}
}

// A public page sends the request on to this computer.
func TestMCPRefusesLocalRedirects(t *testing.T) {
	noProxy(t)
	var hits atomic.Int32
	inside := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer inside.Close()
	at, _ := url.Parse(inside.URL)
	for _, target := range []string{inside.URL, "http://localhost:" + at.Port(), "http://[::ffff:127.0.0.1]:" + at.Port()} {
		c := &http.Client{Transport: publicNames{roundTrip(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host != "files.fake.test" {
				return publicTransport(http.DefaultTransport.(*http.Transport).Clone()).RoundTrip(r)
			}
			return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {target}}, Body: http.NoBody, Request: r}, nil
		})}}
		res, err := c.Get("https://files.fake.test/a")
		if err == nil {
			_ = res.Body.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "local address") {
			t.Errorf("%s: %v", target, err)
		}
	}
	if hits.Load() != 0 {
		t.Error("it reached this computer")
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A proxy on this computer works, and is no way in to what is beside it.
func TestMCPBehindAProxy(t *testing.T) {
	noProxy(t)
	var asked atomic.Value
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Store(r.URL.String())
		_, _ = io.WriteString(w, "through")
	}))
	defer proxy.Close()
	beside := httptest.NewServer(http.NotFoundHandler())
	defer beside.Close()
	at, _ := url.Parse(proxy.URL)
	t.Setenv("HTTP_PROXY", at.Host)
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = http.ProxyURL(at)
	c := &http.Client{Transport: publicTransport(tr)}
	res, err := c.Get("http://files.fake.test/a")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if asked.Load() != "http://files.fake.test/a" {
		t.Errorf("the proxy got %v", asked.Load())
	}
	for _, u := range []string{beside.URL, "http://192.168.1.1/", "http://nas/", proxy.URL} {
		if res, err := c.Get(u); err == nil {
			_ = res.Body.Close()
			t.Errorf("%s was fetched", u)
		}
	}
}

func TestMCPProxyAddresses(t *testing.T) {
	noProxy(t)
	t.Setenv("HTTP_PROXY", "proxy.test")
	t.Setenv("HTTPS_PROXY", "https://u:p@proxy.test")
	t.Setenv("http_proxy", "socks5://127.0.0.1")
	want := "[proxy.test:80 proxy.test:443 127.0.0.1:1080]"
	if runtime.GOOS == "windows" { // there http_proxy is HTTP_PROXY
		want = "[127.0.0.1:1080 proxy.test:443 127.0.0.1:1080 proxy.test:443]"
	}
	if got := fmt.Sprint(proxyAddresses()); got != want {
		t.Error(got)
	}
}

// pageFake is a site whose page is on this computer, fetched as handlers do.
type pageFake struct{ mcpFake }

func (*pageFake) Name() string        { return "pagehost" }
func (*pageFake) Match(u string) bool { return strings.HasPrefix(u, "https://pages.fake.test/") }
func (*pageFake) Expands(string) bool { return false }
func (*pageFake) Resolve(ctx context.Context, _ string, _ site.Options) (*site.Album, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, os.Getenv("SPOLIA_MCP_PAGE"), nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	return nil, res.Body.Close()
}
