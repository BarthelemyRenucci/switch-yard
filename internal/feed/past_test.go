package feed

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BarthelemyRenucci/switch-yard/internal/board"
	"github.com/BarthelemyRenucci/switch-yard/internal/layout"
	"github.com/BarthelemyRenucci/switch-yard/internal/session"
	"github.com/BarthelemyRenucci/switch-yard/internal/store"
)

type home struct {
	t     *testing.T
	dir   string
	files layout.Layout
}

func newHome(t *testing.T) home {
	h := home{t: t, dir: t.TempDir()}
	h.files = layout.New(h.dir, "")
	h.write(".local/share/claude-swap/sequence.json", `{"accounts":{"2":{"email":"b@example.com","uuid":"u2"}}}`)
	return h
}

func (h home) write(name, content string) {
	h.t.Helper()
	path := filepath.Join(h.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		h.t.Fatal(err)
	}
}

// session writes the transcript of a session that ended some days ago.
func (h home) session(id string, days int, dir string) {
	h.t.Helper()
	h.write(".claude/projects/p/"+id+".jsonl", fmt.Sprintf(`{"type":"user","cwd":%q,"timestamp":%q,"message":{"content":"ask %s\u001b"}}
{"type":"session-owner","accountUuid":"u2"}
{"type":"pr-link","prUrl":"https://x/pull/7","prNumber":7,"prRepository":"o/r"}
`, dir, time.Now().AddDate(0, 0, -days).UTC().Format(time.RFC3339), id))
}

func (h home) archive(id string) {
	h.t.Helper()
	s, err := store.Open(context.Background(), h.files.Index())
	if err != nil {
		h.t.Fatal(err)
	}
	defer s.Close()
	if err := s.Archive(context.Background(), id, true); err != nil {
		h.t.Fatal(err)
	}
}

func (h home) past(words string, live ...string) board.Past {
	h.t.Helper()
	past := Past(context.Background(), h.files, words, live)
	if past.Err != nil {
		h.t.Fatal(past.Err)
	}
	return past
}

func ids(p board.Past, column session.Column) string {
	var all []string
	for _, c := range p.Cards {
		if c.Column == column {
			all = append(all, c.ID)
		}
	}
	slices.Sort(all)
	return strings.Join(all, " ")
}

func TestPast(t *testing.T) {
	h := newHome(t)
	h.session("new", 1, h.dir)
	h.session("old", 9, h.dir)
	h.session("kept", 9, h.dir)
	h.session("moved", 2, h.dir+"/deleted")
	h.past("")
	h.archive("kept")
	s, err := store.Open(context.Background(), h.files.Index())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSummary(context.Background(), "new", time.Now(), "sum\x1b", nil); err != nil {
		t.Fatal(err)
	}
	s.Close()

	p := h.past("", "new", "not indexed yet")
	if done, archived := ids(p, session.ColumnDone), ids(p, session.ColumnArchived); done != "moved new" || archived != "kept" {
		t.Errorf("done %q, archived %q", done, archived)
	}
	if !slices.Equal(p.PRs["new"], []int{7}) || len(p.More) != 0 {
		t.Errorf("got %+v", p)
	}
	for _, c := range p.Cards {
		if c.Title != "ask "+c.ID+" " || c.Account == nil || c.Account.Number != 2 || !slices.Equal(c.PRs, []int{7}) || !c.Ended() {
			t.Errorf("got %+v", c)
		}
		if want := map[string]string{"new": "sum "}[c.ID]; c.Summary != want {
			t.Errorf("%s: summary %q", c.ID, c.Summary)
		}
		if gone := c.Detail == "directory is gone"; gone != (c.ID == "moved") {
			t.Errorf("%s: detail %q", c.ID, c.Detail)
		}
	}
	// A search has no age limit.
	p = h.past("ask")
	if done, archived := ids(p, session.ColumnDone), ids(p, session.ColumnArchived); done != "moved new old" || archived != "kept" {
		t.Errorf("done %q, archived %q", done, archived)
	}
	if p = h.past("old"); ids(p, session.ColumnDone) != "old" || ids(p, session.ColumnArchived) != "" {
		t.Errorf("got %+v", p.Cards)
	}
}

func TestPastIsLimited(t *testing.T) {
	h := newHome(t)
	for i := range pastLimit + 1 {
		h.session(fmt.Sprintf("s%d", i), 1, h.dir)
	}
	if p := h.past(""); len(p.Cards) != pastLimit || !p.More[session.ColumnDone] || p.More[session.ColumnArchived] {
		t.Errorf("got %d cards, more: %v", len(p.Cards), p.More)
	}
}
