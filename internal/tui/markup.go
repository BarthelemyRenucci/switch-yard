package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/BarthelemyRenucci/switch-yard/internal/text"
)

const codeColor = 111 // blue, as in Claude Code

// wrapMarkup cuts a summary into at most count lines of at most width cells, and
// shows its marks. style applies to the whole text.
func wrapMarkup(s string, width, count int, style lipgloss.Style) []string {
	spans := text.Spans(s)
	var plain []rune
	var from []text.Span // of each character of plain
	for _, span := range spans {
		for _, r := range span.Text {
			plain, from = append(plain, r), append(from, span)
		}
	}
	lines := strings.Split(ansi.Wrap(string(plain), width, ""), "\n")
	if len(lines) > count {
		lines = lines[:count]
		lines[count-1] = ansi.Truncate(lines[count-1], max(0, width-1), "") + "…"
	}

	// Wrapping only removes spaces: find each character again, in order.
	next := 0
	for i, line := range lines {
		var b strings.Builder
		var part strings.Builder
		var current text.Span
		flush := func() {
			if part.Len() > 0 {
				b.WriteString(spanStyle(style, current).Render(part.String()))
				part.Reset()
			}
		}
		room := len(ansi.Truncate(line, width, "")) // Wrap may return more than asked
		for at, r := range line {
			span := text.Span{} // for the ellipsis
			for j := next; j < len(plain); j++ {
				if plain[j] == r {
					span, next = from[j], j+1
					break
				}
				if plain[j] != ' ' {
					break
				}
			}
			if at >= room {
				continue // but follow the text, for the next lines
			}
			if span.Bold != current.Bold || span.Code != current.Code {
				flush()
			}
			current = span
			part.WriteRune(r)
		}
		flush()
		// Styles can split an emoji into parts that take more room.
		lines[i] = ansi.Truncate(b.String(), width, "")
	}
	return lines
}

func spanStyle(style lipgloss.Style, span text.Span) lipgloss.Style {
	if span.Bold {
		style = style.Bold(true)
	}
	if span.Code {
		style = style.Foreground(lipgloss.ANSIColor(codeColor))
	}
	return style
}
