package doctor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BarthelemyRenucci/switch-yard/internal/layout"
	"github.com/BarthelemyRenucci/switch-yard/internal/tmux"
)

// healthy is a machine where every check passes and one session is live.
func healthy(t *testing.T) (Doctor, map[string]string, string) {
	t.Helper()
	home := t.TempDir()
	write(t, home, ".claude/settings.json", `{"cleanupPeriodDays":365}`)
	write(t, home, ".local/share/claude-swap/sequence.json",
		`{"accounts":{"2":{"email":"b@example.com","uuid":"u2","organizationUuid":"o2"}}}`)
	write(t, home, ".local/share/claude-swap/sessions/2-b/.claude.json",
		`{"oauthAccount":{"accountUuid":"u2","organizationUuid":"o2"}}`)
	write(t, home, ".local/share/claude-swap/sessions/2-b/sessions/10.json",
		`{"pid":10,"procStart":"77","sessionId":"abc","cwd":"/work/app","name":"Fix\u001b[31m\nlogin","status":"waiting","waitingFor":"input needed"}`)
	write(t, home, ".claude/projects/-work-app/abc.jsonl",
		`{"type":"session-owner","accountUuid":"u2","organizationUuid":"o2"}`)
	write(t, home, "proc/10/stat", "10 (claude) S 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 77 20")

	outputs := map[string]string{"tmux -V": "tmux 3.4\n", "claude --version": "2.1.0\n", "cswap --version": "cswap 1.7.0\n"}
	run := func(_ context.Context, name string, args ...string) (string, error) {
		command := strings.Join(append([]string{name}, args...), " ")
		out, ok := outputs[command]
		if !ok {
			return "", fmt.Errorf("%s: not found", command)
		}
		return out, nil
	}
	return Doctor{Layout: layout.New(home, ""), ProcRoot: filepath.Join(home, "proc"), Run: run,
		Panes: func(context.Context) ([]tmux.Pane, error) {
			if message, ok := outputs["panes"]; ok {
				return nil, errors.New(message)
			}
			return make([]tmux.Pane, 3), nil
		}}, outputs, home
}

func write(t *testing.T, home, name, content string) {
	t.Helper()
	path := filepath.Join(home, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeEntry(t *testing.T, home, fields string) {
	t.Helper()
	write(t, home, ".local/share/claude-swap/sessions/2-b/sessions/10.json",
		`{"pid":10,"procStart":"77","sessionId":"abc",`+fields+`}`)
}

func report(t *testing.T, d Doctor) (string, bool) {
	t.Helper()
	var b strings.Builder
	ok, err := d.Report(context.Background(), &b)
	if err != nil {
		t.Fatal(err)
	}
	return b.String(), ok
}

func TestHealthyMachine(t *testing.T) {
	d, _, _ := healthy(t)
	out, ok := report(t, d)
	if !ok || strings.Contains(out, "warn") || strings.Contains(out, "FAIL") || strings.Contains(out, "opened as") {
		t.Errorf("want only passing checks:\n%s", out)
	}
	if strings.Contains(out, "automated") {
		t.Errorf("no automated session to mention:\n%s", out)
	}
	for _, want := range []string{"3 sessions started by sy", "1 live", "needs you (input needed)", "2 b@example.com", "/work/app"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b") || !strings.Contains(out, "Fix [31m login") {
		t.Errorf("control characters must be neutralized:\n%q", out)
	}
}

func TestProblems(t *testing.T) {
	tests := map[string]struct {
		change func(t *testing.T, outputs map[string]string, home string)
		want   string
		ok     bool
	}{
		"claude missing": {func(_ *testing.T, o map[string]string, _ string) { delete(o, "claude --version") }, "claude --version: not found", false},
		"tmux missing":   {func(_ *testing.T, o map[string]string, _ string) { delete(o, "tmux -V") }, "tmux -V: not found", false},
		"tmux silent":    {func(_ *testing.T, o map[string]string, _ string) { o["panes"] = "no answer" }, "FAIL  server     no answer", false},
		"tmux too old":   {func(_ *testing.T, o map[string]string, _ string) { o["tmux -V"] = "tmux 3.2a" }, "3.3 or later", false},
		"tmux unknown":   {func(_ *testing.T, o map[string]string, _ string) { o["tmux -V"] = "tmux master" }, "cannot read the version", true},
		"no account": {func(t *testing.T, _ map[string]string, h string) {
			write(t, h, ".local/share/claude-swap/sequence.json", `{}`)
		}, "manages no account", false},
		"default retention": {func(t *testing.T, _ map[string]string, h string) {
			write(t, h, ".claude/settings.json", `{}`)
		}, "after 30 days", true},
		"short retention": {func(t *testing.T, _ map[string]string, h string) {
			write(t, h, ".claude/settings.json", `{"cleanupPeriodDays":1}`)
		}, "warn  retention  transcripts kept 1 days", true},
		"invalid settings": {func(t *testing.T, _ map[string]string, h string) {
			write(t, h, ".claude/settings.json", `{`)
		}, "warn  retention", true},
		"invalid accounts": {func(t *testing.T, _ map[string]string, h string) {
			write(t, h, ".local/share/claude-swap/sequence.json", `{`)
		}, "FAIL  accounts", false},
		"one invalid account": {func(t *testing.T, _ map[string]string, h string) {
			write(t, h, ".local/share/claude-swap/sequence.json", `{"accounts":{"2":{},"x":{}}}`)
		}, "warn  accounts   1 managed", true},
		"no Claude directory": {func(t *testing.T, _ map[string]string, h string) {
			if err := os.RemoveAll(filepath.Join(h, ".claude")); err != nil {
				t.Fatal(err)
			}
		}, "FAIL  paths", false},
		"no transcripts directory": {func(t *testing.T, _ map[string]string, h string) {
			if err := os.RemoveAll(filepath.Join(h, ".claude/projects")); err != nil {
				t.Fatal(err)
			}
		}, "warn  paths", true},
		"separate history": {func(t *testing.T, _ map[string]string, h string) {
			write(t, h, ".local/share/claude-swap/sessions/2-b/projects/p/x.jsonl", "")
		}, "2-b/projects is separate", true},
		"unreadable profiles": {func(t *testing.T, _ map[string]string, h string) {
			root := filepath.Join(h, ".local/share/claude-swap/sessions")
			if err := os.RemoveAll(root); err != nil {
				t.Fatal(err)
			}
			write(t, h, ".local/share/claude-swap/sessions", "")
		}, "list claude-swap profiles", true},
		"escape sequence in command error": {func(_ *testing.T, o map[string]string, _ string) {
			o["cswap --version"] = "\x1b]0;title\x07"
		}, "ok    cswap       ]0;title", true},
		"unknown status": {func(t *testing.T, _ map[string]string, h string) {
			writeEntry(t, h, `"status":"new\u001bstatus"`)
		}, "idle? (new status)", true},
		"no status": {func(t *testing.T, _ map[string]string, h string) {
			writeEntry(t, h, `"status":""`)
		}, "  idle?  ", true},
		"escape sequence in directory": {func(t *testing.T, _ map[string]string, h string) {
			writeEntry(t, h, `"status":"busy","cwd":"/a\u001bb"`)
		}, "/a b", true},
		"escape sequence in waitingFor": {func(t *testing.T, _ map[string]string, h string) {
			writeEntry(t, h, `"status":"waiting","waitingFor":"x\u001by"`)
		}, "needs you (x y)", true},
		"reordering character in title": {func(t *testing.T, _ map[string]string, h string) {
			writeEntry(t, h, `"status":"busy","name":"ab\u202ecd"`)
		}, "abcd", true},
		"automated session": {func(t *testing.T, _ map[string]string, h string) {
			writeEntry(t, h, `"status":"busy","entrypoint":"sdk-cli"`)
		}, "0 live, 1 automated not shown\n", true},
		"bad registry entry": {func(t *testing.T, _ map[string]string, h string) {
			write(t, h, ".local/share/claude-swap/sessions/2-b/sessions/10.json", `{`)
		}, "warn  sessions   0 live", true},
		"no transcript yet": {func(t *testing.T, _ map[string]string, h string) {
			if err := os.Remove(filepath.Join(h, ".claude/projects/-work-app/abc.jsonl")); err != nil {
				t.Fatal(err)
			}
		}, "  2 b@example.com  ", true},
		"unmanaged login": {func(t *testing.T, _ map[string]string, h string) {
			write(t, h, ".local/share/claude-swap/sessions/2-b/.claude.json", `{"oauthAccount":{"accountUuid":"zz"}}`)
		}, "  ? (opened as 2)  ", true},
		"account switched": {func(t *testing.T, _ map[string]string, h string) {
			write(t, h, ".local/share/claude-swap/sequence.json",
				`{"accounts":{"2":{"email":"b@example.com","uuid":"u2","organizationUuid":"o2"},"1":{"uuid":"u1"}}}`)
			write(t, h, ".claude/projects/-work-app/abc.jsonl", `{"type":"session-owner","accountUuid":"u1"}`)
		}, "2 b@example.com (opened as 1)", true},
		"joined emoji in title": {func(t *testing.T, _ map[string]string, h string) {
			writeEntry(t, h, "\"status\":\"busy\",\"name\":\"\U0001F469\u200d\U0001F4BB\"")
		}, "\U0001F469\u200d\U0001F4BB", true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			d, outputs, home := healthy(t)
			tt.change(t, outputs, home)
			out, ok := report(t, d)
			if ok != tt.ok || !strings.Contains(out, tt.want) {
				t.Errorf("ok = %v, want %v with %q in:\n%s", ok, tt.ok, tt.want, out)
			}
			if strings.Count(out, "list claude-swap profiles") > 1 {
				t.Errorf("reported twice:\n%s", out)
			}
			if strings.ContainsAny(out, "\x1b\x07") {
				t.Errorf("escape sequence reached the terminal:\n%q", out)
			}
		})
	}
}

func TestTmuxVersions(t *testing.T) {
	for out, want := range map[string]level{
		"tmux 3.2a": levelFail, "tmux 3.3a": levelOK, "tmux next-3.6": levelOK, "tmux 4.0": levelOK,
		"tmux 3.10": levelOK, "tmux 2.9": levelFail,
	} {
		d := Doctor{Run: func(context.Context, string, ...string) (string, error) { return out, nil }}
		if got := d.tmux(context.Background()); got.level != want {
			t.Errorf("%s: got %+v, want %s", out, got, want)
		}
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

func TestReportsWriteError(t *testing.T) {
	d, _, _ := healthy(t)
	if _, err := d.Report(context.Background(), brokenWriter{}); err == nil {
		t.Error("want the write error")
	}
}

func TestSessionOfAContainer(t *testing.T) {
	d, _, home := healthy(t)
	write(t, home, ".claude/sessions/11.json", `{"pid":11,"procStart":"1","sessionId":"far","pidDomain":"linux:other:pid:[1]"}`)
	out, ok := report(t, d)
	if !ok || !strings.Contains(out, "far may run in another container") || !strings.Contains(out, "sessions/11.json") {
		t.Errorf("got %v:\n%s", ok, out)
	}
}
