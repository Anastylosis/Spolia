package engine

import (
	"context"
	"fmt"
	"io"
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
	partPath := destPath + ".part"
	if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
		return false, 0, fmt.Errorf("create output directory: %w", err)
	}

	if info, err := os.Stat(destPath); err == nil {
		if file.Size <= 0 || info.Size() == file.Size {
			log.Printf("skip complete: %s (%d bytes)", destPath, info.Size())
			e.progress().OnFileStart(file)
			e.progress().OnFileProgress(file, info.Size(), file.Size)
			e.progress().OnFileComplete(file, nil)
			return true, 0, nil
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

	return os.Rename(partPath, destPath)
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
