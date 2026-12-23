// Package text makes text from sessions safe to display.
package text

import (
	"strings"
	"unicode"
)

// Clean neutralizes characters that could drive the terminal, break a table or
// reorder a line. The zero-width joiner is kept because emoji need it.
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		if unicode.Is(unicode.Cf, r) && r != '\u200d' {
			return -1
		}
		return r
	}, s)
}
