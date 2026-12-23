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
	if main, _, ok := strings.Cut(gitDir(root), "/.git/worktrees/"); ok {
		return filepath.Base(main) + ":" + name
	}
	return name
}

// Branch returns the branch checked out in dir, the short commit ID when there
// is none, or "" outside a repository.
func Branch(dir string) string {
	data, err := os.ReadFile(filepath.Join(gitDir(Root(dir)), "HEAD"))
	if err != nil {
		return ""
	}
	head := strings.TrimSpace(string(data))
	if ref, ok := strings.CutPrefix(head, "ref: "); ok {
		return strings.TrimPrefix(ref, "refs/heads/")
	}
	return head[:min(len(head), 7)]
}

// gitDir returns the Git directory of a repository. In worktrees and submodules,
// .git is a file that points to it.
func gitDir(root string) string {
	path := filepath.Join(root, ".git")
	data, err := os.ReadFile(path)
	if err != nil {
		return path
	}
	target := strings.TrimSpace(strings.TrimPrefix(string(data), "gitdir:"))
	if !filepath.IsAbs(target) {
		target = filepath.Join(root, target)
	}
	return target
}
