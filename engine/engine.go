package engine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/semaphore"
	"golang.org/x/time/rate"

	"github.com/Anastylosis/Spolia/layout"
	"github.com/Anastylosis/Spolia/record"
	"github.com/Anastylosis/Spolia/site"
)

// Engine downloads an album's files to disk, applying concurrency, rate
// limiting, and retry policy from its fields.
type Engine struct {
	OutputDir     string
	Concurrency   int
	ResolveDelay  time.Duration
	DownloadDelay time.Duration
	Retry         RetryPolicy
	Progress      ProgressReporter
	HTTPClient    *http.Client
	NoResume      bool
	// KeepExisting fails a file with ErrExists when a different file already
	// has its name, instead of replacing that file.
	KeepExisting bool
	// Layout places each file under OutputDir; the zero value uses the defaults.
	Layout layout.Layout
	// Records writes a source record beside each file (see package record).
	Records bool
	// Gate, when set, caps transfers across every engine sharing it.
	Gate *semaphore.Weighted
	// OnDone, when set, is called for every file that ends complete,
	// possibly from several goroutines at once.
	OnDone func(file site.File, path string, present bool)
}

// ErrExists is a file left alone because another is in its place (KeepExisting).
var ErrExists = errors.New("a different file with this name is already there")

// Result counts what Run did with an album's files.
type Result struct {
	Downloaded int
	Present    int // already complete on disk
	Failed     int
	Bytes      int64 // written by this run
	Failures   []FileFailure
	// RecordFailures are files that downloaded but whose source record
	// could not be written. The files themselves count as done.
	RecordFailures []FileFailure
}

// FileFailure is one file Run could not fetch.
type FileFailure struct {
	File site.File
	Path string
	Err  error
}

func (e *Engine) httpClient() *http.Client {
	if e.HTTPClient != nil {
		return e.HTTPClient
	}
	return http.DefaultClient
}

func (e *Engine) progress() ProgressReporter {
	if e.Progress != nil {
		return e.Progress
	}
	return NoopReporter{}
}

// Download fetches every file in album using s, writing them under
// e.OutputDir and reporting progress via e.Progress.
func (e *Engine) Download(ctx context.Context, s site.Site, album *site.Album) error {
	_, err := e.Run(ctx, s, album)
	return err
}

// Paths returns where each of album's files goes, in album order.
func (e *Engine) Paths(siteName string, album *site.Album) ([]string, error) {
	return e.paths(siteName, album)
}

// Run is Download that also reports what happened to each file.
func (e *Engine) Run(ctx context.Context, s site.Site, album *site.Album) (Result, error) {
	var res Result
	paths, err := e.paths(s.Name(), album)
	if err != nil {
		return res, err
	}
	if err := e.writePostLinks(commonDir(paths, e.OutputDir), album.PostLinks); err != nil {
		return res, fmt.Errorf("write post links: %w", err)
	}

	concurrency := e.Concurrency
	if concurrency <= 0 {
		concurrency = s.Limits().Concurrency
	}
	if concurrency <= 0 {
		concurrency = 1
	}

	var limiter *rate.Limiter
	delay := e.DownloadDelay
	if delay <= 0 {
		delay = s.Limits().DownloadDelay
	}
	if delay > 0 {
		limiter = rate.NewLimiter(rate.Every(delay), 1)
	}

	var g errgroup.Group
	g.SetLimit(concurrency)

	var mu sync.Mutex
	for i := range album.Files {
		file := album.Files[i]
		dest := paths[i]

		g.Go(func() error {
			if ctx.Err() != nil {
				return nil
			}
			if limiter != nil {
				if err := limiter.Wait(ctx); err != nil {
					return nil
				}
			}
			if e.Gate != nil {
				if err := e.Gate.Acquire(ctx, 1); err != nil {
					return nil
				}
				defer e.Gate.Release(1)
			}
			present, n, err := e.fetch(ctx, s, file, dest)
			var recErr error
			if err == nil && e.Records {
				recErr = e.writeRecord(s.Name(), album, album.Files[i], dest)
			}
			mu.Lock()
			defer mu.Unlock()
			if recErr != nil {
				res.RecordFailures = append(res.RecordFailures, FileFailure{File: file, Path: dest, Err: recErr})
				log.Printf("record failed: %s: %v", file.Name, recErr)
			}
			res.Bytes += n
			switch {
			case err != nil && errors.Is(err, context.Canceled):
			case err != nil:
				res.Failed++
				res.Failures = append(res.Failures, FileFailure{File: file, Path: dest, Err: err})
				log.Printf("file failed: %s: %v", file.Name, err)
			case present:
				res.Present++
			default:
				res.Downloaded++
			}
			if err == nil && e.OnDone != nil {
				e.OnDone(file, dest, present)
			}
			return nil
		})
	}

	_ = g.Wait()
	e.progress().OnAlbumComplete(*album, res.Downloaded+res.Present, res.Failed)

	if ctx.Err() != nil {
		return res, ctx.Err()
	}
	if res.Failed > 0 {
		return res, fmt.Errorf("%d of %d files failed to download", res.Failed, len(album.Files))
	}
	return res, nil
}

// fetch is downloadFile with a panic turned into that file's failure.
func (e *Engine) fetch(ctx context.Context, s site.Site, file site.File, dest string) (present bool, n int64, err error) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("panic: %s: %v\n%s", file.Name, p, debug.Stack())
			err = fmt.Errorf("unexpected failure in the %s handler: %v", s.Name(), p)
			e.progress().OnFileComplete(file, err)
		}
	}()
	return e.downloadFile(ctx, s, file, dest)
}

// paths returns each file's destination, making names unique within the album.
func (e *Engine) paths(siteName string, album *site.Album) ([]string, error) {
	paths := make([]string, len(album.Files))
	taken := make(map[string]bool, len(album.Files))
	// used covers the names Spolia writes beside a file, too.
	used := func(p string) bool {
		p = strings.ToLower(p)
		for _, suffix := range []string{"", partSuffix, ownPartSuffix, record.Suffix} {
			if taken[p+suffix] || suffix != "" && taken[strings.TrimSuffix(p, suffix)] && strings.HasSuffix(p, suffix) {
				return true
			}
		}
		return len(album.PostLinks) > 0 && filepath.Base(p) == postLinksName
	}
	for i, f := range album.Files {
		rel, err := e.Layout.Path(siteName, album, f)
		if err != nil {
			return nil, err
		}
		p := filepath.Join(e.OutputDir, rel)
		ext := filepath.Ext(p)
		for n := 2; used(p); n++ {
			p = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(filepath.Join(e.OutputDir, rel), ext), n, ext)
		}
		taken[strings.ToLower(p)] = true
		paths[i] = p
	}
	return paths, nil
}

func (e *Engine) writeRecord(siteName string, album *site.Album, file site.File, dest string) error {
	if _, err := os.Lstat(record.Path(dest)); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("write source record: %w", err)
	}
	if err := record.Write(dest, record.New(siteName, album, file, time.Now())); err != nil {
		return fmt.Errorf("write source record: %w", err)
	}
	return nil
}

// commonDir is the deepest directory holding every path, never above root.
func commonDir(paths []string, root string) string {
	if len(paths) == 0 {
		return root
	}
	dir := filepath.Dir(paths[0])
	for _, p := range paths[1:] {
		for !strings.HasPrefix(filepath.Dir(p)+string(filepath.Separator), dir+string(filepath.Separator)) && len(dir) > len(root) {
			dir = filepath.Dir(dir)
		}
	}
	return dir
}

const postLinksName = "post-links.txt"

// writePostLinks adds links to post-links.txt, keeping what is already there:
// a run that stops listing early knows only the newest posts.
func (e *Engine) writePostLinks(dir string, links []string) error {
	if len(links) == 0 {
		return nil
	}
	if err := e.mkdir(dir); err != nil {
		return err
	}
	path := filepath.Join(dir, postLinksName)
	mode := fs.FileMode(0o644)
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			if e.KeepExisting {
				return fmt.Errorf("%s: %w", postLinksName, ErrExists)
			}
			if path, err = filepath.EvalSymlinks(path); err != nil {
				return err
			}
			if info, err = os.Stat(path); err != nil {
				return err
			}
		}
		mode = info.Mode().Perm()
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	have := map[string]bool{}
	for _, l := range strings.Split(string(data), "\n") {
		have[strings.TrimSpace(l)] = true
	}
	var fresh []string
	for _, l := range links {
		if !have[l] {
			have[l] = true
			fresh = append(fresh, l)
		}
	}
	if len(fresh) == 0 {
		return nil
	}
	return replaceFile(path, append([]byte(strings.Join(fresh, "\n")+"\n"), data...), mode)
}

// replaceFile writes beside path and renames, so that a full disk or a stop
// leaves the old file.
func replaceFile(path string, data []byte, mode fs.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".spolia-links-*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	err = errors.Join(err, tmp.Chmod(mode), tmp.Close())
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}
