// Package text makes text from sessions safe to display.
package text

import (
	"strings"
	"unicode"
)

// Clean neutralizes characters that could drive the terminal, break a table or
// reorder a line. The zero-width joiner is kept because emoji need it. The emoji
// variation selector is not: tmux and terminals disagree on the width it gives.
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		if unicode.Is(unicode.Cf, r) && r != '\u200d' || r == '\ufe0f' {
			return -1
		}
		return r
	}, s)
}
