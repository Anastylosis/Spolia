// Package input reads the links for one run from arguments and link files.
package input

import (
	"bufio"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/Anastylosis/Spolia/site"
)

type Link struct {
	URL     string
	Options site.Options
	// From says where the link was read, for error messages.
	From string
}

// Parse reads one link per line: a URL, then optional key=value options.
// Blank lines and lines starting with # are skipped.
func Parse(r io.Reader, name string) ([]Link, error) {
	var links []Link
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		from := fmt.Sprintf("%s:%d", name, n)
		link, err := parseLine(line)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", from, err)
		}
		link.From = from
		links = append(links, link)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return links, nil
}

// Check reports whether u is an http(s) link.
func Check(u string) error {
	p, err := url.Parse(u)
	if err != nil || (p.Scheme != "http" && p.Scheme != "https") || p.Host == "" {
		return fmt.Errorf("%q is not an http(s) link", u)
	}
	return nil
}

func parseLine(line string) (Link, error) {
	fields := strings.Fields(line)
	link := Link{URL: fields[0]}
	if err := Check(link.URL); err != nil {
		return link, err
	}
	for _, f := range fields[1:] {
		key, value, ok := strings.Cut(f, "=")
		if !ok {
			return link, fmt.Errorf("%q is not key=value", f)
		}
		switch key {
		case "password":
			link.Options.Password = value
		default:
			return link, fmt.Errorf("unknown option %q", key)
		}
	}
	return link, nil
}

// Dedupe drops repeated URLs, keeping the first.
func Dedupe(links []Link) (kept []Link, dropped int) {
	seen := make(map[string]bool, len(links))
	for _, l := range links {
		if seen[l.URL] {
			dropped++
			continue
		}
		seen[l.URL] = true
		kept = append(kept, l)
	}
	return kept, dropped
}
