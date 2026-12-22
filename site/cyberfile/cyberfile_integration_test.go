//go:build integration

package cyberfile

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/Spolia/site/sitetest"
)

func TestIntegration_Cyberfile(t *testing.T) {
	link := sitetest.Sample(t, "cyberfile", "")
	s := &Cyberfile{}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	album, err := s.Resolve(ctx, link, site.Options{})
	if err != nil {
		t.Fatalf("Resolve %s: %v", link, err)
	}
	sitetest.Album(t, s, album)

	req, err := s.DownloadRequest(ctx, album.Files[0])
	if err != nil {
		t.Fatalf("DownloadRequest: %v", err)
	}
	get, err := http.NewRequestWithContext(ctx, http.MethodGet, req.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	get.Header = req.Headers
	get.Header.Set("Range", "bytes=0-0")
	resp, err := http.DefaultClient.Do(get)
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		t.Errorf("download answered %d", resp.StatusCode)
	}
}
