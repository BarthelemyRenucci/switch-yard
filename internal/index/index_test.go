package index

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BarthelemyRenucci/switch-yard/internal/store"
	"github.com/BarthelemyRenucci/switch-yard/internal/transcript"
)

func prompt(s string) string {
	return fmt.Sprintf(`{"type":"user","cwd":"/no/app","timestamp":"2026-01-02T10:00:00Z","message":{"content":%q}}`+"\n", s)
}

type fixture struct {
	*testing.T
	projects string
	store    *store.Store
}

func newFixture(t *testing.T) fixture {
	dir := t.TempDir()
	s, err := store.Open(context.Background(), filepath.Join(dir, "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return fixture{t, filepath.Join(dir, "a [1]*", "projects"), s}
}

func (f fixture) write(name, content string) {
	f.Helper()
	path := filepath.Join(f.projects, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		f.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		f.Fatal(err)
	}
}

func (f fixture) update(want Result) {
	f.Helper()
	if got, err := Update(context.Background(), f.store, f.projects); err != nil || got != want {
		f.Errorf("got %+v, %v; want %+v", got, err, want)
	}
}

func (f fixture) expect(id string, want ...string) {
	f.Helper()
	facts, err := f.store.Facts(context.Background(), id)
	if err != nil || !slices.Equal(facts.Prompts, want) {
		f.Errorf("%s: got %q, %v; want %q", id, facts.Prompts, err, want)
	}
}

func TestUpdate(t *testing.T) {
	f := newFixture(t)
	f.update(Result{}) // no session was ever run
	f.write("p/a.jsonl", prompt("one"))
	f.write("q/b.jsonl", "broken\n"+prompt("other"))
	f.write("p/a/subagents/c.jsonl", prompt("not a session"))
	f.update(Result{Total: 2, Updated: 2, Lines: 1})
	f.update(Result{Total: 2})
	next := prompt("two")
	f.write("p/partial.jsonl", next[:20])
	f.update(Result{Total: 3})
	if err := os.Remove(filepath.Join(f.projects, "p/partial.jsonl")); err != nil {
		t.Fatal(err)
	}

	// The end of a line can come later.
	f.write("p/a.jsonl", prompt("one")+next[:20])
	f.update(Result{Total: 2})
	f.write("p/a.jsonl", prompt("one")+next)
	f.update(Result{Total: 2, Updated: 1})
	f.expect("a", "one", "two")

	f.write("p/a.jsonl", prompt("shorter"))
	f.update(Result{Total: 2, Updated: 1})
	f.expect("a", "shorter")

	// Replaced by a longer file: the size alone does not tell.
	f.write("p/new", prompt("replaced")+prompt("entirely"))
	if err := os.Rename(filepath.Join(f.projects, "p/new"), filepath.Join(f.projects, "p/a.jsonl")); err != nil {
		t.Fatal(err)
	}
	f.update(Result{Total: 2, Updated: 1})
	f.expect("a", "replaced", "entirely")

	if err := os.Remove(filepath.Join(f.projects, "q/b.jsonl")); err != nil {
		t.Fatal(err)
	}
	f.update(Result{Total: 1})
	f.expect("b", "other") // Claude Code deletes old transcripts, the index remembers
}

func TestOneUnreadableTranscriptDoesNotHideTheOthers(t *testing.T) {
	f := newFixture(t)
	f.write("p/a.jsonl", prompt("one"))
	if err := os.Symlink("/nowhere", filepath.Join(f.projects, "p/b.jsonl")); err != nil {
		t.Fatal(err)
	}
	got, err := Update(context.Background(), f.store, f.projects)
	if err == nil || got != (Result{Total: 1, Updated: 1}) {
		t.Errorf("got %+v, %v", got, err)
	}
	f.expect("a", "one")
}

func TestSameSessionInTwoDirectories(t *testing.T) {
	f := newFixture(t)
	f.write("p/a.jsonl", prompt("in use"))
	f.write("q/a.jsonl", prompt("an older")+prompt("copy"))
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(f.projects, "q/a.jsonl"), old, old); err != nil {
		t.Fatal(err)
	}
	f.update(Result{Total: 1, Updated: 1})
	f.update(Result{Total: 1})
	f.expect("a", "in use")
	// The transcript moves.
	if err := os.Rename(filepath.Join(f.projects, "p/a.jsonl"), filepath.Join(f.projects, "q/a.jsonl")); err != nil {
		t.Fatal(err)
	}
	f.update(Result{Total: 1, Updated: 1})
	f.expect("a", "in use")
	states, err := f.store.States(context.Background())
	if want := filepath.Join(f.projects, "q/a.jsonl"); err != nil || states["a"].Path != want {
		t.Errorf("got %q, %v; want %q", states["a"].Path, err, want)
	}
}

// A better parser must also apply to what was read before.
func TestOldParserIsReadAgain(t *testing.T) {
	f := newFixture(t)
	f.write("p/a.jsonl", prompt("one"))
	f.update(Result{Total: 1, Updated: 1})
	states, err := f.store.States(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	old := store.Session{ID: "a", State: states["a"]}
	old.Parser, old.Facts.Prompts = transcript.Version-1, []string{"misread"}
	if n, err := f.store.Put(context.Background(), old); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	f.update(Result{Total: 1, Updated: 1})
	f.expect("a", "one")
}

func TestManySessionsAndOneFailure(t *testing.T) {
	f := newFixture(t)
	const n = 3*batchSize + 7
	for i := range n {
		f.write(fmt.Sprintf("p/s%d.jsonl", i), prompt("x"))
	}
	broken := newFixture(t)
	broken.store.Close()
	if _, err := Update(context.Background(), broken.store, f.projects); err == nil || strings.Contains(err.Error(), "\n") {
		t.Errorf("a failure of the store must be reported once, got %v", err)
	}
	f.update(Result{Total: n, Updated: n})
	f.update(Result{Total: n})
}

func TestCancelledUpdateEnds(t *testing.T) {
	f := newFixture(t)
	for i := range 20 {
		f.write(fmt.Sprintf("p/%d.jsonl", i), prompt("one"))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Update(ctx, f.store, f.projects); err == nil || err.Error() != "read index: context canceled" && err != context.Canceled {
		t.Errorf("got %v, want one error", err)
	}
}
