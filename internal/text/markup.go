package text

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Span is a part of a text that is written in one way.
type Span struct {
	Text       string
	Bold, Code bool
}

// Spans reads the two marks that summaries use: **bold** and `code`. Marks that
// do not come in pairs around words are ordinary text, like the stars of
// src/**/*.go or 2 ** 3.
func Spans(s string) []Span {
	var all []Span
	add := func(text string, bold, code bool) {
		if text != "" {
			all = append(all, Span{text, bold, code})
		}
	}
	// codes adds a text in which only code is marked.
	codes := func(s string, bold bool) {
		from := 0
		for i := 0; i < len(s); i++ {
			if end := codeEnd(s, i); end > 0 {
				add(s[from:i], bold, false)
				add(s[i+1:end], bold, true)
				i, from = end, end+1
			}
		}
		add(s[from:], bold, false)
	}
	for {
		start := findStars(s, 0, opens)
		if start < 0 {
			break
		}
		end := findStars(s, start+2, closes)
		if end < 0 {
			break
		}
		// A mark that opens again means that the first one never closed.
		for next := findStars(s, start+2, opens); next >= 0 && next < end; next = findStars(s, next+2, opens) {
			start = next
		}
		codes(s[:start], false)
		codes(s[start+2:end], true)
		s = s[end+2:]
	}
	codes(s, false)
	return all
}

// Plain returns s without its marks.
func Plain(s string) string {
	var b strings.Builder
	for _, span := range Spans(s) {
		b.WriteString(span.Text)
	}
	return b.String()
}

// DropOpenMark removes the last mark if it opens something that s, which was cut,
// does not close.
func DropOpenMark(s string) string {
	if i := strings.LastIndex(s, "**"); i >= 0 && findStars(s, i, opens) == i {
		s = s[:i] + s[i+2:]
	}
	if i := strings.LastIndexByte(s, '`'); strings.Count(s, "`")%2 == 1 {
		s = s[:i] + s[i+1:]
	}
	return s
}

// findStars returns the position of the first ** outside code, from a position,
// whose neighbors are accepted, or -1.
func findStars(s string, from int, accepted func(before, after rune) bool) int {
	for i := from; i < len(s); i++ {
		if end := codeEnd(s, i); end > 0 {
			i = end
			continue
		}
		if strings.HasPrefix(s[i:], "**") {
			before, _ := utf8.DecodeLastRuneInString(s[:i])
			after, _ := utf8.DecodeRuneInString(s[i+2:])
			if i == 0 {
				before = ' '
			}
			if i+2 == len(s) {
				after = ' '
			}
			if accepted(before, after) {
				return i
			}
		}
	}
	return -1
}

func opens(before, after rune) bool {
	return (unicode.IsSpace(before) || strings.ContainsRune("([{«“‘\"'’-—", before)) &&
		!unicode.IsSpace(after) && !strings.ContainsRune("*/", after)
}

func closes(before, after rune) bool {
	return !unicode.IsSpace(before) && !strings.ContainsRune("*/([{", before) &&
		(unicode.IsSpace(after) || (unicode.IsPunct(after) || unicode.IsSymbol(after)) && !strings.ContainsRune("*/", after))
}

// codeEnd returns the position of the backtick that ends the code starting at a
// position, or -1 if no code starts there. Several backticks in a row are text.
func codeEnd(s string, start int) int {
	single := func(i int) bool {
		return s[i] == '`' && (i == 0 || s[i-1] != '`') && (i+1 == len(s) || s[i+1] != '`')
	}
	if !single(start) {
		return -1
	}
	for i := start + 1; i < len(s); i++ {
		if single(i) {
			return i
		}
	}
	return -1
}
