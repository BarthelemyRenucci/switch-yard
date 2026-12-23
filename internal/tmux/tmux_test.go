package tmux

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNewSessionReportsFailures(t *testing.T) {
	for _, failing := range []string{"new-session", "set-option", "set-environment", "source-file"} {
		s := Server{Self: "/bin/sy", Run: func(_ context.Context, _ []string, _ string, args ...string) (string, error) {
			if slices.Contains(args, failing) {
				return "", errors.New("refused")
			}
			return "$1\n", nil
		}}
		id, err := s.NewSession(context.Background(), Session{Argv: []string{"x"}})
		if err == nil || (id == "") != (failing == "new-session") {
			t.Errorf("%s fails: got %q, %v", failing, id, err)
		}
	}
}

func TestNewSessionKeepsAccountAndDirectory(t *testing.T) {
	var got []string
	gone := false
	s := Server{Run: func(_ context.Context, _ []string, _ string, args ...string) (string, error) {
		if slices.Contains(args, "set-option") {
			got = args[2:]
		}
		if gone && (slices.Contains(args, "set-option") || slices.Contains(args, "has-session")) {
			return "", errors.New("no such session")
		}
		return "$7\n", nil
	}}
	session := Session{Argv: []string{"x"}, Account: "a@example.com", Dir: "/a b;"}
	if _, err := s.NewSession(context.Background(), session); err != nil {
		t.Fatal(err)
	}
	want := []string{"set-option", "-t", "$7", "@sy_account", "a%40example.com", ";", "set-option", "-t", "$7", "@sy_dir", "%2Fa+b%3B"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	gone = true // the caller explains that the session has ended
	if id, err := s.NewSession(context.Background(), session); id != "$7" || err != nil {
		t.Errorf("ended session: got %q, %v", id, err)
	}
}

// tmux moves between sessions in the order of their names.
func TestSessionsAreNamedInOrder(t *testing.T) {
	var names []string
	s := Server{Run: func(_ context.Context, _ []string, _ string, args ...string) (string, error) {
		if i := slices.Index(args, "-s"); i > 0 {
			names = append(names, args[i+1])
		}
		return "$1\n", nil
	}}
	for range 12 {
		if _, err := s.NewSession(context.Background(), Session{Argv: []string{"x"}}); err != nil {
			t.Fatal(err)
		}
	}
	if len(slices.Compact(slices.Clone(names))) != 12 || !slices.IsSorted(names) {
		t.Errorf("got %v", names)
	}
}

func TestOnlyThePrivateServerIsAddressed(t *testing.T) {
	calls := 0
	s := Server{Run: func(_ context.Context, _ []string, name string, args ...string) (string, error) {
		if calls++; name != "tmux" || !slices.Equal(args[:2], []string{"-L", "switch-yard"}) {
			t.Errorf("got %s %v", name, args)
		}
		return "$1\n", nil
	}}
	if _, err := s.NewSession(context.Background(), Session{Argv: []string{"x"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Show(context.Background(), "/dev/pts/1", "$1"); err != nil {
		t.Fatal(err)
	}
	if calls != 5 {
		t.Errorf("got %d calls", calls)
	}
}

// tmux reports a bad line but applies the others, so sy would seem to work.
func TestConfigurationLoadsWithoutError(t *testing.T) {
	dir, err := os.MkdirTemp("", "sy") // short: socket paths are limited to 108 bytes
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	t.Setenv("TMUX_TMPDIR", dir)
	path := filepath.Join(dir, "conf")
	if err := os.WriteFile(path, []byte(configuration([]string{"DISPLAY=:0"})), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("tmux", append([]string{"-L", "conf", "-f", "/dev/null"}, args...)...).CombinedOutput(); err != nil || len(out) > 0 {
			t.Errorf("tmux %v: %v\n%s", args, err, out)
		}
	}
	run("new-session", "-d", "--", "sleep", "60")
	defer run("kill-server")
	for range 2 { // every line must be safe to repeat
		run("source-file", path)
	}
}

func TestCopyCommand(t *testing.T) {
	tests := []struct {
		env       []string
		installed string
		want      string
	}{
		{[]string{"WAYLAND_DISPLAY=w", "DISPLAY=:0"}, "wl-copy xclip", "set -s copy-command 'wl-copy'\n"},
		{[]string{"WAYLAND_DISPLAY=w", "DISPLAY=:0"}, "xclip", "set -s copy-command 'xclip -selection clipboard'\n"},
		{[]string{"WAYLAND_DISPLAY=", "DISPLAY=:0"}, "wl-copy xclip", "set -s copy-command 'xclip -selection clipboard'\n"},
		{[]string{"DISPLAY=:0"}, "wl-copy", ""},
		{nil, "wl-copy xclip", ""},
	}
	for _, tt := range tests {
		got := copyCommand(tt.env, func(name string) (string, error) {
			if slices.Contains(strings.Fields(tt.installed), name) {
				return name, nil
			}
			return "", errors.New("not found")
		})
		if got != tt.want {
			t.Errorf("%v with %s: got %q", tt.env, tt.installed, got)
		}
	}
}

func TestPanes(t *testing.T) {
	answer, failure := "", error(nil)
	s := Server{Run: func(context.Context, []string, string, ...string) (string, error) { return answer, failure }}
	answer = "$0 10 0 1700000000 a d\n$12 11 1 1700000001 a2 d%2Fa+b%3B%0A%23\n"
	want := []Pane{
		{SessionID: "$0", PID: 10, Created: time.Unix(1700000000, 0)},
		{SessionID: "$12", PID: 11, Dead: true, Created: time.Unix(1700000001, 0), Account: "2", Dir: "/a b;\n#"},
	}
	if got, err := s.Panes(context.Background()); err != nil || !slices.Equal(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
	answer = "$0 x 0 0 a d"
	if _, err := s.Panes(context.Background()); err == nil {
		t.Error("unexpected answer: want an error")
	}
	answer = ""
	for message, wantErr := range map[string]bool{
		"exit status 1: no server running on /tmp/x":                      false,
		"exit status 1: error connecting to /tmp/x (No such file or dir)": false,
		"deadline exceeded": true,
	} {
		failure = errors.New(message)
		if got, err := s.Panes(context.Background()); (err != nil) != wantErr || len(got) != 0 {
			t.Errorf("%s: got %v, %v", message, got, err)
		}
	}
}

func TestMovedDetachesOnlyAfterTheEndOfASession(t *testing.T) {
	var detached []string
	s := Server{Run: func(_ context.Context, _ []string, _ string, args ...string) (string, error) {
		if slices.Contains(args, "detach-client") {
			detached = append(detached, args[len(args)-1])
		}
		return "/dev/pts/1 \n/dev/pts/2 170\n/dev/pts/11 \n", nil
	}}
	for _, client := range []string{"/dev/pts/1", "/dev/pts/2", "/dev/pts/3"} {
		if err := s.Moved(context.Background(), client); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(detached, []string{"/dev/pts/1"}) {
		t.Errorf("detached %v", detached)
	}
}

func TestForwardedKeysLeaveOwnBindings(t *testing.T) {
	keys := forwardedKeys()
	for _, own := range []string{"'k'", "'C-f'", "'C-x'", "'C-c'", "'b'", "Left", "Right"} {
		if strings.Contains(keys, "cx "+own+" ") {
			t.Errorf("%s would override a switch-yard binding", own)
		}
	}
	// Chords of Claude Code 2.1.357.
	for _, key := range []string{"C-k", "C-e", "C-a", "C-s", "C-b", "C-r", "C-_", "C-=", "C--", "Enter", "Tab", "Up", "Down", "=", "-", "r", "y", "o", "x"} {
		if !strings.Contains(keys, "cx '"+key+"' send-keys C-x '"+key+"'\n") {
			t.Errorf("%s is not forwarded", key)
		}
	}
}
