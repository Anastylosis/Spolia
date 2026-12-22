package goonbox

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/Spolia/site/sitetest"
)

func TestMatch(t *testing.T) {
	sitetest.Matches(t, &Goonbox{}, []string{
		"https://goonbox.cr/img/AbC12",
		"https://goonbox.cr/img/some-title.AbC12",
		"https://goonbox.cr/a/my-album.XyZ9",
		"https://goonbox.cr/u/jane",
		"https://goonbox.cr/u/jane/images",
		"https://goonbox.cr/u/jane?tab=images",
		"https://jpg7.cr/img/some-title.AbC12",
		"https://jpg5.su/a/my-album.XyZ9",
		"https://jpg.church/img/some-title.AbC12",
	}, []string{
		"https://goonbox.cr/",
		"https://goonbox.cr/explore",
		"https://goonbox.cr/a/",
		"https://goonbox.cr/a/x.y/z",
		"https://goonbox.cr/u/..",
		"https://jpg7.cr/u/jane",
		"https://jpg8.su/img/AbC12",
		"https://notgoonbox.cr/img/AbC12",
		"not a url",
	})
}

func TestResolve(t *testing.T) {
	const (
		one   = `{"encoded_id":"i1","original_filename":"one.jpg","size_bytes":1133913,"original_url":"https://cdn.test/x/1.jpg"}`
		two   = `{"encoded_id":"i2","original_filename":"two","original_url":"https://cdn.test/x/2.png"}`
		three = `{"encoded_id":"i3","original_filename":null,"original_url":"https://cdn.test/x/3.webp"}`
	)
	q := func(page string) string { return "/images?page=" + page + "&per_page=100&sort=newest" }
	ts := sitetest.Serve(t, map[string]string{
		"/api/images/i1":              `{"image":` + one + `}`,
		"/api/images/old":             `{"redirect":"/api/images/i1"}`,
		"/api/images/away":            `{"redirect":"https://elsewhere.test/api/images/i1"}`,
		"/api/images/loop":            `{"redirect":"/api/images/loop"}`,
		"/api/albums/Old1":            `{"redirect":"/api/albums/XyZ9"}`,
		"/api/images/odd":             `{"other":1}`,
		"/api/albums/XyZ9":            `{"album":{"title":"My album","encoded_id":"XyZ9"}}`,
		"/api/albums/XyZ9" + q("1"):   `{"images":[` + one + `,` + two + `],"pagination":{"current_page":1,"last_page":2}}`,
		"/api/albums/XyZ9" + q("2"):   `{"images":[` + two + `,` + three + `],"pagination":{"current_page":2,"last_page":2}}`,
		"/api/users/jane" + q("1"):    `{"images":[` + one + `],"pagination":{"current_page":1,"last_page":1}}`,
		"/api/users/none" + q("1"):    `{"images":[],"pagination":{"current_page":1,"last_page":1}}`,
		"/api/users/nopages" + q("1"): `{"images":[` + one + `]}`,
	})
	g := &Goonbox{HTTPClient: ts.Client(), BaseURL: ts.URL, pageDelay: time.Millisecond}
	ctx := context.Background()

	for _, tt := range []struct {
		url, name string
		files     []string
	}{
		{"https://goonbox.cr/img/a-title.i1", "", []string{"one.jpg"}},
		{"https://jpg6.su/a/my-album.XyZ9", "My album", []string{"one.jpg", "two.png", "3.webp"}},
		{"https://jpg3.su/img/a-title.old", "", []string{"one.jpg"}},
		{"https://jpg3.su/a/my-album.Old1", "My album", []string{"one.jpg", "two.png", "3.webp"}},
		{"https://goonbox.cr/u/jane", "jane", []string{"one.jpg"}},
	} {
		album, err := g.Resolve(ctx, tt.url, site.Options{})
		if err != nil {
			t.Errorf("%s: %v", tt.url, err)
			continue
		}
		sitetest.Contract(t, g, album)
		if album.Name != tt.name || len(album.Files) != len(tt.files) {
			t.Errorf("%s: %q with %d files, want %q with %d", tt.url, album.Name, len(album.Files), tt.name, len(tt.files))
			continue
		}
		for i, want := range tt.files {
			if album.Files[i].Name != want {
				t.Errorf("%s: file %d = %q, want %q", tt.url, i, album.Files[i].Name, want)
			}
		}
	}

	album, err := g.Resolve(ctx, "https://goonbox.cr/img/i1", site.Options{})
	if err != nil || album.Files[0].Size != 1133913 {
		t.Errorf("size not read: %+v, %v", album, err)
	}

	for url, want := range map[string]error{
		"https://goonbox.cr/img/missing": site.ErrNotFound,
		"https://goonbox.cr/u/none":      site.ErrNotFound,
		"https://goonbox.cr/img/odd":     site.ErrSiteChanged,
		"https://goonbox.cr/img/away":    site.ErrSiteChanged,
		"https://goonbox.cr/img/loop":    site.ErrSiteChanged,
		"https://goonbox.cr/u/nopages":   site.ErrSiteChanged,
	} {
		if _, err := g.Resolve(ctx, url, site.Options{}); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", url, err, want)
		}
	}
}

func TestDownloadRequestNoLink(t *testing.T) {
	if _, err := (&Goonbox{}).DownloadRequest(context.Background(), site.File{ID: "x"}); err == nil {
		t.Error("expected an error")
	}
}
