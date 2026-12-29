package tui

import (
	"fmt"
	"slices"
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
	columnWidth  = 22            // at least; with less room, some columns are hidden
	help         = "RET open  a archive  u limits  C-s search  C-g close  C-x C-f new  arrows move"
	summaryLines = 3
	summaryFrom  = 20 // screen height; below, the cards need the room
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
	if m.search.on {
		return m.renderSearch()
	}
	shown := m.shown()
	bodyHeight := m.bodyHeight()
	width := m.width / len(shown)
	columns := make([][]string, len(shown))
	for i, column := range shown {
		columns[i] = m.renderColumn(column, m.cardWidth(), bodyHeight)
	}

	lines := []string{m.header(shown, width)}
	for y := range bodyHeight {
		var line strings.Builder
		for _, column := range columns {
			line.WriteString(column[y] + " ")
		}
		lines = append(lines, line.String())
	}
	if len(m.live.Cards)+len(m.past.Cards) == 0 {
		lines[1] = fit(emptyMessage, m.width)
	}
	lines = append(lines, m.summary()...)
	return strings.Join(append(lines, m.footer()), "\n")
}

// cardWidth leaves a blank cell between the columns.
func (m Model) cardWidth() int { return m.width/len(m.shown()) - 1 }

// innerWidth is the width left to the text of a card by its edge.
func innerWidth(cardWidth int) int { return max(0, cardWidth-2) }

// bodyHeight is the height left to the cards by the header, the summary and the
// footer. It does not depend on the selection, for the cards to stay in place.
func (m Model) bodyHeight() int {
	height := m.height - 2
	if m.height >= summaryFrom && slices.ContainsFunc(m.past.Cards, func(c board.Card) bool { return c.Summary != "" }) {
		height -= summaryLines + 1
	}
	return height
}

// summary describes the selected session below the cards.
func (m Model) summary() []string {
	if m.bodyHeight() == m.height-2 {
		return nil
	}
	c, _ := m.selection()
	lines := make([]string, summaryLines+1) // the first one stays blank
	copy(lines[1:], wrapMarkup(c.Summary, m.width, summaryLines, lipgloss.NewStyle()))
	return lines
}

// shown returns the columns that fit on the screen, around the selected one. The
// archive stays closed until the selection enters it.
func (m Model) shown() []int {
	count := len(board.Columns)
	if m.column != count-1 {
		count--
	}
	fit := min(count, max(1, m.width/columnWidth))
	first := max(0, m.column-fit+1)
	shown := make([]int, fit)
	for i := range shown {
		shown[i] = first + i
	}
	return shown
}

// header names the shown columns, each above its cards, then the hidden ones.
func (m Model) header(shown []int, width int) string {
	title := func(i int, name string) string {
		column, more := board.Columns[i], ""
		if m.past.More[column] {
			more = "+"
		}
		return fmt.Sprintf("%s %d%s", name, len(m.cards(column)), more)
	}
	last := shown[len(shown)-1]
	var b strings.Builder
	for _, i := range shown {
		style, name := dim, title(i, strings.ToUpper(board.Columns[i].String()))
		if i == m.column {
			style = strong
		}
		if i != last {
			name = fit(name, width)
		}
		b.WriteString(style.Render(name))
	}
	hidden := func(short bool) string {
		var b strings.Builder
		add := func(arrow string, i int) {
			name := strings.ToUpper(board.Columns[i].String())
			if short {
				name = name[:min(len(name), 4)]
			}
			b.WriteString("  " + arrow + " " + title(i, name))
		}
		for i := shown[0] - 1; i >= 0; i-- { // the closest first
			add("‹", i)
		}
		for i := last + 1; i < len(board.Columns); i++ {
			add("›", i)
		}
		return b.String()
	}
	rest := hidden(false)
	if lipgloss.Width(b.String()+rest) > m.width {
		rest = hidden(true) // the numbers matter more than the names
	}
	return ansi.Truncate(b.String()+dim.Render(rest), m.width, "…")
}

// footer ends with the limits, unless a search, a problem or a narrow screen needs
// the room.
func (m Model) footer() string {
	right := m.renderLimits()
	room := m.width - lipgloss.Width(right) - 2
	problem := m.message != "" || m.live.Err != nil || m.past.Err != nil
	if right == "" || m.search.on || problem || room < helpRoom {
		return m.hint(m.width)
	}
	left := m.hint(room)
	return left + strings.Repeat(" ", m.width-lipgloss.Width(left)-lipgloss.Width(right)) + right
}

func (m Model) hint(width int) string {
	switch {
	case m.message != "":
		return alert.Render(ansi.Truncate(text.Clean(m.message), width, "…"))
	case m.live.Err != nil:
		return alert.Render(ansi.Truncate("Some sessions could not be read. Run sy doctor.", width, "…"))
	case m.search.on && m.search.found.Err != nil:
		return alert.Render(ansi.Truncate("Search: "+text.Clean(m.search.found.Err.Error()), width, "…"))
	case m.search.on:
		return dim.Render(ansi.Truncate(searchHelp, width, "…"))
	case m.past.Err != nil:
		return alert.Render(ansi.Truncate("Past sessions: "+text.Clean(m.past.Err.Error()), width, "…"))
	}
	return dim.Render(ansi.Truncate(help, width, "…"))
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
	if c.Key() == m.selected {
		style = style.Background(lipgloss.ANSIColor(237))
		edge = "█ "
	}
	edgeStyle, accountText := style, "account ?"
	if c.Account != nil {
		edgeStyle = style.Foreground(lipgloss.ANSIColor(theme.Account(c.Account.Number)))
		accountText = fmt.Sprintf("%d %s", c.Account.Number, text.Clean(c.Account.Email))
	}
	inner := innerWidth(width)
	branch := ""
	if c.Branch != "" {
		branch = "  " + c.Branch
	}
	// The branch may take up to half of the line from a long repository name.
	branchWidth := min(lipgloss.Width(branch), inner/2)
	repo := shorten("● "+c.Repo, inner-branchWidth)
	place := style.Foreground(lipgloss.ANSIColor(theme.Repo(c.Repo))).Render(repo)
	rows := []string{
		style.Bold(true).Render(fit(m.slid(c), inner)),
		place + style.Render(fit(branch, inner-lipgloss.Width(repo))),
		edgeStyle.Render(fit(accountText, inner)),
		style.Render(fit(state(c, m.now()), inner)),
	}
	for i := range rows {
		rows[i] = edgeStyle.Render(edge) + rows[i]
	}
	return rows
}

func (m Model) title(c board.Card) string {
	title := c.Title
	if title == "" {
		title = "untitled"
	}
	if c.Key() == m.current {
		title = "(here) " + title
	}
	return title
}

// state starts with what matters most, as a narrow column hides the end.
func state(c board.Card, now time.Time) string {
	var parts []string
	if c.Detail != "" {
		parts = append(parts, c.Detail)
	}
	if !c.Since.IsZero() {
		parts = append(parts, age(now.Sub(c.Since)))
	}
	if c.Job != "" {
		parts = append(parts, "background")
	} else if c.External {
		parts = append(parts, "external")
	}
	for _, n := range c.PRs {
		parts = append(parts, fmt.Sprintf("#%d", n))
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
