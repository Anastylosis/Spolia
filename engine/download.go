package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/Anastylosis/Spolia/site"
)

// downloadFile reports whether the file was already complete and how many
// bytes this call wrote.
func (e *Engine) downloadFile(ctx context.Context, s site.Site, file site.File, destPath string) (bool, int64, error) {
	if err := e.mkdir(filepath.Dir(destPath)); err != nil {
		return false, 0, fmt.Errorf("create output directory: %w", err)
	}

	if size, ok := Complete(destPath, file); ok {
		log.Printf("skip complete: %s (%d bytes)", destPath, size)
		e.progress().OnFileStart(file)
		e.progress().OnFileProgress(file, size, file.Size)
		if p, ok := e.progress().(PresentReporter); ok {
			p.OnFilePresent(file)
		}
		e.progress().OnFileComplete(file, nil)
		return true, 0, nil
	}
	partPath := e.partPath(destPath)
	if e.KeepExisting {
		err := keep(destPath, partPath)
		if err != nil {
			e.progress().OnFileStart(file)
			e.progress().OnFileComplete(file, err)
			return false, 0, err
		}
	}
	var before int64
	if info, err := os.Stat(partPath); err == nil && !e.NoResume {
		before = info.Size()
	}

	e.progress().OnFileStart(file)
	log.Printf("download start: %s -> %s", file.ID, destPath)

	err := e.Retry.Do(ctx, func() error {
		return e.doDownload(ctx, s, file, destPath, partPath)
	})
	if err != nil {
		log.Printf("download failed: %s: %v", file.Name, err)
	} else {
		log.Printf("download complete: %s", file.Name)
	}

	e.progress().OnFileComplete(file, err)
	if err != nil {
		return false, 0, err
	}
	var n int64
	if info, statErr := os.Stat(destPath); statErr == nil {
		n = max(info.Size()-before, 0)
	}
	return false, n, nil
}

// Complete reports whether dest already holds the file, and its size. Without
// a size from the site, any file of that name counts.
func Complete(dest string, file site.File) (int64, bool) {
	info, err := os.Stat(dest)
	if err != nil || info.IsDir() || file.Size > 0 && info.Size() != file.Size {
		return 0, false
	}
	return info.Size(), true
}

// Found is what a download with KeepExisting would meet at a file's place.
type Found struct {
	Complete bool
	Taken    bool  // something else is there, so the file would fail
	Started  int64 // bytes an unfinished download left, which are not fetched again
}

// Look finds out without changing anything.
func Look(dest string, file site.File) Found {
	if _, ok := Complete(dest, file); ok {
		return Found{Complete: true}
	}
	part := dest + ownPartSuffix
	if keep(dest, part) != nil {
		return Found{Taken: true}
	}
	if info, err := os.Lstat(part); err == nil {
		return Found{Started: info.Size()}
	}
	return Found{}
}

const (
	partSuffix = ".part"
	// ownPartSuffix is used with KeepExisting, where a .part file could be
	// somebody else's.
	ownPartSuffix = ".spolia-part"
)

// partPath is where the file is written until it is complete. A run without
// KeepExisting goes on with what one with it left.
func (e *Engine) partPath(dest string) string {
	own := dest + ownPartSuffix
	if e.KeepExisting {
		return own
	}
	if info, err := os.Lstat(own); err == nil && info.Mode().IsRegular() {
		return own
	}
	return dest + partSuffix
}

// keep refuses to write where something else is. Lstat, so that a link counts
// as itself and one to nowhere counts too.
func keep(dest, part string) error {
	if _, err := os.Lstat(dest); !errors.Is(err, fs.ErrNotExist) {
		return cmp.Or(err, ErrExists)
	}
	info, err := os.Lstat(part)
	if err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("%s: %w", filepath.Base(part), ErrExists)
	}
	return nil
}

// mkdir makes a folder. With KeepExisting not the output folder itself: when
// that is gone, its disk is, and the files would land in its mount point.
func (e *Engine) mkdir(dir string) error {
	if e.KeepExisting {
		if _, err := os.Stat(e.OutputDir); err != nil {
			return fmt.Errorf("the download folder is gone: %w", err)
		}
	}
	return os.MkdirAll(dir, 0o755)
}

func (e *Engine) doDownload(ctx context.Context, s site.Site, file site.File, destPath, partPath string) error {
	dlReq, err := s.DownloadRequest(ctx, file)
	if err != nil {
		return err
	}
	log.Printf("download request: %s -> %s", file.Name, dlReq.URL)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlReq.URL, nil)
	if err != nil {
		return err
	}
	for k, v := range dlReq.Headers {
		req.Header[k] = v
	}
	for _, c := range dlReq.Cookies {
		req.AddCookie(c)
	}

	var offset int64
	if !e.NoResume {
		if info, err := os.Stat(partPath); err == nil && info.Size() > 0 {
			offset = info.Size()
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
			log.Printf("resume: %s from byte %d", file.Name, offset)
		}
	}

	resp, err := e.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	log.Printf("download response: %s: %d %s", file.Name, resp.StatusCode, resp.Status)

	switch resp.StatusCode {
	case http.StatusOK:
		offset = 0
	case http.StatusPartialContent:
		// resume successful, offset stays
	case http.StatusRequestedRangeNotSatisfiable:
		if err := os.Remove(partPath); err != nil && !os.IsNotExist(err) {
			return err
		}
		return errRangeReset
	case http.StatusTooManyRequests:
		return fmt.Errorf("%s: %w", req.URL.Host, site.ErrRateLimited)
	case http.StatusNotFound:
		return fmt.Errorf("%s: %w", req.URL.Host, site.ErrNotFound)
	default:
		if resp.StatusCode >= 400 {
			return &HTTPError{StatusCode: resp.StatusCode, Host: req.URL.Host}
		}
	}

	if isWebPage(resp.Header.Get("Content-Type")) && !mayBeWebPage(file.Name) {
		return fmt.Errorf("%s: sent a web page instead of the file", req.URL.Host)
	}

	flag := os.O_WRONLY | os.O_CREATE
	if offset > 0 {
		flag |= os.O_APPEND
	} else {
		flag |= os.O_TRUNC
	}

	f, err := os.OpenFile(partPath, flag, 0o644)
	if err != nil {
		return err
	}
	closed := false
	defer func() {
		if !closed {
			_ = f.Close()
		}
	}()

	written, err := e.copyWithProgress(f, resp.Body, file, offset)
	if err != nil {
		return err
	}

	if file.Size > 0 && offset+written != file.Size {
		return fmt.Errorf("size mismatch: expected %d, got %d", file.Size, offset+written)
	}

	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	closed = true

	if e.KeepExisting {
		return renameNew(partPath, destPath)
	}
	return os.Rename(partPath, destPath)
}

// renameNew renames without replacing a file that appeared meanwhile. A hard
// link does that in one step; where there are none, a check has to do.
func renameNew(from, to string) error {
	err := os.Link(from, to)
	if err == nil {
		return os.Remove(from)
	}
	if _, statErr := os.Lstat(to); statErr == nil || errors.Is(err, fs.ErrExist) {
		return ErrExists
	}
	return os.Rename(from, to)
}

func (e *Engine) copyWithProgress(dst io.Writer, src io.Reader, file site.File, offset int64) (int64, error) {
	buf := make([]byte, 32*1024)
	var written int64
	for {
		nr, readErr := src.Read(buf)
		if nr > 0 {
			nw, writeErr := dst.Write(buf[:nr])
			if writeErr != nil {
				return written, writeErr
			}
			written += int64(nw)
			e.progress().OnFileProgress(file, offset+written, file.Size)
		}
		if readErr != nil {
			if readErr == io.EOF {
				return written, nil
			}
			return written, readErr
		}
	}
}

func isWebPage(contentType string) bool {
	t, _, _ := mime.ParseMediaType(contentType)
	return t == "text/html" || t == "application/xhtml+xml"
}

// mayBeWebPage reports names a server may rightly send as HTML.
func mayBeWebPage(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".html", ".htm", ".xhtml", ".php", ".txt", "":
		return true
	}
	return false
}
