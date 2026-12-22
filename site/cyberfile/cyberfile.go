// Package cyberfile handles cyberfile.me files and folders.
package cyberfile

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/Spolia/site/kit"
)

const (
	defaultBaseURL = "https://cyberfile.me"
	maxFolders     = 500
	maxPages       = 1000
)

var (
	fileID   = regexp.MustCompile(`^[A-Za-z0-9]{3,8}$`)
	folderID = regexp.MustCompile(`^[a-f0-9]{32}$`)
	// The page's own scripts name what it shows.
	nodeRe    = regexp.MustCompile(`loadImages\('folder',\s*'(\d+)'`)
	contentRe = regexp.MustCompile(`showFileInformation\((\d+)\)`)
	linkRe    = regexp.MustCompile(`openUrl\('([^']*[?&]download_token=[^']*)'\)`)
	// notFiles are the site's own pages, which share the shape of a file link.
	notFiles = map[string]bool{"account": true, "register": true, "login": true, "upgrade": true, "contact": true, "faq": true, "terms": true, "privacy": true, "report": true, "folder": true, "shared": true}
)

func init() { site.Register(&Cyberfile{}) }

type Cyberfile struct {
	HTTPClient *http.Client
	BaseURL    string // tests point it at a fixture server
	delay      time.Duration
}

func (c *Cyberfile) Name() string { return "cyberfile" }

func (c *Cyberfile) Match(rawURL string) bool {
	_, _, ok := parseURL(rawURL)
	return ok
}

func (c *Cyberfile) Limits() site.Limits {
	return site.Limits{Concurrency: 1, ResolveDelay: time.Second, DownloadDelay: time.Second}
}

func (c *Cyberfile) client() *kit.Client {
	return &kit.Client{Site: c.Name(), HTTP: c.HTTPClient, Header: http.Header{"Referer": {c.base() + "/"}}}
}

func (c *Cyberfile) base() string {
	if c.BaseURL != "" {
		return c.BaseURL
	}
	return defaultBaseURL
}

func (c *Cyberfile) Resolve(ctx context.Context, rawURL string, _ site.Options) (*site.Album, error) {
	kind, id, ok := parseURL(rawURL)
	if !ok {
		return nil, fmt.Errorf("cyberfile: %w: %s", site.ErrNotFound, rawURL)
	}
	if kind == "folder" {
		return c.folder(ctx, id)
	}

	doc, err := c.page(ctx, "/"+id)
	if err != nil {
		return nil, err
	}
	m := contentRe.FindStringSubmatch(doc.Find("script").Text())
	if m == nil {
		return nil, fmt.Errorf("cyberfile: %w: no file in the page of %s", site.ErrSiteChanged, id)
	}
	info, err := c.details(ctx, m[1])
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(info.Find(".image-name-title").First().Text())
	if name == "" {
		return nil, fmt.Errorf("cyberfile: %w: no name for file %s", site.ErrSiteChanged, id)
	}
	return &site.Album{ID: id, Files: []site.File{
		{ID: id, Name: name, Size: -1, URL: defaultBaseURL + "/" + id, Ref: m[1]},
	}}, nil
}

// folder reads a folder and everything below it.
func (c *Cyberfile) folder(ctx context.Context, root string) (*site.Album, error) {
	type todo struct{ id, path string }
	album := &site.Album{ID: root, Kind: site.KindHost}
	queue := []todo{{id: root}}
	queued := map[string]bool{root: true}
	seen := map[string]bool{}
	for i := 0; i < len(queue); i++ {
		if i >= maxFolders {
			return nil, fmt.Errorf("cyberfile: %w: more than %d folders", site.ErrSiteChanged, maxFolders)
		}
		if i > 0 {
			if err := c.wait(ctx); err != nil {
				return nil, err
			}
		}
		at := queue[i]
		doc, err := c.page(ctx, "/folder/"+at.id)
		if err != nil {
			return nil, err
		}
		// A deleted folder answers with the login page.
		if doc.Find("#form_login").Length() > 0 {
			return nil, fmt.Errorf("cyberfile: %w: folder %s", site.ErrNotFound, at.id)
		}
		m := nodeRe.FindStringSubmatch(doc.Find("script").Text())
		if m == nil {
			return nil, fmt.Errorf("cyberfile: %w: no folder in the page of %s", site.ErrSiteChanged, at.id)
		}
		title, _, _ := strings.Cut(doc.Find("title").First().Text(), " Folder - ")
		title = strings.TrimSpace(title)
		here := ""
		if i == 0 {
			album.Name = title
		} else {
			// The name is one folder, whatever it contains.
			here = strings.Trim(at.path+"/"+strings.NewReplacer("/", "_", `\`, "_").Replace(title), "/")
		}

		for page := 1; ; page++ {
			if page > maxPages {
				return nil, fmt.Errorf("cyberfile: %w: more than %d pages", site.ErrSiteChanged, maxPages)
			}
			list, err := c.ajax(ctx, "load_files", url.Values{
				"pageType": {"folder"}, "nodeId": {m[1]}, "pageStart": {strconv.Itoa(page)}, "perPage": {"0"}, "filterOrderBy": {""},
			})
			if err != nil {
				return nil, err
			}
			last, err := strconv.Atoi(list.Find("#rspTotalPages").AttrOr("value", ""))
			if err != nil {
				return nil, fmt.Errorf("cyberfile: %w: no page count for folder %s", site.ErrSiteChanged, at.id)
			}
			list.Find("[fileid][dtfullurl]").Each(func(_ int, s *goquery.Selection) {
				kind, id, ok := parseURL(s.AttrOr("dtfullurl", ""))
				if !ok || kind != "file" || seen[id] {
					return
				}
				seen[id] = true
				f := site.File{ID: id, Name: s.AttrOr("dtfilename", id), Size: -1, URL: defaultBaseURL + "/" + id, Folder: here, Ref: s.AttrOr("fileid", "")}
				if n, err := strconv.ParseInt(s.AttrOr("dtsizeraw", ""), 10, 64); err == nil && n > 0 {
					f.Size = n
				}
				album.Files = append(album.Files, f)
			})
			list.Find("[folderid][sharing-url]").Each(func(_ int, s *goquery.Selection) {
				kind, id, ok := parseURL(s.AttrOr("sharing-url", ""))
				if ok && kind == "folder" && !queued[id] {
					queued[id] = true
					queue = append(queue, todo{id: id, path: here})
				}
			})
			if page >= last {
				break
			}
			if err := c.wait(ctx); err != nil {
				return nil, err
			}
		}
	}
	if len(album.Files) == 0 {
		return nil, fmt.Errorf("cyberfile: %w: no files in folder %s", site.ErrNotFound, root)
	}
	return album, nil
}

// DownloadRequest asks for the file's link just before the download, since
// its token expires.
func (c *Cyberfile) DownloadRequest(ctx context.Context, file site.File) (*site.DownloadRequest, error) {
	if file.Ref == "" {
		return nil, fmt.Errorf("cyberfile: no content ID for %s", file.ID)
	}
	info, err := c.details(ctx, file.Ref)
	if err != nil {
		return nil, err
	}
	link := ""
	info.Find("[onclick]").EachWithBreak(func(_ int, s *goquery.Selection) bool {
		if m := linkRe.FindStringSubmatch(s.AttrOr("onclick", "")); m != nil {
			link = m[1]
		}
		return link == ""
	})
	if link == "" {
		return nil, fmt.Errorf("cyberfile: %w: no download link for %s", site.ErrSiteChanged, file.ID)
	}
	return &site.DownloadRequest{
		URL:     link,
		Headers: http.Header{"User-Agent": {kit.UserAgent}, "Referer": {c.base() + "/"}},
	}, nil
}

func (c *Cyberfile) details(ctx context.Context, contentID string) (*goquery.Document, error) {
	return c.ajax(ctx, "file_details", url.Values{"u": {contentID}})
}

func (c *Cyberfile) page(ctx context.Context, path string) (*goquery.Document, error) {
	doc, err := c.client().HTML(ctx, c.base()+path)
	if err != nil {
		return nil, err
	}
	return doc, usable(doc)
}

// ajax calls the site's own endpoint, which wraps a piece of HTML in JSON.
func (c *Cyberfile) ajax(ctx context.Context, name string, form url.Values) (*goquery.Document, error) {
	link := c.base() + "/account/ajax/" + name
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, link, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	resp, err := c.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	var out struct {
		HTML string `json:"html"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("cyberfile: %w: decode %s: %w", site.ErrSiteChanged, name, err)
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(out.HTML))
	if err != nil {
		return nil, fmt.Errorf("cyberfile: parse %s: %w", name, err)
	}
	return doc, usable(doc)
}

func usable(doc *goquery.Document) error {
	if doc.Find("#folderPasswordForm, #filePassword").Length() > 0 {
		return fmt.Errorf("cyberfile: %w: password-protected links are not supported yet", site.ErrAuthRequired)
	}
	text := doc.Text()
	if strings.Contains(text, "File has been removed") {
		return fmt.Errorf("cyberfile: %w: file has been removed", site.ErrNotFound)
	}
	if strings.Contains(text, "File is not publicly available") {
		return fmt.Errorf("cyberfile: %w: file is not public", site.ErrAuthRequired)
	}
	return nil
}

func (c *Cyberfile) wait(ctx context.Context) error {
	d := c.delay
	if d == 0 {
		d = 500 * time.Millisecond
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// parseURL splits a link into "file" or "folder" and its ID; both may end in
// a name, which does not matter.
func parseURL(rawURL string) (kind, id string, ok bool) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", "", false
	}
	if strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.") != "cyberfile.me" {
		return "", "", false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if parts[0] == "folder" {
		if (len(parts) == 2 || len(parts) == 3) && folderID.MatchString(parts[1]) {
			return "folder", parts[1], true
		}
		return "", "", false
	}
	if len(parts) <= 2 && fileID.MatchString(parts[0]) && !notFiles[strings.ToLower(parts[0])] {
		return "file", parts[0], true
	}
	return "", "", false
}
