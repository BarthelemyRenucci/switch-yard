package theme

import "testing"

func TestAccount(t *testing.T) {
	if Account(1) == Account(2) {
		t.Error("the first accounts must differ")
	}
	if Account(1) != Account(1+len(accounts)) {
		t.Error("colors must wrap")
	}
	Account(0) // must not panic
	Account(-7)
}

func TestRepo(t *testing.T) {
	if Repo("app") != Repo("app:fix") {
		t.Error("a worktree must have the color of its repository")
	}
	seen := map[int]bool{}
	for _, name := range []string{"app", "site", "docs", "api", "infra", "tools"} {
		seen[Repo(name)] = true
	}
	if len(seen) < 3 {
		t.Errorf("only %d colors for 6 repositories", len(seen))
	}
}
