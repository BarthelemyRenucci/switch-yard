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
)

func TestNewSessionReportsFailures(t *testing.T) {
	for _, failing := range []string{"new-session", "set-environment", "source-file"} {
		s := Server{Self: "/bin/sy", Run: func(_ context.Context, _ []string, _ string, args ...string) (string, error) {
			if slices.Contains(args, failing) {
				return "", errors.New("refused")
			}
			return "$1\n", nil
		}}
		id, err := s.NewSession(context.Background(), 80, 24, []string{"x"})
		if err == nil || (id == "") != (failing == "new-session") {
			t.Errorf("%s fails: got %q, %v", failing, id, err)
		}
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
		if _, err := s.NewSession(context.Background(), 80, 24, []string{"x"}); err != nil {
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
	if _, err := s.NewSession(context.Background(), 80, 24, []string{"x"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Show(context.Background(), "/dev/pts/1", "$1"); err != nil {
		t.Fatal(err)
	}
	if calls != 4 {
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

func TestForwardedKeysLeaveOwnBindings(t *testing.T) {
	keys := forwardedKeys()
	for _, own := range []string{"'k'", "'C-f'", "'C-x'", "Left", "Right"} {
		if strings.Contains(keys, "cx "+own+" ") {
			t.Errorf("%s would override a switch-yard binding", own)
		}
	}
	// Chords of Claude Code 2.1.357.
	for _, key := range []string{"C-k", "C-e", "C-a", "C-s", "C-b", "C-r", "C-_", "C-=", "C--", "Enter", "Tab", "Up", "Down", "=", "-", "b", "r", "y", "o", "x"} {
		if !strings.Contains(keys, "cx '"+key+"' send-keys C-x '"+key+"'\n") {
			t.Errorf("%s is not forwarded", key)
		}
	}
}
