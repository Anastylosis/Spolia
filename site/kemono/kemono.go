package kemono

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/Anastylosis/Spolia/site"
	"github.com/Anastylosis/Spolia/site/kit"
)

const (
	defaultBaseURL      = "https://kemono.cr"
	defaultThumbnailURL = "https://img.kemono.cr"
	userAgent           = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/125.0.0.0 Safari/537.36"
	pageSize            = 50
)

var supportedHosts = map[string]struct{}{
	"kemono.cr":    {},
	"kemono.su":    {},
	"kemono.party": {},
	"coomer.st":    {},
	"coomer.su":    {},
	"coomer.party": {},
	"pawchive.pw":  {},
	"pawchive.st":  {},
}

// movedHosts maps a site's old domain to where it moved; the old one no
// longer serves files.
var movedHosts = map[string]string{
	"pawchive.st":  "pawchive.pw",
	"kemono.su":    "kemono.cr",
	"kemono.party": "kemono.cr",
	"coomer.su":    "coomer.st",
	"coomer.party": "coomer.st",
}

func init() { site.Register(&Kemono{}) }

type Kemono struct {
	HTTPClient       *http.Client
	BaseURL          string
	ThumbnailBaseURL string
}

func (k *Kemono) Name() string { return "kemono" }

func (k *Kemono) Match(rawURL string) bool {
	_, err := parseUserURL(rawURL)
	return err == nil
}

func (k *Kemono) Resolve(ctx context.Context, rawURL string, opts site.Options) (*site.Album, error) {
	userURL, err := parseUserURL(rawURL)
	if err != nil {
		return nil, fmt.Errorf("kemono: %w: %s", site.ErrNotFound, rawURL)
	}
	baseURL := k.baseURL(userURL)
	service, creatorID := userURL.service, userURL.creatorID

	profile, err := k.fetchProfile(ctx, baseURL, service, creatorID)
	if err != nil {
		return nil, err
	}

	album := &site.Album{
		ID:   service + "-" + creatorID,
		Name: albumName(service, creatorID, profile.Name),
		URL:  rawURL,
		Kind: site.KindCreator,
	}

	if userURL.postID != "" {
		post, err := k.fetchPost(ctx, baseURL, service, creatorID, userURL.postID)
		if err != nil {
			return nil, err
		}
		k.addPost(album, *post, userURL, opts.Thumbnails)
		if len(album.Files) == 0 {
			return nil, fmt.Errorf("kemono: %w: no downloadable files in post %s", site.ErrNotFound, userURL.postID)
		}
		return album, nil
	}

	stopped := false
	for offset := 0; ; offset += pageSize {
		if offset > 0 && agentFor(baseURL) == kit.Agent {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Second):
			}
		}
		posts, err := k.fetchPosts(ctx, baseURL, service, creatorID, offset)
		if err != nil {
			return nil, err
		}
		ids := make([]string, len(posts))
		for i, p := range posts {
			ids[i] = p.ID
		}
		if site.AllSeen(opts.Seen, ids) {
			stopped = true
			break
		}
		for _, post := range posts {
			k.addPost(album, post, userURL, opts.Thumbnails)
		}
		if len(posts) < pageSize {
			break
		}
	}

	album.StoppedEarly = stopped
	if len(album.Files) == 0 && !stopped {
		return nil, fmt.Errorf("kemono: %w: no downloadable files for %s/%s", site.ErrNotFound, service, creatorID)
	}

	return album, nil
}

func (k *Kemono) fetchProfile(ctx context.Context, baseURL, service, creatorID string) (*profileResponse, error) {
	var profile profileResponse
	if err := k.getJSON(ctx, baseURL, fmt.Sprintf("/api/v1/%s/user/%s/profile", service, creatorID), &profile); err != nil {
		return nil, err
	}
	if profile.ID == "" {
		return nil, fmt.Errorf("kemono: %w: %s/%s", site.ErrNotFound, service, creatorID)
	}
	return &profile, nil
}

func (k *Kemono) fetchPosts(ctx context.Context, baseURL, service, creatorID string, offset int) ([]postResponse, error) {
	var posts []postResponse
	apiPath := fmt.Sprintf("/api/v1/%s/user/%s/posts?o=%d", service, creatorID, offset)
	if err := k.getJSON(ctx, baseURL, apiPath, &posts); err != nil {
		return nil, err
	}
	return posts, nil
}

func (k *Kemono) fetchPost(ctx context.Context, baseURL, service, creatorID, postID string) (*postResponse, error) {
	// Pawchive answers the bare post, Kemono and Coomer wrap it.
	var out struct {
		postResponse
		Post *postResponse `json:"post"`
	}
	apiPath := fmt.Sprintf("/api/v1/%s/user/%s/post/%s", service, creatorID, postID)
	if err := k.getJSON(ctx, baseURL, apiPath, &out); err != nil {
		return nil, err
	}
	post := out.Post
	if post == nil {
		post = &out.postResponse
	}
	if post.ID == "" {
		return nil, fmt.Errorf("kemono: %w: no post in the answer for %s", site.ErrSiteChanged, postID)
	}
	return post, nil
}

func (k *Kemono) getJSON(ctx context.Context, baseURL, apiPath string, dest any) error {
	// The API answers JSON only to clients that ask for text/css.
	c := &kit.Client{
		Site:                 "kemono",
		HTTP:                 k.httpClient(),
		Header:               http.Header{"User-Agent": {agentFor(baseURL)}, "Accept": {"text/css"}, "Referer": {baseURL + "/"}},
		ForbiddenIsRateLimit: true,
	}
	return c.JSON(ctx, http.MethodGet, baseURL+apiPath, nil, dest)
}

func postMeta(post postResponse, userURL *userURL) *site.Post {
	meta := &site.Post{ID: post.ID, Title: post.Title}
	if post.ID != "" {
		meta.URL = postURL(userURL, post.ID)
	}
	if len(post.Published) >= len("2006-01-02T15:04:05") {
		if t, err := time.Parse("2006-01-02T15:04:05", post.Published[:len("2006-01-02T15:04:05")]); err == nil {
			meta.Date = t
		}
	}
	return meta
}

func (k *Kemono) addPost(album *site.Album, post postResponse, userURL *userURL, thumbs bool) {
	album.PostIDs = append(album.PostIDs, post.ID)
	meta := postMeta(post, userURL)
	if meta.URL != "" {
		album.PostLinks = append(album.PostLinks, meta.URL)
	}
	k.addPostFiles(album, post, meta, userURL, thumbs)
}

func (k *Kemono) addPostFiles(album *site.Album, post postResponse, meta *site.Post, userURL *userURL, thumbs bool) {
	seen := make(map[string]struct{})
	files := append([]kemonoFile(nil), post.Attachments...)
	if post.File.Path != "" || post.File.Name != "" {
		files = append(files, post.File)
	}

	for _, f := range files {
		if f.Path == "" {
			continue
		}
		if _, ok := seen[f.Path]; ok {
			continue
		}
		seen[f.Path] = struct{}{}

		name := f.Name
		if name == "" {
			name = path.Base(f.Path)
		}

		index := len(seen)
		id := post.ID + ":" + f.Path
		fileName := postFileName(post, index, name)
		link := k.dataURL(f.Path, name, userURL, thumbs)
		if thumbs {
			id += ":thumbnail"
			ext := path.Ext(fileName)
			fileName = strings.TrimSuffix(fileName, ext) + " (thumbnail)" + ext
		}

		album.Files = append(album.Files, site.File{
			ID:   id,
			Name: fileName,
			Size: -1,
			URL:  meta.URL,
			Post: meta,
			Ref:  link,
		})
	}
}

func (k *Kemono) DownloadRequest(_ context.Context, file site.File) (*site.DownloadRequest, error) {
	link := file.Ref
	if link == "" {
		return nil, fmt.Errorf("kemono: no download link for %s", file.ID)
	}
	baseURL := defaultBaseURL
	if u, err := url.Parse(file.URL); err == nil && u.Scheme != "" && u.Host != "" {
		baseURL = u.Scheme + "://" + u.Host
	}

	return &site.DownloadRequest{
		URL: link,
		Headers: http.Header{
			"User-Agent": {agentFor(baseURL)},
			"Referer":    {baseURL + "/"},
		},
	}, nil
}

// Pawchive asks for at most one request a second and five downloads at once.
func (k *Kemono) Limits() site.Limits {
	return site.Limits{Concurrency: 3, ResolveDelay: time.Second, DownloadDelay: time.Second}
}

// agentFor answers Pawchive, which turns away clients posing as a browser,
// with Spolia's own name; Kemono keeps the browser's.
func agentFor(baseURL string) string {
	if u, err := url.Parse(baseURL); err == nil && strings.HasSuffix(u.Hostname(), "pawchive.pw") {
		return kit.Agent
	}
	return userAgent
}

func (k *Kemono) httpClient() *http.Client {
	if k.HTTPClient != nil {
		return k.HTTPClient
	}
	return http.DefaultClient
}

func (k *Kemono) baseURL(userURL *userURL) string {
	if k.BaseURL != "" {
		return strings.TrimRight(k.BaseURL, "/")
	}
	if userURL != nil && userURL.origin != "" {
		return userURL.origin
	}
	return defaultBaseURL
}

func (k *Kemono) dataURL(filePath, name string, userURL *userURL, thumbs bool) string {
	filePath = "/" + strings.TrimLeft(filePath, "/")
	if thumbs {
		return k.thumbnailBaseURL(userURL) + "/thumbnail/data" + filePath
	}
	link := k.dataBaseURL(userURL) + "/data" + filePath
	if k.BaseURL == "" && userURL != nil && userURL.host == "pawchive.pw" && name != "" {
		link += "?f=" + url.QueryEscape(name)
	}
	return link
}

func (k *Kemono) dataBaseURL(userURL *userURL) string {
	if k.BaseURL != "" {
		return strings.TrimRight(k.BaseURL, "/")
	}
	if userURL != nil && userURL.host == "pawchive.pw" {
		return "https://file.pawchive.pw"
	}
	return k.baseURL(userURL)
}

func (k *Kemono) thumbnailBaseURL(userURL *userURL) string {
	if k.ThumbnailBaseURL != "" {
		return strings.TrimRight(k.ThumbnailBaseURL, "/")
	}
	if k.BaseURL != "" {
		return strings.TrimRight(k.BaseURL, "/")
	}
	if userURL != nil && userURL.host != "" {
		return "https://img." + userURL.host
	}
	return defaultThumbnailURL
}

func parseUserURL(rawURL string) (*userURL, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("invalid URL")
	}

	host := strings.ToLower(u.Hostname())
	if _, ok := supportedHosts[host]; !ok {
		return nil, fmt.Errorf("unsupported host")
	}

	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 3 || parts[0] == "" || parts[1] != "user" || parts[2] == "" {
		return nil, fmt.Errorf("invalid user URL")
	}

	postID := ""
	if len(parts) > 3 && parts[3] == "post" {
		// A longer path is a revision, whose files differ from the post's.
		if len(parts) != 5 {
			return nil, fmt.Errorf("invalid post URL")
		}
		postID = parts[4]
	}

	origin := u.Scheme + "://" + u.Host
	if moved, ok := movedHosts[host]; ok {
		host, origin = moved, "https://"+moved
	}
	return &userURL{
		service:   parts[0],
		creatorID: parts[2],
		postID:    postID,
		host:      host,
		origin:    origin,
	}, nil
}

func postURL(userURL *userURL, postID string) string {
	return userURL.origin + "/" + userURL.service + "/user/" + userURL.creatorID + "/post/" + postID
}

func albumName(service, creatorID, name string) string {
	if name == "" {
		name = creatorID
	}
	return "kemono-" + service + "-" + name
}

func postFileName(post postResponse, index int, name string) string {
	parts := []string{}
	if len(post.Published) >= len("2006-01-02") {
		parts = append(parts, post.Published[:len("2006-01-02")])
	}
	if post.Title != "" {
		parts = append(parts, post.Title)
	}
	if post.ID != "" {
		parts = append(parts, post.ID)
	}
	parts = append(parts, fmt.Sprintf("%02d", index), name)
	return strings.Join(parts, " - ")
}

type profileResponse struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Service string `json:"service"`
}

type postResponse struct {
	ID          string       `json:"id"`
	User        string       `json:"user"`
	Service     string       `json:"service"`
	Title       string       `json:"title"`
	Published   string       `json:"published"`
	File        kemonoFile   `json:"file"`
	Attachments []kemonoFile `json:"attachments"`
}

type kemonoFile struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type userURL struct {
	service   string
	creatorID string
	postID    string // set when the link is one post
	host      string
	origin    string
}
