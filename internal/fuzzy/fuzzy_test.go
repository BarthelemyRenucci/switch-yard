package fuzzy

import (
	"slices"
	"testing"
)

func TestFind(t *testing.T) {
	for _, tt := range []struct {
		path, words string
		want        []int // nil when it must not match
	}{
		{"~/repo/switch-yard", "swyd", []int{7, 8, 14, 17}},
		{"~/repo/switch-yard", "YARD repo", []int{2, 3, 4, 5, 14, 15, 16, 17}},
		{"~/repo/switch-yard", "dray", nil},
		{"~/repo/switch-yard", "yard zzz", nil},
		{"~/Études/été", "ETE", []int{9, 10, 11}},
		{"~/Etudes", "étu", []int{2, 3, 4}},
		{"~/x", " ", []int{}},
	} {
		m, ok := Find(tt.path, tt.words)
		if ok != (tt.want != nil) || !slices.Equal(m.Positions, tt.want) {
			t.Errorf("%q in %q: got %v, %v; want %v", tt.words, tt.path, m.Positions, ok, tt.want)
		}
	}
}

func TestCompare(t *testing.T) {
	for _, tt := range []struct{ words, better, worse string }{
		{"app", "~/repo/app", "~/a/pretty/place"},       // together
		{"sy", "~/repo/switch-yard", "~/repo/easy"},     // starts of words
		{"app", "~/repo/app", "~/repo/app/worktrees/x"}, // the name
		{"APP", "~/repo/app", "~/repo/app-2"},           // all of it
	} {
		better, ok1 := Find(tt.better, tt.words)
		worse, ok2 := Find(tt.worse, tt.words)
		if !ok1 || !ok2 || Compare(better, worse) >= 0 || Compare(worse, better) <= 0 || Compare(better, better) != 0 {
			t.Errorf("%q: %q %+v must come before %q %+v", tt.words, tt.better, better, tt.worse, worse)
		}
	}
}
