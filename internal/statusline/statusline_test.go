package statusline

import (
	"strings"
	"testing"

	"github.com/BarthelemyRenucci/switch-yard/internal/account"
	"github.com/BarthelemyRenucci/switch-yard/internal/board"
	"github.com/BarthelemyRenucci/switch-yard/internal/session"
)

func card(pid int, column session.Column, a *account.Account) board.Card {
	return board.Card{PID: pid, TmuxID: "$1", Column: column, Account: a, Repo: "app#x",
		Title: "Fix #(touch x) #[bold]\x1b\nlogin"}
}

func TestRender(t *testing.T) {
	external := card(4, session.ColumnWaiting, nil)
	external.TmuxID, external.External = "", true
	s := board.Snapshot{Cards: []board.Card{
		card(1, session.ColumnWaiting, &account.Account{Number: 1, Email: "a@example.com"}),
		card(2, session.ColumnWaiting, nil),
		card(3, session.ColumnRunning, &account.Account{Number: 7, Email: "g#(x)@example.com"}),
		external,
	}}
	tests := map[string]struct {
		pid     int
		dead    bool
		want    []string
		without string
	}{
		"own wait is not counted": {1, false, []string{"app##x", "colour39]1 a@example.com", " 1 waiting", "Fix ##(touch x) ##[bold]  login"}, "\x1b"},
		"unknown account":         {2, false, []string{"account ?", " 1 waiting"}, "@example.com"},
		"colors wrap":             {3, false, []string{"colour39]7 g##(x)@example.com", " 2 waiting"}, "starting"},
		"not known yet":           {9, false, []string{"starting", " 2 waiting"}, "app"},
		"dead":                    {1, true, []string{"C-x k", " 1 waiting"}, "Fix"},
	}
	for name, tt := range tests {
		got := Render(s, tt.pid, tt.dead)
		for _, want := range tt.want {
			if !strings.Contains(got, want) {
				t.Errorf("%s: missing %q in %q", name, want, got)
			}
		}
		if strings.Contains(got, tt.without) {
			t.Errorf("%s: unexpected %q in %q", name, tt.without, got)
		}
	}
	s.Cards[0].Title = "learn C#\u202e"
	if got := Render(s, 1, false); !strings.HasSuffix(got, "learn C## ") {
		t.Errorf("title ending in #: got %q", got)
	}
	if got := Render(board.Snapshot{Cards: s.Cards[:1]}, 1, false); strings.Contains(got, "waiting") {
		t.Errorf("nothing else waits: %q", got)
	}
}
