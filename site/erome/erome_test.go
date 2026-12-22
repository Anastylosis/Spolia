package erome

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/Spolia/site/sitetest"
)

func TestMatch(t *testing.T) {
	sitetest.Matches(t, &Erome{}, []string{
		"https://www.erome.com/a/AbCd1234",
		"https://erome.com/a/AbCd1234",
		"https://pl.erome.com/a/AbCd1234",
		"https://www.erome.com/some_user",
		"https://www.erome.com/some.user?t=reposts",
	}, []string{
		"https://www.erome.com/",
		"https://www.erome.com/explore",
		"https://www.erome.com/search?q=x",
		"https://www.erome.com/a/",
		"https://www.erome.com/a/x/y",
		"https://noterome.com/a/AbCd1234",
		"not a url",
	})
}

const (
	albumOne = `<h1 class="album-title-page">First</h1>
		<div class="media-group" id="1"><div class="img" data-html="#video1"></div>
			<div class="video-lg"><video><source src="https://v1.test/1/AbCd1234/Vid1_480p.mp4" res='480'>
				<source src="https://v1.test/1/AbCd1234/Vid1_720p.mp4" res='720'></video></div>
			<div class="video"><video><source src="https://v1.test/1/AbCd1234/Vid1_720p.mp4" res='720'></video></div></div>
		<div class="media-group" id="2"><div class="img" data-src="https://s1.test/1/AbCd1234/Img1.jpg?v=17">
			<img class="img-front" src="https://s1.test/1/AbCd1234/Img1.jpg?v=17"></div></div>`
	albumTwo = `<h1 class="album-title-page">Second</h1>
		<div class="media-group" id="1"><div class="img" data-src="https://s1.test/1/Two/Img2.jpg?v=17"></div></div>`
)

func profilePage(next string, albums ...string) string {
	s := `<h1 class="username">someone</h1><div id="albums">`
	for _, a := range albums {
		s += `<a class="album-link" href="https://www.erome.com/a/` + a + `"></a><a class="album-title" href="https://www.erome.com/a/` + a + `"></a>`
	}
	return s + `</div>` + next
}

func newTest(t *testing.T) *Erome {
	next := `<a class="page-link" href="/someone?page=2" rel="next"></a>`
	ts := sitetest.Serve(t, map[string]string{
		"/a/AbCd1234":               albumOne,
		"/a/Two":                    albumTwo,
		"/a/empty":                  `<h1 class="album-title-page">Empty</h1>`,
		"/a/changed":                `<p>x</p>`,
		"/someone?page=1":           profilePage(next, "AbCd1234", "Gone"),
		"/someone?page=2":           strings.Replace(profilePage("", "Two"), `class="username"`, `id="user_name"`, 1),
		"/someone?page=1&t=reposts": profilePage("", "Two"),
		"/nothing?page=1":           profilePage(""),
	})
	return &Erome{HTTPClient: ts.Client(), BaseURL: ts.URL, delay: time.Millisecond}
}

func TestResolveAlbum(t *testing.T) {
	e := newTest(t)
	ctx := context.Background()
	album, err := e.Resolve(ctx, "https://pl.erome.com/a/AbCd1234", site.Options{})
	if err != nil {
		t.Fatal(err)
	}
	sitetest.Contract(t, e, album)
	if album.Name != "First" || len(album.Files) != 2 {
		t.Fatalf("album %q with %d files", album.Name, len(album.Files))
	}
	if f := album.Files[0]; f.Name != "Vid1_720p.mp4" || f.ID != "AbCd1234:Vid1" {
		t.Errorf("video = %+v, want the 720p one", f)
	}
	if f := album.Files[1]; f.Name != "Img1.jpg" {
		t.Errorf("image = %+v", f)
	}
	req, _ := e.DownloadRequest(ctx, album.Files[0])
	if req.Headers.Get("Referer") == "" {
		t.Error("videos answer 403 without a Referer")
	}
	for url, want := range map[string]error{
		"https://www.erome.com/a/empty":   site.ErrNotFound,
		"https://www.erome.com/a/missing": site.ErrNotFound,
		"https://www.erome.com/a/changed": site.ErrSiteChanged,
		"https://www.erome.com/nothing":   site.ErrNotFound,
		"https://www.erome.com/nobody":    site.ErrNotFound,
	} {
		if _, err := e.Resolve(ctx, url, site.Options{}); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", url, err, want)
		}
	}
}

func TestResolveProfile(t *testing.T) {
	e := newTest(t)
	ctx := context.Background()
	resolve := func(url string, seen ...string) *site.Album {
		t.Helper()
		var opts site.Options
		if seen != nil {
			opts.Seen = func(id string) bool {
				for _, s := range seen {
					if s == id {
						return true
					}
				}
				return false
			}
		}
		album, err := e.Resolve(ctx, url, opts)
		if err != nil {
			t.Fatal(err)
		}
		return album
	}

	all := resolve("https://www.erome.com/someone")
	sitetest.Contract(t, e, all)
	if len(all.Files) != 3 || len(all.PostIDs) != 3 {
		t.Fatalf("%d files from %v", len(all.Files), all.PostIDs)
	}
	if got := all.Files[0].Name; got != "First - AbCd1234 - 01 - Vid1_720p.mp4" {
		t.Errorf("name = %q", got)
	}
	if n := len(resolve("https://www.erome.com/someone?t=reposts").Files); n != 1 {
		t.Errorf("reposts gave %d files", n)
	}
	if a := resolve("https://www.erome.com/someone", "AbCd1234"); len(a.Files) != 1 || len(a.PostIDs) != 3 || a.StoppedEarly {
		t.Errorf("one seen album: %d files, posts %v", len(a.Files), a.PostIDs)
	}
	if a := resolve("https://www.erome.com/someone", "AbCd1234", "Gone"); !a.StoppedEarly || len(a.Files) != 0 {
		t.Errorf("a whole seen page must stop the listing: %+v", a)
	}
}

func TestDownloadRequestNoLink(t *testing.T) {
	if _, err := (&Erome{}).DownloadRequest(context.Background(), site.File{ID: "x"}); err == nil {
		t.Error("expected an error")
	}
}
