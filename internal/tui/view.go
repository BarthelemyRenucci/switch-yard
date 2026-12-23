package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/BarthelemyRenucci/switch-yard/internal/board"
	"github.com/BarthelemyRenucci/switch-yard/internal/text"
	"github.com/BarthelemyRenucci/switch-yard/internal/theme"
)

const (
	cardLines    = 4
	cardHeight   = cardLines + 1 // with the blank line below
	narrowBelow  = 60            // columns; below, only the selected column is shown
	help         = "RET open  C-n/C-p/C-f/C-b move  C-s search  C-g close"
	emptyMessage = "No live session. Run sy in a project to start one."
)

var (
	dim    = lipgloss.NewStyle().Foreground(lipgloss.ANSIColor(245))
	strong = lipgloss.NewStyle().Bold(true)
	alert  = lipgloss.NewStyle().Foreground(lipgloss.ANSIColor(220))
)

// View implements tea.Model.
func (m Model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.WindowTitle = "sy board"
	return v
}

func (m Model) render() string {
	if !m.loaded || m.width < 4 || m.height < 3 {
		return ""
	}
	shown := make([]int, 0, len(board.Columns))
	for i := range board.Columns {
		if m.width >= narrowBelow || i == m.column {
			shown = append(shown, i)
		}
	}
	bodyHeight := m.height - 2 // header and footer
	width := m.width / len(shown)
	columns := make([][]string, len(shown))
	for i, column := range shown {
		columns[i] = m.renderColumn(column, width-1, bodyHeight)
	}

	lines := []string{m.header(width)}
	for y := range bodyHeight {
		var line strings.Builder
		for _, column := range columns {
			line.WriteString(column[y] + " ")
		}
		lines = append(lines, line.String())
	}
	if len(m.snapshot.Cards) == 0 {
		lines[1] = fit(emptyMessage, m.width)
	}
	return strings.Join(append(lines, m.footer()), "\n")
}

// header names the columns, above each one when all are shown.
func (m Model) header(width int) string {
	var b strings.Builder
	for i, column := range board.Columns {
		style := dim
		if i == m.column {
			style = strong
		}
		title := fmt.Sprintf("%s %d", strings.ToUpper(column.String()), len(m.cards(column)))
		if m.width < narrowBelow {
			title += "  "
		} else {
			title = fit(title, width)
		}
		b.WriteString(style.Render(title))
	}
	return ansi.Truncate(b.String(), m.width, "")
}

func (m Model) footer() string {
	switch {
	case m.message != "":
		return alert.Render(ansi.Truncate(text.Clean(m.message), m.width, "…"))
	case m.filtering:
		return ansi.Truncate("Search: "+text.Clean(m.filter)+"█", m.width, "…")
	case m.snapshot.Err != nil:
		return alert.Render(ansi.Truncate("Some sessions could not be read. Run sy doctor.", m.width, "…"))
	}
	return dim.Render(ansi.Truncate(help, m.width, "…"))
}

// room returns how many cards fit in height lines.
func room(cards, height int) int {
	if n := max(1, (height+1)/cardHeight); cards <= n {
		return n // the last card needs no blank line
	}
	return max(1, height/cardHeight) // keep a line to say that there are more
}

// renderColumn returns exactly height lines of exactly width cells.
func (m Model) renderColumn(index, width, height int) []string {
	cards := m.cards(board.Columns[index])
	first := m.first[index]
	last := min(len(cards), first+room(len(cards), height))

	var lines []string
	for _, c := range cards[first:last] {
		lines = append(lines, m.renderCard(c, width)...)
		lines = append(lines, fit("", width))
	}
	var hidden []string
	if first > 0 {
		hidden = append(hidden, fmt.Sprintf("↑ %d more", first))
	}
	if below := len(cards) - last; below > 0 {
		hidden = append(hidden, fmt.Sprintf("↓ %d more", below))
	}
	if len(hidden) > 0 {
		lines[len(lines)-1] = dim.Render(fit("  "+strings.Join(hidden, "  "), width))
	}
	for len(lines) < height {
		lines = append(lines, fit("", width))
	}
	return lines[:height]
}

func (m Model) renderCard(c board.Card, width int) []string {
	style := lipgloss.NewStyle()
	edge := "┃ "
	if c.PID == m.selected {
		style = style.Background(lipgloss.ANSIColor(237))
		edge = "█ "
	}
	edgeStyle, accountText := style, "account ?"
	if c.Account != nil {
		edgeStyle = style.Foreground(lipgloss.ANSIColor(theme.Account(c.Account.Number)))
		accountText = fmt.Sprintf("%d %s", c.Account.Number, text.Clean(c.Account.Email))
	}
	title := c.Title
	if title == "" {
		title = "untitled"
	}
	if c.PID == m.current {
		title = "(here) " + title
	}

	inner := max(0, width-lipgloss.Width(edge))
	branch := ""
	if c.Branch != "" {
		branch = "  " + c.Branch
	}
	// The branch may take up to half of the line from a long repository name.
	branchWidth := min(lipgloss.Width(branch), inner/2)
	repo := shorten("● "+c.Repo, inner-branchWidth)
	place := style.Foreground(lipgloss.ANSIColor(theme.Repo(c.Repo))).Render(repo)
	rows := []string{
		style.Bold(true).Render(fit(title, inner)),
		place + style.Render(fit(branch, inner-lipgloss.Width(repo))),
		edgeStyle.Render(fit(accountText, inner)),
		style.Render(fit(state(c, m.now()), inner)),
	}
	for i := range rows {
		rows[i] = edgeStyle.Render(edge) + rows[i]
	}
	return rows
}

func state(c board.Card, now time.Time) string {
	var parts []string
	if !c.Since.IsZero() {
		parts = append(parts, age(now.Sub(c.Since)))
	}
	if c.External {
		parts = append(parts, "external")
	}
	if c.Detail != "" {
		parts = append(parts, c.Detail)
	}
	return strings.Join(parts, " · ")
}

func age(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// shorten cuts the middle: worktrees of one repository differ by their end.
func shorten(s string, width int) string {
	total := lipgloss.Width(s)
	if total <= width || width < 5 {
		return ansi.Truncate(s, width, "…")
	}
	end := (width - 1) / 2
	tail := ansi.TruncateLeft(s, total-end, "")
	if lipgloss.Width(tail) > end { // the cut fell inside a wide character
		tail = ansi.TruncateLeft(s, total-end+1, "")
	}
	return ansi.Truncate(s, width-1-end, "") + "…" + tail
}

// fit cuts or pads text to exactly width cells.
func fit(s string, width int) string {
	s = ansi.Truncate(s, width, "…")
	return s + strings.Repeat(" ", max(0, width-lipgloss.Width(s)))
}
