// Package store keeps the index of past sessions.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	_ "modernc.org/sqlite" // the driver, written in Go

	"github.com/BarthelemyRenucci/switch-yard/internal/session"
	"github.com/BarthelemyRenucci/switch-yard/internal/transcript"
)

// migrations bring the database from one version to the next. They must keep
// the content of all tables but search. kept holds what the user did and the
// summaries, and sessions may be all that remains of transcripts that Claude
// Code has deleted. Do not change a migration that was released: add another.
var migrations = []string{`
CREATE TABLE kept (
	session_id  TEXT PRIMARY KEY,
	archived_at INTEGER -- Unix seconds, or NULL
);
CREATE TABLE sessions (
	num       INTEGER PRIMARY KEY, -- also the rowid in search
	id        TEXT NOT NULL UNIQUE,
	path      TEXT NOT NULL,
	inode     INTEGER NOT NULL,
	read      INTEGER NOT NULL,
	parser    INTEGER NOT NULL,
	revision  INTEGER NOT NULL,
	active_at INTEGER NOT NULL, -- Unix seconds
	listed    INTEGER NOT NULL, -- whether the user may look for it
	repo      TEXT NOT NULL,
	facts     TEXT NOT NULL     -- transcript.Facts, in JSON
);
CREATE INDEX sessions_active ON sessions (active_at);
CREATE VIRTUAL TABLE search USING fts5(
	title, prompts, repo, branch, prs,
	tokenize = "unicode61 remove_diacritics 2", prefix = '2 3'
);
`, `
ALTER TABLE kept ADD COLUMN summary TEXT;
ALTER TABLE kept ADD COLUMN keywords TEXT;      -- one per line
ALTER TABLE kept ADD COLUMN summary_of INTEGER; -- sessions.active_at at that time
ALTER TABLE kept ADD COLUMN failure_of INTEGER; -- likewise, for the last failure
ALTER TABLE kept ADD COLUMN failed_at INTEGER;  -- Unix seconds
ALTER TABLE kept ADD COLUMN failures INTEGER NOT NULL DEFAULT 0; -- by weight, for failure_of
CREATE TABLE pauses (account TEXT PRIMARY KEY, until INTEGER NOT NULL); -- of automatic summaries, in Unix seconds
CREATE TABLE settings (name TEXT PRIMARY KEY, value INTEGER NOT NULL);
CREATE VIRTUAL TABLE search2 USING fts5(
	title, prompts, repo, branch, prs, summary, keywords,
	tokenize = "unicode61 remove_diacritics 2", prefix = '2 3'
);
INSERT INTO search2 (rowid, title, prompts, repo, branch, prs) SELECT rowid, title, prompts, repo, branch, prs FROM search;
DROP TABLE search;
ALTER TABLE search2 RENAME TO search;
`}

// State tells which part of a transcript is indexed.
type State struct {
	Path     string
	Inode    uint64
	Read     int64 // bytes already indexed
	Parser   int   // transcript.Version that read them
	Revision int   // as last read from the index, 0 for a new session
}

// Session is one indexed session.
type Session struct {
	ID string
	State
	Repo     string
	Facts    transcript.Facts
	Archived bool   // set by Archive only
	Summary  string // set by SetSummary only, like Keywords; may describe an earlier state
	Keywords []string
}

// Store is an open index.
type Store struct{ db *sql.DB }

// Open opens the index at path, and creates it if needed. It holds excerpts of
// sessions, so only the user can read it. An index that cannot be written can
// still be searched.
func Open(ctx context.Context, path string) (*Store, error) {
	fail := func(err error) (*Store, error) { return nil, fmt.Errorf("open index %s: %w", path, err) }
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fail(err)
	}
	mode, err := prepare(path)
	if err != nil {
		return fail(err)
	}

	// No WAL: switching to it fails when several sy create the index together.
	// Transactions take the write lock at once: two of them that read, then
	// write, would otherwise fail instead of waiting for each other.
	dsn := url.URL{Scheme: "file", Path: path, RawQuery: url.Values{
		"mode": {mode}, "_pragma": {"busy_timeout(10000)"}, "_txlock": {"immediate"}}.Encode()}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return fail(err)
	}
	s := &Store{db}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		if m := err.Error(); strings.Contains(m, "not a database") || strings.Contains(m, "malformed") {
			err = fmt.Errorf("%w; it is damaged, and deleting it also loses the archive and the summaries", err)
		}
		return fail(err)
	}
	return s, nil
}

// preparing prevents one goroutine from closing the file that another has just
// created, and already locked.
var preparing sync.Mutex

// prepare creates the index if needed, readable by the user only: SQLite gives
// its journal the mode of the main file. It returns the mode to open it with.
//
// It must not open an index that exists: closing a file drops all the locks of
// the process on it, and with them those of SQLite.
func prepare(path string) (mode string, err error) {
	preparing.Lock()
	defer preparing.Unlock()
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return "", err
		}
		return "rw", f.Close()
	}
	if err != nil {
		return "", err
	}
	const readable, writable = 4, 2
	if err := syscall.Access(path, readable|writable); errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EROFS) {
		return "ro", syscall.Access(path, readable)
	} else if err != nil {
		return "", err
	}
	if info.Mode().Perm()&0o077 != 0 {
		err = os.Chmod(path, info.Mode().Perm()&^0o077)
	}
	return "rw", err
}

// Close closes the index.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate(ctx context.Context) error {
	version := func(q interface {
		QueryRowContext(context.Context, string, ...any) *sql.Row
	}) (v int, err error) {
		err = q.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v)
		if err == nil && v > len(migrations) {
			err = errors.New("it was written by a newer sy")
		}
		return v, err
	}
	// Usually there is nothing to do, and no need to wait for the lock.
	if v, err := version(s.db); err != nil || v == len(migrations) {
		return err
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		v, err := version(tx) // another sy may have done it meanwhile
		if err != nil {
			return err
		}
		for ; v < len(migrations); v++ {
			if _, err := tx.ExecContext(ctx, migrations[v]); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", v))
		return err
	})
}

func (s *Store) write(ctx context.Context, do func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() // without effect after Commit
	if err := do(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// Put adds or replaces sessions, all or none, and returns how many it stored.
// It leaves out those that changed in the index since they were read from
// there: another sy has just updated them.
func (s *Store) Put(ctx context.Context, sessions ...Session) (stored int, err error) {
	err = s.write(ctx, func(tx *sql.Tx) error {
		for _, v := range sessions {
			ok, err := put(ctx, tx, v)
			if err != nil {
				return err
			}
			if ok {
				stored++
			}
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("update index: %w", err)
	}
	return stored, nil
}

func put(ctx context.Context, tx *sql.Tx, v Session) (stored bool, err error) {
	facts, err := json.Marshal(v.Facts)
	if err != nil {
		return false, err
	}
	title := v.Facts.Title() // empty when nothing was ever asked
	listed := title != "" && !session.Live{Entrypoint: v.Facts.Entrypoint}.Automated()
	var num int64
	err = tx.QueryRowContext(ctx, `
		INSERT INTO sessions (id, path, inode, read, parser, revision, active_at, listed, repo, facts)
		VALUES (?, ?, ?, ?, ?, 1, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET path = excluded.path, inode = excluded.inode, read = excluded.read,
			parser = excluded.parser, revision = revision + 1, active_at = excluded.active_at,
			listed = excluded.listed, repo = excluded.repo, facts = excluded.facts
		WHERE revision = ?
		RETURNING num`,
		v.ID, v.Path, int64(v.Inode), v.Read, v.Parser, v.Facts.Active.Unix(), listed, v.Repo, string(facts), v.Revision).Scan(&num)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM search WHERE rowid = ?", num); err != nil {
		return false, err
	}
	var prs []string
	for _, pr := range v.Facts.PRs {
		prs = append(prs, pr.URL)
	}
	var summary, keywords string
	err = tx.QueryRowContext(ctx, "SELECT ifnull(summary, ''), ifnull(keywords, '') FROM kept WHERE session_id = ?", v.ID).Scan(&summary, &keywords)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO search (rowid, title, prompts, repo, branch, prs, summary, keywords) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		num, fold(title), fold(strings.Join(v.Facts.Prompts, "\n")), fold(v.Repo), fold(v.Facts.Branch), strings.Join(prs, "\n"), fold(summary), fold(keywords))
	return err == nil, err
}

// Archive archives a session, or takes it out of the archive.
func (s *Store) Archive(ctx context.Context, id string, archived bool) error {
	var at any
	if archived {
		at = time.Now().Unix()
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO kept (session_id, archived_at) VALUES (?, ?)
		ON CONFLICT (session_id) DO UPDATE SET archived_at = excluded.archived_at`, id, at); err != nil {
		return fmt.Errorf("archive session: %w", err)
	}
	return nil
}

// States returns the state of every session, by ID.
func (s *Store) States(ctx context.Context) (map[string]State, error) {
	fail := func(err error) (map[string]State, error) { return nil, fmt.Errorf("read index: %w", err) }
	rows, err := s.db.QueryContext(ctx, "SELECT id, path, inode, read, parser, revision FROM sessions")
	if err != nil {
		return fail(err)
	}
	defer rows.Close()
	all := map[string]State{}
	for rows.Next() {
		var id string
		var v State
		var inode int64
		if err := rows.Scan(&id, &v.Path, &inode, &v.Read, &v.Parser, &v.Revision); err != nil {
			return fail(err)
		}
		v.Inode = uint64(inode)
		all[id] = v
	}
	if err := rows.Err(); err != nil {
		return fail(err)
	}
	return all, nil
}

// Facts returns what is known of one session.
func (s *Store) Facts(ctx context.Context, id string) (transcript.Facts, error) {
	var facts transcript.Facts
	var data []byte
	err := s.db.QueryRowContext(ctx, "SELECT facts FROM sessions WHERE id = ?", id).Scan(&data)
	if err == nil {
		err = json.Unmarshal(data, &facts)
	}
	if err != nil {
		return transcript.Facts{}, fmt.Errorf("read index: %w", err)
	}
	return facts, nil
}

const columns = `SELECT s.id, s.path, s.inode, s.read, s.parser, s.revision, s.repo, s.facts, k.archived_at IS NOT NULL, ifnull(k.summary, ''), ifnull(k.keywords, '')
	FROM sessions s LEFT JOIN kept k ON k.session_id = s.id `

// Scope restricts a search to one side of the archive.
type Scope int

const (
	Everywhere Scope = iota
	NotArchived
	Archived
)

// Query says which sessions to find.
type Query struct {
	Words string
	Scope Scope
	Since time.Time // last activity; zero for no limit
	Limit int
}

// Get returns one session.
func (s *Store) Get(ctx context.Context, id string) (Session, error) {
	found, err := s.query(ctx, columns+"WHERE s.id = ?", id)
	if err == nil && len(found) == 0 {
		err = fmt.Errorf("no session %q", id)
	}
	if err != nil {
		return Session{}, err
	}
	return found[0], nil
}

// Find returns the sessions that contain every word of the query, or a word
// that starts with it, best match first. Without words, the most recent come
// first. Sessions of scripts and those where nothing was asked are left out.
func (s *Store) Find(ctx context.Context, q Query) ([]Session, error) {
	where, args := "s.listed", []any{}
	switch q.Scope {
	case NotArchived:
		where += " AND k.archived_at IS NULL"
	case Archived:
		where += " AND k.archived_at IS NOT NULL"
	}
	if !q.Since.IsZero() {
		where += " AND s.active_at >= ?"
		args = append(args, q.Since.Unix())
	}
	if strings.TrimSpace(q.Words) == "" {
		return s.query(ctx, columns+"WHERE "+where+" ORDER BY s.active_at DESC, s.id LIMIT ?", append(args, q.Limit)...)
	}
	match := expression(q.Words)
	if match == "" {
		return nil, nil // only punctuation, which is not indexed
	}
	// The weights follow the columns of search: a title says more than a prompt.
	return s.query(ctx, columns+"JOIN search ON search.rowid = s.num WHERE "+where+` AND search MATCH ?
		ORDER BY bm25(search, 10, 1, 5, 3, 3, 4, 6), s.active_at DESC, s.id LIMIT ?`, append(args, match, q.Limit)...)
}

// expression quotes each word, so that nothing is taken for FTS5 syntax. Words
// are cut where the tokenizer cuts them, for "fix-lo" to match "fix-login".
// Languages written without spaces only match from the start of a passage.
func expression(query string) string {
	words := strings.FieldsFunc(fold(query), func(r rune) bool { return !unicode.In(r, unicode.L, unicode.N, unicode.M, unicode.Co) })
	for i, w := range words {
		words[i] = `"` + w + `"*`
	}
	return strings.Join(words, " ")
}

var ligatures = strings.NewReplacer("œ", "oe", "Œ", "Oe", "æ", "ae", "Æ", "Ae")

// fold completes the tokenizer, which removes accents but keeps ligatures.
func fold(s string) string { return ligatures.Replace(s) }

func (s *Store) query(ctx context.Context, query string, args ...any) ([]Session, error) {
	fail := func(err error) ([]Session, error) { return nil, fmt.Errorf("read index: %w", err) }
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return fail(err)
	}
	defer rows.Close()
	var all []Session
	for rows.Next() {
		var v Session
		var inode int64
		var facts []byte
		var keywords string
		if err := rows.Scan(&v.ID, &v.Path, &inode, &v.Read, &v.Parser, &v.Revision, &v.Repo, &facts, &v.Archived, &v.Summary, &keywords); err != nil {
			return fail(err)
		}
		if json.Unmarshal(facts, &v.Facts) != nil {
			continue // one damaged session must not hide the others
		}
		v.Inode = uint64(inode)
		if keywords != "" {
			v.Keywords = strings.Split(keywords, "\n")
		}
		all = append(all, v)
	}
	if err := rows.Err(); err != nil {
		return fail(err)
	}
	return all, nil
}
