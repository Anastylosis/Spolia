package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

// The server fetches what an AI names and what pages point at, so none of its
// requests to sites may reach this computer or its network. docs/mcp.md says
// what holds behind a proxy.

var errLocal = errors.New("refusing to fetch from a local address")

// guardSites covers what the site handlers fetch, which goes through
// http.DefaultClient. Stash and Cove have clients of their own and may be local.
func guardSites() {
	http.DefaultClient = &http.Client{Transport: publicTransport(http.DefaultTransport.(*http.Transport).Clone())}
}

// publicOnly does the same for downloads.
func publicOnly(c *http.Client) *http.Client {
	c.Transport = publicTransport(c.Transport.(*http.Transport))
	return c
}

func publicTransport(t *http.Transport) http.RoundTripper {
	proxies := proxyAddresses()
	open := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}
	public := *open
	public.Control = refuseLocal
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if slices.Contains(proxies, addr) {
			return open.DialContext(ctx, network, addr)
		}
		return public.DialContext(ctx, network, addr)
	}
	return publicNames{t}
}

// publicNames refuses local names in every request, redirects included. Behind
// a proxy the dialer sees only the proxy, so the name is all there is to judge;
// it is not looked up, since the proxy may exist to do that.
type publicNames struct{ next http.RoundTripper }

func (p publicNames) RoundTrip(req *http.Request) (*http.Response, error) {
	if localName(req.URL.Hostname()) {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, errLocal
	}
	return p.next.RoundTrip(req)
}

// proxyAddresses are the proxies the environment names, as they are dialled.
func proxyAddresses() []string {
	var out []string
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		v := os.Getenv(name)
		if v == "" {
			continue
		}
		if !strings.Contains(v, "://") {
			v = "http://" + v
		}
		u, err := url.Parse(v)
		if err != nil || u.Hostname() == "" {
			continue
		}
		port := u.Port()
		if port == "" {
			port = map[string]string{"https": "443", "socks5": "1080", "socks5h": "1080"}[u.Scheme]
			if port == "" {
				port = "80"
			}
		}
		out = append(out, net.JoinHostPort(u.Hostname(), port))
	}
	return out
}

var (
	localSuffix = regexp.MustCompile(`(^|\.)(localhost|localdomain|local|internal|intranet|private|corp|home|lan|home\.arpa)$`)
	// numeric is how some resolvers read an address written in a short form.
	numeric = regexp.MustCompile(`(^|\.)(0x[0-9a-f]*|[0-9]+)$`)
)

func localName(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if ip, err := netip.ParseAddr(host); err == nil {
		return localIP(ip)
	}
	return !strings.Contains(host, ".") || localSuffix.MatchString(host) || numeric.MatchString(host)
}

func refuseLocal(_, address string, _ syscall.RawConn) error {
	a, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	if localIP(a.Addr()) {
		return errLocal
	}
	return nil
}

func localIP(ip netip.Addr) bool {
	ip = ip.WithZone("").Unmap()
	b := ip.As16()
	// An IPv4 address inside an IPv6 one, as networks without IPv4 write it.
	switch {
	case nat64.Contains(ip):
		ip = netip.AddrFrom4([4]byte(b[12:16]))
	case sixToFour.Contains(ip):
		ip = netip.AddrFrom4([4]byte(b[2:6]))
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified() ||
		slices.ContainsFunc(notPublic, func(p netip.Prefix) bool { return p.Contains(ip) })
}

var (
	nat64     = netip.MustParsePrefix("64:ff9b::/96")
	sixToFour = netip.MustParsePrefix("2002::/16")
	// notPublic are the ranges netip has no question for: "this network",
	// carrier NAT and Tailscale, benchmarks, reserved, and old or local IPv6.
	notPublic = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("::/96"),
		netip.MustParsePrefix("fec0::/10"), netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("2001::/32"),
	}
)
