package statusline

import (
	"strings"
	"testing"

	"github.com/BarthelemyRenucci/switch-yard/internal/account"
	"github.com/BarthelemyRenucci/switch-yard/internal/overview"
	"github.com/BarthelemyRenucci/switch-yard/internal/session"
)

func live(pid int, status session.Status, a *account.Account) overview.Session {
	return overview.Session{Account: a, Live: session.Live{PID: pid, Status: status,
		CWD: "/nowhere/app", Name: "Fix #(touch x) #[bold]\x1b\nlogin"}}
}

func TestRender(t *testing.T) {
	one := &account.Account{Number: 1, Email: "a@example.com"}
	o := overview.Overview{Sessions: []overview.Session{
		live(1, session.StatusWaiting, one),
		live(2, session.StatusWaiting, nil),
		live(3, session.StatusBusy, &account.Account{Number: 7, Email: "g@example.com"}),
	}}
	tests := map[string]struct {
		pid     int
		dead    bool
		want    []string
		without string
	}{
		"own wait is not counted": {1, false, []string{"app", "colour39]1 a@example.com", " 1 waiting", "Fix ##(touch x) ##[bold]  login"}, "\x1b"},
		"unknown account":         {2, false, []string{"account ?", " 1 waiting"}, "@example.com"},
		"colors wrap":             {3, false, []string{"colour39]7 g@example.com", " 2 waiting"}, "starting"},
		"not registered yet":      {9, false, []string{"starting", " 2 waiting"}, "app"},
		"dead":                    {9, true, []string{"C-x k"}, "starting"},
	}
	for name, tt := range tests {
		got := Render(o, tt.pid, tt.dead)
		for _, want := range tt.want {
			if !strings.Contains(got, want) {
				t.Errorf("%s: missing %q in %q", name, want, got)
			}
		}
		if strings.Contains(got, tt.without) {
			t.Errorf("%s: unexpected %q in %q", name, tt.without, got)
		}
	}
	o.Sessions[0].Name = "learn C#\u202e"
	if got := Render(o, 1, false); !strings.HasSuffix(got, "learn C## ") {
		t.Errorf("title ending in #: got %q", got)
	}
	if got := Render(overview.Overview{Sessions: o.Sessions[:1]}, 1, false); strings.Contains(got, "waiting") {
		t.Errorf("nothing else waits: %q", got)
	}
}
