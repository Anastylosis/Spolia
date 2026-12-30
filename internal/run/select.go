package run

import (
	"path"
	"strings"
	"time"

	"github.com/Anastylosis/Spolia/site"
)

// Select narrows the files of every link. The zero value keeps everything.
type Select struct {
	Since, Until time.Time // post dates; files without one are kept
	Types        map[string]bool
}

var (
	videoExts = map[string]bool{".mp4": true, ".mkv": true, ".wmv": true, ".mov": true, ".avi": true, ".m4v": true, ".mpg": true, ".mpeg": true, ".webm": true, ".flv": true, ".ts": true}
	imageExts = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".avif": true, ".heic": true, ".bmp": true, ".tif": true, ".tiff": true}
)

// TypeOf sorts a filename into video, image or other.
func TypeOf(name string) string {
	ext := strings.ToLower(path.Ext(name))
	switch {
	case videoExts[ext]:
		return "video"
	case imageExts[ext]:
		return "image"
	default:
		return "other"
	}
}

func (s Select) Keep(f site.File) bool { return s.why(f) == "" }

// why is the reason to leave a file out, or "".
func (s Select) why(f site.File) string {
	if len(s.Types) > 0 && !s.Types[TypeOf(f.Name)] {
		return OtherType
	}
	if f.Post == nil || f.Post.Date.IsZero() {
		return ""
	}
	d := f.Post.Date
	if !s.Since.IsZero() && d.Before(s.Since) || !s.Until.IsZero() && !d.Before(s.Until) {
		return OutsideDates
	}
	return ""
}
