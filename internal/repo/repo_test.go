package repo

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRootAndName(t *testing.T) {
	top := t.TempDir()
	app, tree, plain := filepath.Join(top, "app"), filepath.Join(top, "trees", "fix"), filepath.Join(top, "plain")
	for _, d := range []string{filepath.Join(app, "sub", "dir"), plain} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "x"},
		{"worktree", "add", "-q", tree},
	} {
		cmd := exec.Command("git", append([]string{"-C", app}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	tests := []struct{ dir, root, name string }{
		{app, app, "app"},
		{filepath.Join(app, "sub", "dir"), app, "app"},
		{tree, tree, "app:fix"},
		{plain, plain, "plain"},
		{filepath.Join(top, "deleted"), filepath.Join(top, "deleted"), "deleted"},
	}
	for _, tt := range tests {
		if root, name := Root(tt.dir), Name(tt.dir); root != tt.root || name != tt.name {
			t.Errorf("%s: got %s, %s; want %s, %s", tt.dir, root, name, tt.root, tt.name)
		}
	}
}
