package layout

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestConfigDirs(t *testing.T) {
	home := t.TempDir()
	l := New(home, "")

	got, err := l.ConfigDirs()
	if err != nil || !slices.Equal(got, []string{filepath.Join(home, ".claude")}) {
		t.Fatalf("without claude-swap: got %v, %v", got, err)
	}

	root := filepath.Join(home, ".local", "share", "claude-swap", "sessions")
	for _, d := range []string{"1-a_example.com", "2-b_example.com"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "stray-file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	want := []string{
		filepath.Join(home, ".claude"),
		filepath.Join(root, "1-a_example.com"),
		filepath.Join(root, "2-b_example.com"),
	}
	if got, err = l.ConfigDirs(); err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %v, %v; want %v", got, err, want)
	}
}

func TestConfigDirsReportsUnreadableRoot(t *testing.T) {
	data := t.TempDir()
	if err := os.MkdirAll(filepath.Join(data, "claude-swap"), 0o700); err != nil {
		t.Fatal(err)
	}
	// A file where the directory should be fails even when tests run as root.
	if err := os.WriteFile(filepath.Join(data, "claude-swap", "sessions"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	dirs, err := New("/home/u", data).ConfigDirs()
	if err == nil {
		t.Error("want an error")
	}
	if !slices.Equal(dirs, []string{"/home/u/.claude"}) {
		t.Errorf("the default directory must still be returned, got %v", dirs)
	}
}

func TestLoginConfig(t *testing.T) {
	l := New("/home/u", "")
	for dir, want := range map[string]string{
		l.ClaudeDir(): "/home/u/.claude.json",
		"/profiles/2": "/profiles/2/.claude.json",
	} {
		if got := l.LoginConfig(dir); got != want {
			t.Errorf("%s: got %s, want %s", dir, got, want)
		}
	}
}

func TestXDGDataHome(t *testing.T) {
	for xdg, want := range map[string]string{
		"":         "/home/u/.local/share/claude-swap/sequence.json",
		"relative": "/home/u/.local/share/claude-swap/sequence.json",
		"/data":    "/data/claude-swap/sequence.json",
		"~/data":   "/home/u/data/claude-swap/sequence.json",
		"~":        "/home/u/claude-swap/sequence.json",
		"~other/x": "/home/u/.local/share/claude-swap/sequence.json",
	} {
		if got := New("/home/u", xdg).SwapAccounts(); got != want {
			t.Errorf("XDG_DATA_HOME=%q: got %s, want %s", xdg, got, want)
		}
	}
}
