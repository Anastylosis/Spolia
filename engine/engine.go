package engine

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"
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
	// Layout places each file under OutputDir; the zero value uses the defaults.
	Layout layout.Layout
	// Records writes a source record beside each file (see package record).
	Records bool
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
	paths, err := e.paths(s.Name(), album)
	if err != nil {
		return err
	}
	if err := writePostLinks(commonDir(paths, e.OutputDir), album.PostLinks); err != nil {
		return fmt.Errorf("write post links: %w", err)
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

	var succeeded, failed atomic.Int32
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
			err := e.downloadFile(ctx, s, file, dest)
			if err == nil && e.Records {
				err = e.writeRecord(s.Name(), album, album.Files[i], dest)
			}
			if err != nil {
				if !errors.Is(err, context.Canceled) {
					failed.Add(1)
					log.Printf("file failed: %s: %v", file.Name, err)
				}
				return nil
			}
			succeeded.Add(1)
			return nil
		})
	}

	_ = g.Wait()
	e.progress().OnAlbumComplete(*album, int(succeeded.Load()), int(failed.Load()))

	if ctx.Err() != nil {
		return ctx.Err()
	}
	if failed.Load() > 0 {
		return fmt.Errorf("%d of %d files failed to download", failed.Load(), len(album.Files))
	}
	return nil
}

// paths returns each file's destination, making names unique within the album.
func (e *Engine) paths(siteName string, album *site.Album) ([]string, error) {
	paths := make([]string, len(album.Files))
	taken := make(map[string]bool, len(album.Files))
	for i, f := range album.Files {
		rel, err := e.Layout.Path(siteName, album, f)
		if err != nil {
			return nil, err
		}
		p := filepath.Join(e.OutputDir, rel)
		ext := filepath.Ext(p)
		for n := 2; taken[strings.ToLower(p)]; n++ {
			p = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(filepath.Join(e.OutputDir, rel), ext), n, ext)
		}
		taken[strings.ToLower(p)] = true
		paths[i] = p
	}
	return paths, nil
}

func (e *Engine) writeRecord(siteName string, album *site.Album, file site.File, dest string) error {
	if _, err := os.Stat(record.Path(dest)); err == nil {
		return nil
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

func writePostLinks(dir string, links []string) error {
	if len(links) == 0 {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "post-links.txt"), []byte(strings.Join(links, "\n")+"\n"), 0o644)
}
