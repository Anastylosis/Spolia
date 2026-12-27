//go:build integration

package simpcity

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/Spolia/site/kit"
	"github.com/Anastylosis/Spolia/site/sitetest"
)

// SimpCity shows posts only to logged-in users, so this needs a cookies.txt
// with a simpcity session as well as a post link.
func TestIntegration_Expand(t *testing.T) {
	path := os.Getenv("SPOLIA_SAMPLE_SIMPCITY_COOKIES")
	if path == "" {
		t.Skip("set SPOLIA_SAMPLE_SIMPCITY_COOKIES to a cookies.txt with a SimpCity login")
	}
	sample := sitetest.Sample(t, "simpcity", "")
	fh, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = fh.Close() }()
	cookies, err := kit.ParseCookies(fh)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	exp, err := (&SimpCity{}).Expand(ctx, sample, site.Options{Cookies: cookies})
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	if len(exp.Links) == 0 && exp.Album == nil {
		t.Fatal("the post gave nothing")
	}
	t.Logf("%s: %d links", exp.Name, len(exp.Links))
}
