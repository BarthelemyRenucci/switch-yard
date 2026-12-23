package store

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BarthelemyRenucci/switch-yard/internal/transcript"
)

func open(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func sample(id string, day int, title string, prompts ...string) Session {
	return Session{ID: id, State: State{Path: "/p/" + id, Inode: 1 << 63, Read: 10, Parser: 1}, Repo: "app", Facts: transcript.Facts{
		AITitle: title, Prompts: prompts, Branch: "main", Active: time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC)}}
}

func ids(t *testing.T, s *Store, query string) []string {
	t.Helper()
	found, err := s.Find(context.Background(), query, 10)
	if err != nil {
		t.Fatalf("%q: %v", query, err)
	}
	var ids []string
	for _, v := range found {
		ids = append(ids, v.ID)
	}
	return ids
}

func store(t *testing.T, s *Store, want int, sessions ...Session) {
	t.Helper()
	if n, err := s.Put(context.Background(), sessions...); err != nil || n != want {
		t.Fatalf("stored %d, %v; want %d", n, err, want)
	}
}

func TestStoredSessions(t *testing.T) {
	ctx, path := context.Background(), filepath.Join(t.TempDir(), "new", "with ?#% in it", "index.db")
	s := open(t, path)
	old, recent := sample("old", 1, "Old"), sample("recent", 2, "Recent", "p")
	store(t, s, 2, old, recent)
	if err := s.Archive(ctx, "old", true); err != nil {
		t.Fatal(err)
	}
	old.Archived, old.Revision, recent.Revision = true, 1, 1
	other := open(t, path) // as another sy sees it
	if got, err := other.Find(ctx, " ", 9); err != nil || !reflect.DeepEqual(got, []Session{recent, old}) {
		t.Errorf("got %+v, %v", got, err)
	}
	if got, err := other.States(ctx); err != nil || !reflect.DeepEqual(got, map[string]State{"old": old.State, "recent": recent.State}) {
		t.Errorf("got %+v, %v", got, err)
	}
	if got, err := other.Facts(ctx, "recent"); err != nil || !reflect.DeepEqual(got, recent.Facts) {
		t.Errorf("got %+v, %v", got, err)
	}
	if _, err := other.Facts(ctx, "absent"); err == nil {
		t.Error("want an error")
	}
}

func TestIndexIsPrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "i")
	check := func() {
		t.Helper()
		for name, want := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700} {
			if info, err := os.Stat(name); err != nil || info.Mode().Perm() != want {
				t.Errorf("%s: got %v, %v; want %v", name, info, err, want)
			}
		}
	}
	open(t, path)
	check()
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	open(t, path)
	check()
}

func TestPutDoesNotUndoAnotherUpdate(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "i"))
	try := func(title string, revision, stored int, want string) {
		t.Helper()
		v := sample("a", 1, title)
		v.Revision = revision
		store(t, s, stored, v)
		if got, err := s.Facts(context.Background(), "a"); err != nil || got.AITitle != want {
			t.Errorf("got %q, %v; want %q", got.AITitle, err, want)
		}
		if ids(t, s, want) == nil || want != title && ids(t, s, title) != nil {
			t.Errorf("the search does not follow %q", title)
		}
	}
	try("first", 0, 1, "first")
	try("second", 0, 0, "first") // created twice
	try("next", 1, 1, "next")
	try("late", 1, 0, "next")
}

// What the user did outlives everything that is rebuilt.
func TestArchiveSurvivesIndexing(t *testing.T) {
	ctx, s := context.Background(), open(t, filepath.Join(t.TempDir(), "i"))
	archived := func() bool {
		t.Helper()
		all, err := s.Find(ctx, "", 9)
		if err != nil || len(all) != 1 {
			t.Fatalf("got %v, %v", all, err)
		}
		return all[0].Archived
	}
	if err := s.Archive(ctx, "a", true); err != nil { // before it is indexed
		t.Fatal(err)
	}
	v := sample("a", 1, "x")
	for v.Revision = range 2 {
		store(t, s, 1, v)
		if !archived() {
			t.Fatal("lost")
		}
	}
	if err := s.Archive(ctx, "a", false); err != nil || archived() {
		t.Errorf("still archived: %v", err)
	}
}

func TestFailedPutStoresNothingAndBlocksNothing(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "i"))
	if _, err := s.db.Exec("CREATE TRIGGER t BEFORE INSERT ON sessions WHEN new.id = 'bad' BEGIN SELECT raise(ABORT, 'refused'); END"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if n, err := s.Put(ctx, sample("a", 1, "x"), sample("bad", 1, "x")); err == nil || n != 0 {
		t.Errorf("stored %d, %v", n, err)
	}
	if n, err := s.Put(ctx, sample("a", 1, "x")); err != nil || n != 1 {
		t.Errorf("after a failure: stored %d, %v", n, err)
	}
}

func TestOneDamagedSessionDoesNotHideTheOthers(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "i"))
	store(t, s, 2, sample("a", 1, "x"), sample("b", 1, "x"))
	if _, err := s.db.Exec("UPDATE sessions SET facts = '{\"Prompts\": 3}' WHERE id = 'a'"); err != nil {
		t.Fatal(err)
	}
	if got := ids(t, s, ""); !slices.Equal(got, []string{"b"}) {
		t.Errorf("got %v", got)
	}
}

// Opening must not wait for another sy that is writing.
func TestOpenWhileAnotherWrites(t *testing.T) {
	ctx, path := context.Background(), filepath.Join(t.TempDir(), "i")
	tx, err := open(t, path).db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	start := time.Now()
	ids(t, open(t, path), "x")
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("took %v", d)
	}
}

func TestReadOnlyIndexCanBeSearched(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can always write")
	}
	path := filepath.Join(t.TempDir(), "i")
	first := open(t, path)
	store(t, first, 1, sample("a", 1, "x"))
	first.Close()
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	s := open(t, path)
	if got := ids(t, s, "x"); len(got) != 1 {
		t.Errorf("got %v", got)
	}
	if _, err := s.Put(context.Background(), sample("b", 1, "x")); err == nil {
		t.Error("want an error")
	}
}

func TestDamagedIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "i")
	if err := os.WriteFile(path, []byte(strings.Repeat("not SQLite ", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(context.Background(), path); err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "archived") {
		t.Errorf("got %v", err)
	}
}

func TestFind(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "i"))
	pr := sample("pr", 3, "Écrire la documentation du cœur", "some prompt")
	pr.Repo, pr.Facts.PRs = "site:fix-login", []transcript.PR{{URL: "https://x.test/o/r/pull/42"}}
	script := sample("script", 9, "login")
	script.Facts.Entrypoint = "sdk-cli"
	store(t, s, 5, sample("prompt", 5, "Other", "the login page", "second"), sample("title", 1, "Login page"), pr, script, sample("empty", 9, ""))
	for query, want := range map[string][]string{
		"":               {"prompt", "pr", "title"}, // most recent first
		"page":           {"title", "prompt"},       // a title weighs more
		"LOG pag":        {"title", "prompt"},
		"*\"":            nil,
		"🚀":              nil,
		"coeur":          {"pr"},
		"CŒUR":           {"pr"},
		"e\u0301crire":   {"pr"},
		"ecrire":         {"pr"},
		"DOCUMENTATIÓN":  {"pr"},
		"fix-lo":         {"pr"},
		"pull/42":        {"pr"},
		"login second":   {"prompt"},
		"login absent":   nil,
		"ogin":           nil,
		"some OR second": nil,
		"NOT":            nil,
		`title:login`:    nil, // no FTS5 syntax
		`") OR (id:x* ^`: nil,
		"NEAR(login, 2)": nil,
	} {
		if got := ids(t, s, query); !slices.Equal(got, want) {
			t.Errorf("%q: got %v, want %v", query, got, want)
		}
	}
	if found, _ := s.Find(context.Background(), "", 2); len(found) != 2 {
		t.Errorf("limit: got %d", len(found))
	}
}

func TestSeveralAtOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "i")
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			s, err := Open(context.Background(), path) // they also race to create it
			if err != nil {
				t.Error(err)
				return
			}
			defer s.Close()
			for i := range 40 {
				v := sample(string(rune('a'+i%20)), 1, "same")
				v.Revision = i / 20
				if _, err := s.Put(context.Background(), v); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	s := open(t, path)
	var rows int
	if err := s.db.QueryRow("SELECT count(*) FROM search").Scan(&rows); err != nil || rows != 20 {
		t.Errorf("got %d rows, %v; want 20 without duplicates", rows, err)
	}
}

func TestMigrationsKeepWhatCannotBeRebuilt(t *testing.T) {
	ctx, path := context.Background(), filepath.Join(t.TempDir(), "i")
	s := open(t, path)
	store(t, s, 1, sample("a", 1, "x"))
	if err := s.Archive(ctx, "a", true); err != nil {
		t.Fatal(err)
	}
	s.Close()
	saved := migrations
	defer func() { migrations = saved }()
	migrations = append(slices.Clone(saved), "ALTER TABLE sessions ADD COLUMN extra TEXT")
	s = open(t, path)
	if all, err := s.Find(ctx, "x", 9); err != nil || len(all) != 1 || !all[0].Archived {
		t.Errorf("got %+v, %v", all, err)
	}
	s.Close()
	migrations = saved
	if _, err := Open(ctx, path); err == nil {
		t.Error("an index from a newer sy must be refused, not damaged")
	}
}
