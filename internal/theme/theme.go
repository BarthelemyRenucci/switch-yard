// Package theme holds the colors shared by the board and the bar. A color never
// carries information alone: the account and repository are always written too.
package theme

import (
	"hash/fnv"
	"strings"
)

// Both palettes are ANSI 256 colors, readable on a dark background.
var (
	accounts = []int{39, 214, 170, 78, 222, 147}
	repos    = []int{75, 114, 180, 176, 80, 210, 150, 222, 111, 216}
)

// Account returns the color of an account number.
func Account(number int) int {
	n := len(accounts)
	return accounts[((number-1)%n+n)%n]
}

// Repo returns the color of a repository, the same in every run. A worktree,
// named "repository:worktree", has the color of its repository.
func Repo(name string) int {
	name, _, _ = strings.Cut(name, ":")
	h := fnv.New32a()
	h.Write([]byte(name))
	return repos[h.Sum32()%uint32(len(repos))]
}
