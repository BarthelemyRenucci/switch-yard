// Package fuzzy ranks paths with the algorithm of fzf.
package fuzzy

import (
	"cmp"
	"slices"
	"strings"

	"github.com/junegunn/fzf/src/algo"
	"github.com/junegunn/fzf/src/util"
)

// The path scheme favors characters that follow a slash.
var _ = algo.Init("path")

// Match tells how well a path matches.
type Match struct {
	Positions []int // of the matching characters, in order, counted in runes
	score     int
	inName    int // words found in the last element, twice if they are all of it
}

// Find looks for the letters of each word, in order but not always side by side.
// Case and accents do not matter. Every word must match.
func Find(path, words string) (m Match, ok bool) {
	chars := util.RunesToChars([]rune(path))
	name := len([]rune(path[:strings.LastIndex(path, "/")+1]))
	for word := range strings.FieldsSeq(strings.ToLower(words)) {
		// From the end, where paths differ most.
		result, positions := algo.FuzzyMatchV2(false, true, false, &chars, algo.NormalizeRunes([]rune(word)), true, nil)
		if result.Start < 0 {
			return Match{}, false
		}
		m.score += result.Score
		if result.Start >= name {
			m.inName++
		}
		if strings.EqualFold(path[strings.LastIndex(path, "/")+1:], word) {
			m.inName++ // or else a longer name would be as good
		}
		if positions != nil {
			m.Positions = append(m.Positions, *positions...)
		}
	}
	slices.Sort(m.Positions)
	m.Positions = slices.Compact(m.Positions)
	return m, true
}

// Compare sorts the best match first.
func Compare(a, b Match) int {
	return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(b.inName, a.inName))
}
