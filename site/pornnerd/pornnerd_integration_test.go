//go:build integration

package pornnerd

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Anastylosis/Spolia/internal/config"
	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/Spolia/site/sitetest"
)

// Needs SPOLIA_SAMPLE_PORNNERD_LOGIN: a file with the membership's username on
// line 1 and password on line 2.
func TestIntegration_OneScene(t *testing.T) {
	path := os.Getenv("SPOLIA_SAMPLE_PORNNERD_LOGIN")
	if path == "" {
		t.Skip("set SPOLIA_SAMPLE_PORNNERD_LOGIN to a credentials file for the membership")
	}
	user, password, err := config.Login{CredentialsFile: path}.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	p := &PornNerd{}
	p.SetLogin(user, password)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// The one-video site keeps the test to a couple of requests.
	link := sitetest.Sample(t, "pornnerd", "https://www.pornnerdnetwork.com/members/IvoryCane/")
	album, err := p.Resolve(ctx, link, site.Options{Quality: "smallest", Types: []string{"video"}})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	sitetest.Album(t, p, album)
	for _, f := range album.Files {
		if f.Size <= 0 || strings.Contains(f.Ref, password) {
			t.Errorf("file %q: size %d", f.Name, f.Size)
		}
	}
}
