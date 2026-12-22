package cyberfile

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/Spolia/site/sitetest"
)

const (
	rootID = "0123456789abcdef0123456789abcdef"
	subID  = "fedcba9876543210fedcba9876543210"
	lockID = "11111111111111111111111111111111"
	goneID = "22222222222222222222222222222222"
)

func TestMatch(t *testing.T) {
	sitetest.Matches(t, &Cyberfile{}, []string{
		"https://cyberfile.me/abcd",
		"https://cyberfile.me/abcd/some_name.mp4",
		"https://cyberfile.me/folder/" + rootID,
		"https://www.cyberfile.me/folder/" + rootID + "/Name",
	}, []string{
		"https://cyberfile.me/",
		"https://cyberfile.me/account/login",
		"https://cyberfile.me/register",
		"https://cyberfile.me/folder/short",
		"https://cyberfile.me/shared/abcdef",
		"https://notcyberfile.me/abcd",
		"not a url",
	})
}

func newTest(t *testing.T) *Cyberfile {
	folder := func(name, node string) string {
		return `<title>` + name + ` Folder - CyberFile</title><script>loadImages('folder', folderId); loadImages('folder', '` + node + `', 1, 0, '');</script>`
	}
	file := func(id, content, name, size string) string {
		return `<div dtfullurl="https://cyberfile.me/` + id + `" dtfilename="` + name + `" dtsizeraw="` + size + `" fileId="` + content + `" class="fileItem` + content + `"></div>`
	}
	pages := map[string]string{
		"/folder/" + rootID: folder("My files", "10"),
		"/folder/" + subID:  folder("a/b", "11"),
		"/folder/" + lockID: folder("Locked", "12"),
		"/folder/" + goneID: `<form id="form_login"></form>`,
		"/abcd":             `<script>function showFileInformation(fileId) {} showFileInformation(853);</script>`,
		"/zzzz":             `<p>File has been removed.</p>`,
		"/odd1":             `<p>x</p>`,
	}
	ajax := map[string]string{
		"load_files 10 1": file("abcd", "853", "one.mp4", "1448056632") + `<input id="rspTotalPages" value="2"/>`,
		"load_files 10 2": file("abce", "854", "two.mp4", "") + `<div folderId="11" sharing-url="https://cyberfile.me/folder/` + subID + `"></div>` +
			`<input id="rspTotalPages" value="2"/>`,
		// The subfolder links back up, which must not loop.
		"load_files 11 1": file("abcf", "855", "three.jpg", "7") + `<div folderId="10" sharing-url="https://cyberfile.me/folder/` + rootID + `"></div>` +
			`<input id="rspTotalPages" value="1"/>`,
		"load_files 12 1": `<form id="folderPasswordForm"></form>`,
	}
	for _, id := range []string{"853", "854", "855"} {
		ajax["file_details "+id+" "] = `<div class="image-name-title"> one.mp4 </div><source src="https://p2.test/x?download_token=embed">` +
			`<button onClick="openUrl('https://p2.test/` + id + `?download_token=real'); return false;">Download</button>`
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			id := r.FormValue("nodeId") + r.FormValue("u")
			html, ok := ajax[r.URL.Path[len("/account/ajax/"):]+" "+id+" "+r.FormValue("pageStart")]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"html": html})
			return
		}
		body, ok := pages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(ts.Close)
	return &Cyberfile{HTTPClient: ts.Client(), BaseURL: ts.URL, delay: time.Millisecond}
}

func TestResolveFolder(t *testing.T) {
	c := newTest(t)
	album, err := c.Resolve(context.Background(), "https://cyberfile.me/folder/"+rootID+"/x", site.Options{})
	if err != nil {
		t.Fatal(err)
	}
	sitetest.Contract(t, c, album)
	if album.Name != "My files" || len(album.Files) != 3 {
		t.Fatalf("folder %q with %d files", album.Name, len(album.Files))
	}
	if f := album.Files[0]; f.ID != "abcd" || f.Name != "one.mp4" || f.Size != 1448056632 || f.Folder != "" {
		t.Errorf("first file = %+v", f)
	}
	if f := album.Files[1]; f.Size != -1 {
		t.Errorf("a file without a size = %+v", f)
	}
	if f := album.Files[2]; f.Folder != "a_b" {
		t.Errorf("subfolder = %q, want one level", f.Folder)
	}
}

func TestResolveFile(t *testing.T) {
	c := newTest(t)
	ctx := context.Background()
	album, err := c.Resolve(ctx, "https://cyberfile.me/abcd/one.mp4", site.Options{})
	if err != nil {
		t.Fatal(err)
	}
	sitetest.Contract(t, c, album)
	if album.Files[0].Name != "one.mp4" {
		t.Errorf("name = %q", album.Files[0].Name)
	}
	req, err := c.DownloadRequest(ctx, album.Files[0])
	if err != nil || req.URL != "https://p2.test/853?download_token=real" {
		t.Errorf("download = %+v, %v; want the button's link", req, err)
	}
}

func TestResolveErrors(t *testing.T) {
	c := newTest(t)
	for url, want := range map[string]error{
		"https://cyberfile.me/folder/" + lockID: site.ErrAuthRequired,
		"https://cyberfile.me/folder/" + goneID: site.ErrNotFound,
		"https://cyberfile.me/zzzz":             site.ErrNotFound,
		"https://cyberfile.me/none":             site.ErrNotFound,
		"https://cyberfile.me/odd1":             site.ErrSiteChanged,
	} {
		if _, err := c.Resolve(context.Background(), url, site.Options{}); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", url, err, want)
		}
	}
}
