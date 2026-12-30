// Package state remembers what Spolia has fetched, across runs, so --new can
// skip it even after the files have moved, and creator links can stop paging
// once they reach posts fetched before. docs/state.md describes it.
package state

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver

	"github.com/Anastylosis/Spolia/site"
)

const schemaVersion = 2

const schema = `
CREATE TABLE IF NOT EXISTS fetched (
	site     TEXT NOT NULL,
	file_id  TEXT NOT NULL,
	link     TEXT NOT NULL,
	album_id TEXT NOT NULL,
	post_id  TEXT NOT NULL,
	path     TEXT NOT NULL,
	size     INTEGER NOT NULL,
	status   TEXT NOT NULL,
	at       TEXT NOT NULL,
	PRIMARY KEY (site, file_id)
);
CREATE INDEX IF NOT EXISTS fetched_post ON fetched (site, post_id);
CREATE TABLE IF NOT EXISTS posts (
	site    TEXT NOT NULL,
	url     TEXT NOT NULL,
	post_id TEXT NOT NULL,
	PRIMARY KEY (site, url, post_id)
);
CREATE TABLE IF NOT EXISTS follows (
	url   TEXT NOT NULL PRIMARY KEY,
	line  TEXT NOT NULL,
	added TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS unfollowed (
	url     TEXT NOT NULL PRIMARY KEY,
	line    TEXT NOT NULL,
	added   TEXT NOT NULL,
	removed TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS dead (
	site  TEXT NOT NULL,
	url   TEXT NOT NULL,
	since TEXT NOT NULL,
	runs  INTEGER NOT NULL,
	PRIMARY KEY (site, url)
);
CREATE TABLE IF NOT EXISTS links (
	site      TEXT NOT NULL,
	url       TEXT NOT NULL,
	filters   TEXT NOT NULL,
	in_flight INTEGER NOT NULL,
	last_done TEXT NOT NULL,
	PRIMARY KEY (site, url)
);
`

// Statuses for a fetched file.
const (
	Downloaded = "downloaded"
	Present    = "present" // already complete on disk
	Owned      = "owned"   // --missing found it in the library
)

type DB struct {
	db       *sql.DB
	readOnly bool
}

var uriEscaper = strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23")

// Open opens or creates the state file.
func Open(path string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	// The follow list can hold album passwords, so a new file is the person's
	// alone; sqlite gives its other files the same permissions.
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL, 0o600); err == nil {
		_ = f.Close()
	}
	db, err := sql.Open("sqlite", "file:"+uriEscaper.Replace(path)+"?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := checkVersion(db, path); err != nil {
		_ = db.Close()
		return nil, err
	}
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("state %s: %w", path, err)
	}
	if _, err := db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion)); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &DB{db: db}, nil
}

func checkVersion(db *sql.DB, path string) error {
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return fmt.Errorf("state %s: %w", path, err)
	}
	if v > schemaVersion {
		return fmt.Errorf("state %s was written by a newer Spolia (schema %d)", path, v)
	}
	return nil
}

// OpenReadOnly opens the state for a dry run. A missing file is an empty
// state, and nothing is created or changed. Not mode=ro: that leaves -wal and
// -shm files behind.
func OpenReadOnly(path string) (*DB, error) {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return &DB{readOnly: true}, nil
	}
	db, err := sql.Open("sqlite", "file:"+uriEscaper.Replace(path)+"?mode=rw&_pragma=busy_timeout(10000)&_pragma=query_only(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := checkVersion(db, path); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &DB{db: db, readOnly: true}, nil
}

func (d *DB) Close() error {
	if d == nil || d.db == nil {
		return nil
	}
	return d.db.Close()
}

// Fetched reports whether a file was fetched (or found owned) before.
func (d *DB) Fetched(siteName, fileID string) bool {
	return d.exists(`SELECT 1 FROM fetched WHERE site = ? AND file_id = ?`, siteName, fileID)
}

// PostSeen reports whether a finished run of the link listed the post. With
// the same filters, everything such a run wanted from the post was fetched.
func (d *DB) PostSeen(siteName, url, postID string) bool {
	if postID == "" {
		return false
	}
	return d.exists(`SELECT 1 FROM posts WHERE site = ? AND url = ? AND post_id = ?`, siteName, url, postID)
}

func (d *DB) exists(q string, args ...any) bool {
	if d == nil || d.db == nil {
		return false
	}
	var one int
	return d.db.QueryRow(q, args...).Scan(&one) == nil
}

// Record notes one file as fetched.
func (d *DB) Record(link string, siteName string, album *site.Album, f site.File, path, status string) error {
	if d == nil || d.db == nil || d.readOnly {
		return nil
	}
	postID := ""
	if f.Post != nil {
		postID = f.Post.ID
	}
	_, err := d.db.Exec(`INSERT INTO fetched (site, file_id, link, album_id, post_id, path, size, status, at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (site, file_id) DO UPDATE SET link = excluded.link, album_id = excluded.album_id,
			post_id = excluded.post_id, path = excluded.path, size = excluded.size,
			status = excluded.status, at = excluded.at`,
		siteName, f.ID, link, album.ID, postID, path, max(f.Size, 0), status, now())
	return err
}

// CleanSince reports whether the link's last run finished with every file
// fetched and the same filters, which is what makes stopping early safe.
func (d *DB) CleanSince(siteName, url, filters string) bool {
	return d.exists(`SELECT 1 FROM links WHERE site = ? AND url = ? AND filters = ? AND in_flight = 0 AND last_done != ''`, siteName, url, filters)
}

// Begin marks a link as running. Until Finish, its next run walks the whole
// listing.
func (d *DB) Begin(siteName, url, filters string) error {
	if d == nil || d.db == nil || d.readOnly {
		return nil
	}
	_, err := d.db.Exec(`INSERT INTO links (site, url, filters, in_flight, last_done) VALUES (?, ?, ?, 1, '')
		ON CONFLICT (site, url) DO UPDATE SET filters = excluded.filters, in_flight = 1`, siteName, url, filters)
	return err
}

// Finish marks a link's run as complete, with the posts it listed.
func (d *DB) Finish(siteName, url string, postIDs []string) error {
	if d == nil || d.db == nil || d.readOnly {
		return nil
	}
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, id := range postIDs {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO posts (site, url, post_id) VALUES (?, ?, ?)`, siteName, url, id); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE links SET in_flight = 0, last_done = ? WHERE site = ? AND url = ?`, now(), siteName, url); err != nil {
		return err
	}
	return tx.Commit()
}

// LinkNotFound counts one more run in which the link was not found, and
// returns how many in a row that makes and since when.
func (d *DB) LinkNotFound(siteName, url string) (int, time.Time, error) {
	if d == nil || d.db == nil {
		return 0, time.Time{}, nil
	}
	if !d.readOnly {
		if _, err := d.db.Exec(`INSERT INTO dead (site, url, since, runs) VALUES (?, ?, ?, 1)
			ON CONFLICT (site, url) DO UPDATE SET runs = runs + 1`, siteName, url, now()); err != nil {
			return 0, time.Time{}, err
		}
	}
	var runs int
	var since string
	err := d.db.QueryRow(`SELECT runs, since FROM dead WHERE site = ? AND url = ?`, siteName, url).Scan(&runs, &since)
	if errors.Is(err, sql.ErrNoRows) {
		return 1, time.Now().UTC(), nil
	}
	if err != nil {
		return 0, time.Time{}, err
	}
	t, _ := time.Parse(time.RFC3339, since)
	if d.readOnly {
		runs++
	}
	return runs, t, nil
}

// LinkFound forgets that a link was ever not found.
func (d *DB) LinkFound(siteName, url string) error {
	if d == nil || d.db == nil || d.readOnly {
		return nil
	}
	_, err := d.db.Exec(`DELETE FROM dead WHERE site = ? AND url = ?`, siteName, url)
	return err
}

// Followed is one link on the follow list.
type Followed struct {
	URL   string
	Line  string // the link as a links-file line, options included
	Added time.Time
	// Last run of the link, if any: when it finished cleanly, and how many
	// runs in a row it has not been found.
	LastDone     time.Time
	NotFoundRuns int
}

var errNoList = errors.New("the follow list needs the state")

// Follow adds a link, or replaces its options.
func (d *DB) Follow(url, line string) error {
	return d.change(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM unfollowed WHERE url = ?`, url); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO follows (url, line, added) VALUES (?, ?, ?)
			ON CONFLICT (url) DO UPDATE SET line = excluded.line`, url, line, now())
		return err
	})
}

// Unfollow removes a link and reports whether it was followed. Nothing is kept
// of it, nor of an earlier SetAside.
func (d *DB) Unfollow(url string) (bool, error) {
	found := false
	err := d.change(func(tx *sql.Tx) error {
		for _, q := range []string{`DELETE FROM follows WHERE url = ?`, `DELETE FROM unfollowed WHERE url = ?`} {
			r, err := tx.Exec(q, url)
			if err != nil {
				return err
			}
			n, _ := r.RowsAffected()
			found = found || n > 0
		}
		return nil
	})
	return found && err == nil, err
}

// ErrChanged means that the list is no longer as the caller saw it. Nothing
// was done.
var ErrChanged = errors.New("the follow list has changed")

// Aside is a link that was taken off the list and can be put back.
type Aside struct {
	Followed
	Removed time.Time
}

// FollowNew adds a link that is neither followed nor set aside.
func (d *DB) FollowNew(url string) error {
	return d.change(func(tx *sql.Tx) error {
		return one(tx.Exec(`INSERT INTO follows (url, line, added) SELECT ?1, ?1, ?2
			WHERE NOT EXISTS (SELECT 1 FROM follows WHERE url = ?1) AND NOT EXISTS (SELECT 1 FROM unfollowed WHERE url = ?1)`, url, now()))
	})
}

// SetAside unfollows a link that is still as the caller saw it, and keeps it
// for PutBack.
func (d *DB) SetAside(f Followed) error {
	return d.change(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT OR REPLACE INTO unfollowed (url, line, added, removed)
			SELECT url, line, added, ? FROM follows WHERE url = ?`, now(), f.URL); err != nil {
			return err
		}
		return one(tx.Exec(`DELETE FROM follows WHERE url = ? AND line = ? AND added = ?`, f.URL, f.Line, stamp(f.Added)))
	})
}

// PutBack follows a link again as it was before SetAside.
func (d *DB) PutBack(a Aside) error {
	return d.change(func(tx *sql.Tx) error {
		if err := one(tx.Exec(`INSERT INTO follows (url, line, added) SELECT url, line, added FROM unfollowed
			WHERE url = ? AND line = ? AND added = ? AND url NOT IN (SELECT url FROM follows)`, a.URL, a.Line, stamp(a.Added))); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM unfollowed WHERE url = ?`, a.URL)
		return err
	})
}

// change makes all of f's changes or none.
func (d *DB) change(f func(*sql.Tx) error) error {
	if d == nil || d.db == nil || d.readOnly {
		return errNoList
	}
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// one is ErrChanged unless a statement changed a row.
func one(r sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := r.RowsAffected(); err != nil || n != 1 {
		return errors.Join(err, ErrChanged)
	}
	return nil
}

// SetAsides lists what PutBack can bring back, the latest first.
func (d *DB) SetAsides() ([]Aside, error) {
	// A state that only an older Spolia wrote to has no such table yet.
	if d == nil || d.db == nil || !d.exists(`SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'unfollowed'`) {
		return nil, nil
	}
	rows, err := d.db.Query(`SELECT url, line, added, removed FROM unfollowed ORDER BY removed DESC, url`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Aside
	for rows.Next() {
		var a Aside
		var added, removed string
		if err := rows.Scan(&a.URL, &a.Line, &added, &removed); err != nil {
			return nil, err
		}
		a.Added, _ = time.Parse(time.RFC3339, added)
		a.Removed, _ = time.Parse(time.RFC3339, removed)
		out = append(out, a)
	}
	return out, rows.Err()
}

// Follows lists the follow list in the order links were added.
func (d *DB) Follows() ([]Followed, error) {
	if d == nil || d.db == nil {
		return nil, nil
	}
	rows, err := d.db.Query(`SELECT f.url, f.line, f.added,
			COALESCE(MAX(l.last_done), ''), COALESCE(MAX(x.runs), 0)
		FROM follows f
		LEFT JOIN links l ON l.url = f.url
		LEFT JOIN dead x ON x.url = f.url
		GROUP BY f.url ORDER BY f.added, f.url`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Followed
	for rows.Next() {
		var f Followed
		var added, done string
		if err := rows.Scan(&f.URL, &f.Line, &added, &done, &f.NotFoundRuns); err != nil {
			return nil, err
		}
		f.Added, _ = time.Parse(time.RFC3339, added)
		f.LastDone, _ = time.Parse(time.RFC3339, done)
		out = append(out, f)
	}
	return out, rows.Err()
}

func now() string { return stamp(time.Now()) }

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }
