// Package record writes and reads the source record Spolia keeps beside each
// downloaded file. The format is documented in docs/records.md.
package record

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/Anastylosis/Spolia/site"
)

// Version is the record format; Suffix ends a record's filename.
const (
	Version = 1
	Suffix  = ".spolia.json"
)

// Record is one file's source record.
type Record struct {
	Spolia  int       `json:"spolia"`
	Site    string    `json:"site"`
	Album   Album     `json:"album"`
	File    File      `json:"file"`
	Post    *Post     `json:"post,omitempty"`
	Fetched time.Time `json:"fetched"`
}

// Album is the album or creator page the file came from.
type Album struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	URL  string `json:"url,omitempty"`
	Kind string `json:"kind"`
}

// File describes the file as the site listed it.
type File struct {
	ID     string `json:"id,omitempty"`
	Name   string `json:"name"`
	Size   int64  `json:"size,omitempty"`
	URL    string `json:"url,omitempty"`
	Folder string `json:"folder,omitempty"`
}

// Post is the creator post the file belongs to.
type Post struct {
	ID    string `json:"id,omitempty"`
	Title string `json:"title,omitempty"`
	URL   string `json:"url,omitempty"`
	Text  string `json:"text,omitempty"`
	Date  string `json:"date,omitempty"`
}

// New builds the record for one file. File.Ref is deliberately left out.
func New(siteName string, album *site.Album, file site.File, fetched time.Time) Record {
	r := Record{
		Spolia:  Version,
		Site:    siteName,
		Album:   Album{ID: album.ID, Name: album.Name, URL: album.URL, Kind: album.Kind.String()},
		File:    File{ID: file.ID, Name: file.Name, URL: file.URL, Folder: file.Folder},
		Fetched: fetched.UTC().Truncate(time.Second),
	}
	if file.Size > 0 {
		r.File.Size = file.Size
	}
	if p := file.Post; p != nil {
		r.Post = &Post{ID: p.ID, Title: p.Title, URL: p.URL, Text: p.Text}
		if !p.Date.IsZero() {
			r.Post.Date = p.Date.UTC().Format(time.RFC3339)
		}
	}
	return r
}

// Path is the record's path for a downloaded file.
func Path(filePath string) string { return filePath + Suffix }

// Write stores r beside filePath, replacing any earlier record.
func Write(filePath string, r Record) error {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(filePath), ".spolia-record-*")
	if err != nil {
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), Path(filePath))
}

// Read loads the record beside filePath.
func Read(filePath string) (Record, error) {
	var r Record
	data, err := os.ReadFile(Path(filePath))
	if err != nil {
		return r, err
	}
	err = json.Unmarshal(data, &r)
	return r, err
}
