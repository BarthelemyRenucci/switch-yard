package tui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/BarthelemyRenucci/switch-yard/internal/board"
	"github.com/BarthelemyRenucci/switch-yard/internal/text"
)

func TestWrapMarkup(t *testing.T) {
	base := lipgloss.NewStyle().Background(lipgloss.ANSIColor(237))
	bold, code := base.Bold(true).Render, base.Foreground(lipgloss.ANSIColor(codeColor)).Render
	for _, tt := range []struct {
		in           string
		width, count int
		want         []string
	}{
		{"Fixed `a.go` now", 40, 2, []string{base.Render("Fixed ") + code("a.go") + base.Render(" now")}},
		// Marks take no room, and go on after the end of a line.
		{"The **login page** ok", 9, 3, []string{base.Render("The ") + bold("login"), bold("page") + base.Render(" ok")}},
		{"a `b c d` e f", 3, 2, []string{base.Render("a ") + code("b"), code("c ") + base.Render("…")}},
		{"", 9, 2, []string{""}},
	} {
		got := wrapMarkup(tt.in, tt.width, tt.count, base)
		if strings.Join(got, "\n") != strings.Join(tt.want, "\n") {
			t.Errorf("%q: got %q, want %q", tt.in, got, tt.want)
		}
	}
	hyphen := wrapMarkup("Set the retry -- **three times** in `retry.go` for the login page", 14, 9, base)
	if got := strings.Join(hyphen, "\n"); !strings.Contains(got, bold("three times")) || !strings.Contains(got, code("retry.go")) {
		t.Errorf("a line that is too wide shifts the marks: %q", got)
	}
	for width := 2; width < 9; width++ {
		for _, line := range wrapMarkup("ab 👩\u200d**💻 c** d", width, 99, base) {
			if w := lipgloss.Width(line); w > width {
				t.Errorf("width %d: %d cells in %q", width, w, line)
			}
		}
	}
	const all = "**日本語 `x-y` 👩‍💻** and a `long-identifier.with.parts` **end** 2 ** 3 `x"
	for width := 1; width < 80; width++ {
		var words []string
		for _, line := range wrapMarkup(all, width, 99, base) {
			if w := lipgloss.Width(line); w > width {
				t.Errorf("width %d: %d cells in %q", width, w, line)
			}
			words = append(words, ansi.Strip(line))
		}
		squeeze := func(s string) string { return strings.ReplaceAll(s, " ", "") }
		if width < 2 {
			continue // some characters need more
		}
		if got, want := squeeze(strings.Join(words, "")), squeeze(text.Plain(all)); got != want {
			t.Errorf("width %d: got %q, want %q", width, got, want)
		}
	}
}

func TestSummariesShowTheirMarks(t *testing.T) {
	d := newDriver(t, 0)
	c := ended("a", false)
	c.Summary = "Fixed **the login** in `auth.go`"
	d.showPast(c)
	d.found = []board.Card{c}
	for _, view := range []string{"board", "search"} {
		if view == "search" {
			d.press("C-s")
		}
		screen := d.m.render()
		if view == "search" && !strings.Contains(screen, lipgloss.NewStyle().Background(lipgloss.ANSIColor(237)).Bold(true).Render("the login")) {
			t.Errorf("the summary of the selected result has another background:\n%s", screen)
		}
		if !strings.Contains(ansi.Strip(screen), "Fixed the login in auth.go") || !strings.Contains(screen, "38;5;111") {
			t.Errorf("%s: got\n%s", view, screen)
		}
	}
}
