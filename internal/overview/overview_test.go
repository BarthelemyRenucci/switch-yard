package overview

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/BarthelemyRenucci/switch-yard/internal/layout"
)

func TestRead(t *testing.T) {
	home := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	entry := func(dir string, pid int, extra string) {
		t.Helper()
		write(fmt.Sprintf("proc/%d/stat", pid), fmt.Sprintf("%d (x) S 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 7", pid))
		write(fmt.Sprintf("%s/sessions/%d.json", dir, pid),
			fmt.Sprintf(`{"pid":%d,"procStart":"7","sessionId":"s"%s}`, pid, extra))
	}
	const swap = ".local/share/claude-swap/"
	// Account 3 has no identity, like an API key account.
	write(swap+"sequence.json", `{"accounts":{"1":{"uuid":"u1"},"2":{"uuid":"u2"},"3":{}}}`)
	write(".claude.json", `{"oauthAccount":{"accountUuid":"u1"}}`)
	write(swap+"sessions/2-b/.claude.json", `{"oauthAccount":{"accountUuid":"u2"}}`)
	entry(".claude", 10, "")
	entry(".claude", 11, `,"entrypoint":"sdk-cli"`)
	entry(swap+"sessions/2-b", 12, "")
	entry(swap+"sessions/9-no-login", 13, "")

	l := layout.New(home, "")
	numbers := func(o Overview) map[int]int {
		got := map[int]int{}
		for _, s := range o.Sessions {
			got[s.PID] = 0
			if s.Account != nil {
				got[s.PID] = s.Account.Number
			}
		}
		return got
	}
	o := Read(l, filepath.Join(home, "proc"))
	if o.AccountsErr != nil || o.SessionsErr != nil || len(o.Automated) != 1 || o.Automated[0] != 11 {
		t.Fatalf("got %+v", o)
	}
	if got, want := fmt.Sprint(numbers(o)), "map[10:1 12:2 13:0]"; got != want {
		t.Errorf("accounts by PID: got %s, want %s", got, want)
	}

	// `cswap switch` rewrites the default login.
	write(".claude.json", `{"oauthAccount":{"accountUuid":"u2"}}`)
	if got := numbers(Read(l, filepath.Join(home, "proc"))); got[10] != 2 {
		t.Errorf("after a switch: got account %d, want 2", got[10])
	}

	write(".claude/sessions/12.json", `{`)
	if o := Read(l, filepath.Join(home, "proc")); len(o.Unreadable) != 1 || o.Unreadable[0] != 12 {
		t.Errorf("unreadable: got %v, want 12", o.Unreadable)
	}

	write(".claude.json", `{`)
	if o := Read(l, filepath.Join(home, "proc")); o.SessionsErr == nil || len(o.Sessions) != 3 {
		t.Errorf("unreadable login: want an error and every session, got %+v", o)
	}
}
