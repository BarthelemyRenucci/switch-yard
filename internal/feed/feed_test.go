package feed

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/BarthelemyRenucci/switch-yard/internal/account"
	"github.com/BarthelemyRenucci/switch-yard/internal/board"
	"github.com/BarthelemyRenucci/switch-yard/internal/overview"
	"github.com/BarthelemyRenucci/switch-yard/internal/session"
	"github.com/BarthelemyRenucci/switch-yard/internal/tmux"
)

func at(s int) time.Time { return time.Unix(int64(s), 0) }

func live(pid int, status session.Status, started int) overview.Session {
	return overview.Session{Live: session.Live{PID: pid, Status: status, StartedAt: at(started),
		StatusSince: at(started + 1), Name: fmt.Sprintf("t%d\x1b", pid), CWD: "/no/app", WaitingFor: "x\ny"}}
}

func TestCards(t *testing.T) {
	o := overview.Overview{
		Accounts: account.List{{Number: 1, Email: "a@example.com"}, {Number: 2, Email: "b@example.com"}},
		Sessions: []overview.Session{
			live(1, session.StatusWaiting, 50),
			live(2, session.StatusWaiting, 40), // external
			live(3, "new", 30),
			live(4, session.StatusBusy, 30),
		},
		Automated:  []int{9},
		Unreadable: []int{10, 77},
	}
	pane := func(pid, created int) tmux.Pane {
		return tmux.Pane{SessionID: fmt.Sprintf("$%d", pid), PID: pid, Created: at(created), Dir: fmt.Sprintf("/no/dir%d", pid), Account: "2"}
	}
	dead, byEmail, unmanaged := pane(8, 999), pane(6, 996), pane(7, 995)
	dead.Dead, byEmail.Account, unmanaged.Account = true, "a@example.com", "alias"
	panes := []tmux.Pane{pane(1, 1), pane(3, 1), pane(4, 1), pane(5, 10), byEmail, unmanaged, dead, pane(9, 20), pane(10, 20)}
	for i := range panes {
		panes[i].Resumes = fmt.Sprintf("r%d", panes[i].PID)
	}
	got := cards(o, panes, true, at(1000))

	type row struct {
		pid                 int
		tmux                string
		external            bool
		column              session.Column
		title, repo, detail string
		account             int
		since               int64
	}
	const (
		running = session.ColumnRunning
		waiting = session.ColumnWaiting
		idle    = session.ColumnIdle
	)
	want := []row{
		{5, "$5", false, waiting, "new session", "dir5", "question at startup", 2, 10},
		{10, "$10", false, idle, "", "dir10", "unknown state?", 2, 20},
		{3, "$3", false, idle, "t3 ", "app", "unknown state new?", 0, 31},
		{4, "$4", false, running, "t4 ", "app", "x y", 0, 31},
		{2, "", true, waiting, "t2 ", "app", "x y", 0, 41},
		{1, "$1", false, waiting, "t1 ", "app", "x y", 0, 51},
		{7, "$7", false, waiting, "new session", "dir7", "question at startup", 0, 995},
		{6, "$6", false, running, "new session", "dir6", "starting", 1, 996},
		{8, "$8", false, waiting, "failed session", "dir8", "ended with an error", 2, 999},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d cards, want %d: %+v", len(got), len(want), got)
	}
	resumed := map[int]string{5: "r5", 6: "r6", 7: "r7", 10: "r10"} // not 8: nothing runs there
	for i, c := range got {
		if c.ID != resumed[c.PID] {
			t.Errorf("card %d has the ID %q", c.PID, c.ID)
		}
		r := row{c.PID, c.TmuxID, c.External, c.Column, c.Title, c.Repo, c.Detail, 0, c.Since.Unix()}
		if c.Account != nil {
			r.account = c.Account.Number
		}
		if r != want[i] {
			t.Errorf("card %d: got %+v, want %+v", i, r, want[i])
		}
	}

	s := board.Snapshot{Cards: got}
	if n := s.Waiting(0); n != 4 {
		t.Errorf("waiting: got %d, want 4 (1, 5, 7 and 8; not the external 2)", n)
	}
	if n := s.Waiting(1); n != 3 {
		t.Errorf("waiting besides 1: got %d, want 3", n)
	}
	if c, ok := s.Find(4); !ok || c.PID != 4 {
		t.Errorf("got %+v, %v", c, ok)
	}
	if _, ok := s.Find(99); ok {
		t.Error("found a session that does not exist")
	}
}

// Without an answer from tmux, no session may be called external.
func TestCardsWithoutTmux(t *testing.T) {
	o := overview.Overview{Sessions: []overview.Session{live(1, session.StatusWaiting, 1)}}
	got := cards(o, nil, false, at(1000))
	if len(got) != 1 || got[0].External || got[0].TmuxID != "" || (board.Snapshot{Cards: got}).Waiting(0) != 1 {
		t.Errorf("got %+v", got)
	}
}

func TestCardPlaceIsSafeToDisplay(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "app\x1b[31m")
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "HEAD"), []byte("ref: refs/heads/fix\u202e/x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := live(1, session.StatusIdle, 1)
	s.CWD = dir
	c := cards(overview.Overview{Sessions: []overview.Session{s}}, nil, true, at(2))[0]
	if c.Repo != "app [31m" || c.Branch != "fix/x" {
		t.Errorf("got %q, %q", c.Repo, c.Branch)
	}
}

// Such a session has no terminal, but Claude Code can show it.
func TestBackgroundSessions(t *testing.T) {
	for i, tt := range []struct {
		kind, job string
		inPane    bool
		want      string
	}{{"bg", "j\x1b", false, "j "}, {"bg", "", false, ""}, {"bg", "j", true, ""}, {"interactive", "j", false, ""}} {
		s := live(1, session.StatusIdle, 1)
		s.Kind, s.Job = tt.kind, tt.job
		var panes []tmux.Pane
		if tt.inPane {
			panes = []tmux.Pane{{PID: 1, SessionID: "$1"}}
		}
		if c := cards(overview.Overview{Sessions: []overview.Session{s}}, panes, true, at(9))[0]; c.Job != tt.want {
			t.Errorf("%d: got %q", i, c.Job)
		}
	}
}

// Once a conversation is moved to the background, its terminal shows the job:
// both are one card, which can be joined and tells the state of the job.
func TestParkedSession(t *testing.T) {
	parent, job := live(1, session.StatusIdle, 1), live(2, session.StatusWaiting, 5)
	parent.ID, parent.Kind, parent.Parked, parent.ConfigDir = "parent", "interactive", "j", "/a"
	job.ID, job.Kind, job.Job, job.ConfigDir = "job", "bg", "j", "/a"
	panes := []tmux.Pane{{PID: 1, SessionID: "$1"}}
	show := func(sessions ...overview.Session) []board.Card {
		return cards(overview.Overview{Sessions: sessions}, panes, true, at(9))
	}

	for _, order := range [][]overview.Session{{parent, job}, {job, parent}} {
		got := show(order...)
		if len(got) != 1 {
			t.Fatalf("got %d cards: %+v", len(got), got)
		}
		if c := got[0]; c.ID != "parent" || c.PID != 1 || c.TmuxID != "$1" || c.External || c.Job != "" ||
			c.Title != "t2 " || c.Column != session.ColumnWaiting || c.Detail != "x y" || !c.Since.Equal(at(6)) || !c.Started.Equal(at(1)) {
			t.Errorf("got %+v", c)
		}
	}

	if got := show(parent); len(got) != 1 || got[0].Title != "t1 " || got[0].Column != session.ColumnIdle {
		t.Errorf("the job has ended: got %+v", got)
	}
	elsewhere := job
	elsewhere.ConfigDir = "/b"
	if got := show(parent, elsewhere); len(got) != 2 {
		t.Errorf("a job of another directory is hidden: got %+v", got)
	}
}
