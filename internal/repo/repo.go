// Package repo names the Git repository a directory belongs to.
package repo

import (
	"os"
	"path/filepath"
	"strings"
)

// Root returns the top directory of the repository or worktree holding dir, or
// dir itself outside a repository.
func Root(dir string) string {
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		if d == filepath.Dir(d) {
			return dir
		}
	}
}

// Name returns the short name of the repository holding dir. A linked worktree
// is named after its main repository, as in "app:fix-login".
func Name(dir string) string {
	root := Root(dir)
	name := filepath.Base(root)
	data, err := os.ReadFile(filepath.Join(root, ".git")) // a file only in worktrees and submodules
	if err != nil {
		return name
	}
	gitdir := strings.TrimSpace(strings.TrimPrefix(string(data), "gitdir:"))
	if main, _, ok := strings.Cut(gitdir, "/.git/worktrees/"); ok {
		return filepath.Base(main) + ":" + name
	}
	return name
}
