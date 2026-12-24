package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/BarthelemyRenucci/switch-yard/internal/board"
	"github.com/BarthelemyRenucci/switch-yard/internal/session"
	"github.com/BarthelemyRenucci/switch-yard/internal/text"
	"github.com/BarthelemyRenucci/switch-yard/internal/theme"
)

const (
	searchHelp   = "RET open  C-n/C-p move  C-g back to the board"
	resultLines  = 2 // at most, for the summary of a result
	searchSpaced = 8 // screen height from which a blank line follows the words
)

// search is the list that takes the place of the board while the user looks for
// a session. The selection of the board stays as it was.
type search struct {
	on       bool
	words    string
	found    board.Found
	epoch    int    // changes when the answers on their way become outdated
	pending  bool   // whether found is still the answer to other words
	selected string // key of a card
	id       string // of its session, which outlives the key
	top      bool   // whether to select the first result, until the index answers or the user moves
	row      int
	first    int    // first visible result
	opening  string // key of the card to open once the index has answered
}

type foundMsg struct {
	board.Found
	epoch   int
	planned bool // as in pastMsg
}

func (m Model) loadFound(planned bool) tea.Cmd {
	words, epoch := strings.TrimSpace(m.search.words), m.search.epoch
	return func() tea.Msg { return foundMsg{m.do.Search(words), epoch, planned} }
}

func (m Model) openSearch() (Model, tea.Cmd) {
	m.search = search{on: true, epoch: m.search.epoch, pending: true}
	return m.lookFor("")
}

// closeSearch reads the past again, which did not follow meanwhile.
func (m Model) closeSearch() (Model, tea.Cmd) {
	m.search = search{epoch: m.search.epoch + 1}
	return m, m.loadPast(false)
}

// lookFor changes the words. The live sessions follow at once, the others when
// the index has answered.
func (m Model) lookFor(words string) (Model, tea.Cmd) {
	m.search.words = words
	m.search.epoch++
	m.search.pending, m.search.top, m.search.opening = true, true, ""
	return m, m.loadFound(false)
}

// answered shows an answer of the index, then opens the session that the user
// asked for meanwhile, unless another one has taken its place.
func (m Model) answered(msg foundMsg) (Model, tea.Cmd) {
	if msg.epoch != m.search.epoch {
		return m, nil
	}
	m.search.found, m.search.pending = msg.Found, false
	opening := m.search.opening
	m.search.opening = ""
	m.followResults()
	m.search.top = !m.loaded // once it is shown, the selection must not change under a key
	switch opening {
	case "":
		return m, nil
	case m.search.selected:
		return m.joinSelected()
	}
	if msg.Err == nil { // or else it is shown
		m.message = "the results have changed: check, then press RET again"
	}
	return m, nil
}

// results returns the live sessions that match, those that wait first, then the
// ended ones, best match first.
func (m Model) results() []board.Card {
	var all []board.Card
	for _, column := range []session.Column{session.ColumnWaiting, session.ColumnRunning, session.ColumnIdle} {
		for _, c := range m.live.Cards {
			if c.Column != column {
				continue
			}
			i := -1
			if c.ID != "" {
				i = slices.IndexFunc(m.search.found.Cards, func(f board.Card) bool { return f.ID == c.ID })
			}
			c.PRs = m.past.PRs[c.ID]
			if i >= 0 {
				f := m.search.found.Cards[i]
				c.PRs, c.Summary, c.Keywords, c.Excerpt = f.PRs, f.Summary, f.Keywords, f.Excerpt
			}
			// The index also knows the prompts.
			if m.matches(c) || i >= 0 && !m.search.pending {
				all = append(all, c)
			}
		}
	}
	return append(all, m.ended(m.search.found.Cards)...)
}

// matches reports whether what a live card shows contains every word.
func (m Model) matches(c board.Card) bool {
	fields := []string{c.Title, c.Repo, c.Branch, c.Detail}
	if c.Account != nil {
		fields = append(fields, c.Account.Email)
	}
	content := strings.ToLower(strings.Join(fields, "\n"))
	for word := range strings.FieldsSeq(strings.ToLower(m.search.words)) {
		if !strings.Contains(content, word) {
			return false
		}
	}
	return true
}

// followResults keeps the selected session, or selects the first result of new
// words, then makes it visible.
func (m *Model) followResults() {
	s, results := &m.search, m.results()
	if len(results) == 0 {
		s.selected, s.id, s.row, s.first = "", "", 0, 0
		return
	}
	row := 0
	if !s.top {
		row = slices.IndexFunc(results, func(c board.Card) bool { return c.Key() == s.selected })
		if row < 0 && s.id != "" {
			row = slices.IndexFunc(results, func(c board.Card) bool { return c.ID == s.id })
		}
		if row < 0 {
			row = min(s.row, len(results)-1)
		}
	}
	m.selectResult(results, row)

	height := func(i int) int { return len(m.renderResult(results[i])) }
	room := m.resultsHeight()
	s.first = min(s.first, s.row)
	used := -1 // the last one needs no blank line
	for i := s.first; i <= s.row; i++ {
		used += height(i) + 1
	}
	for ; used > room && s.first < s.row; s.first++ {
		used -= height(s.first) + 1
	}
	// Leave no hole at the end of the list.
	for i := s.row + 1; i < len(results) && used <= room; i++ {
		used += height(i) + 1
	}
	for ; s.first > 0 && used+height(s.first-1)+1 <= room; s.first-- {
		used += height(s.first-1) + 1
	}
}

func (m *Model) selectResult(results []board.Card, row int) {
	m.search.row = row
	m.search.selected, m.search.id = results[row].Key(), results[row].ID
}

func (m *Model) moveResult(by int) {
	results := m.results()
	if row := m.search.row + by; row >= 0 && row < len(results) {
		m.selectResult(results, row)
		m.search.top = false
	}
}

// resultsHeight is the height left by the words, a blank line and the footer.
func (m Model) resultsHeight() int {
	if m.height >= searchSpaced {
		return m.height - 3
	}
	return m.height - 2
}

func (m Model) renderSearch() string {
	results := m.results()
	lines := []string{m.searchHeader(len(results))}
	if m.height >= searchSpaced {
		lines = append(lines, "")
	}
	var body []string
	for i := m.search.first; i < len(results) && len(body) < m.resultsHeight(); i++ {
		body = append(append(body, m.renderResult(results[i])...), "")
	}
	if len(results) == 0 && !m.search.pending {
		body = []string{ansi.Truncate("No session found.", m.width, "…")}
	}
	for len(body) < m.resultsHeight() {
		body = append(body, "")
	}
	lines = append(lines, body[:m.resultsHeight()]...)
	return strings.Join(append(lines, m.footer()), "\n")
}

// searchHeader shows the words, of which the end matters most, and the position
// in the list.
func (m Model) searchHeader(count int) string {
	position := ""
	switch {
	case m.search.pending:
		position = "searching…"
	case count > 0:
		position = fmt.Sprintf("%d/%d", m.search.row+1, count)
		if m.search.found.More {
			position += "+"
		}
	}
	if len(position)+20 > m.width {
		position = ""
	}
	const label = "Search: "
	words := text.Clean(m.search.words)
	room := max(0, m.width-lipgloss.Width(position)-len(label)-3)
	words = skip(words, max(0, lipgloss.Width(words)-room))
	left := ansi.Truncate(strong.Render(label)+words+"█", m.width, "…")
	return left + strings.Repeat(" ", max(0, m.width-lipgloss.Width(left)-lipgloss.Width(position))) + dim.Render(position)
}

// resultState is what follows the title of a result, on the right.
func (m Model) resultState(c board.Card, inner int) string {
	parts := c.Column.String()
	if s := state(c, m.now()); s != "" {
		parts += " · " + s
	}
	return "  " + ansi.Truncate(parts, max(0, inner/2-2), "…")
}

// resultRoom is the width left to the title of a result.
func (m Model) resultRoom(c board.Card) int {
	inner := innerWidth(m.width)
	return max(0, inner-lipgloss.Width(m.resultState(c, inner)))
}

// renderResult returns two lines, then what the session is about if known. Each
// takes the whole width.
func (m Model) renderResult(c board.Card) []string {
	inner := innerWidth(m.width)
	style, edge := lipgloss.NewStyle(), "┃ "
	if c.Key() == m.search.selected {
		style, edge = style.Background(lipgloss.ANSIColor(237)), "█ "
	}
	edgeStyle, accountText := style, "account ?"
	if c.Account != nil {
		edgeStyle = style.Foreground(lipgloss.ANSIColor(theme.Account(c.Account.Number)))
		accountText = fmt.Sprintf("%d %s", c.Account.Number, text.Clean(c.Account.Email))
	}
	faint := style.Foreground(lipgloss.ANSIColor(245))

	// The account may take up to half of the line from a long repository name.
	owner := "   " + accountText
	repo := shorten("● "+c.Repo, inner-min(lipgloss.Width(owner), inner/2))
	owner = ansi.Truncate(owner, inner-lipgloss.Width(repo), "…")
	branch := ""
	if c.Branch != "" {
		branch = "   " + c.Branch
	}
	room := m.resultRoom(c)
	rows := []string{
		style.Bold(true).Render(fit(m.slid(c), room)) + faint.Render(fit(m.resultState(c, inner), inner-room)),
		style.Foreground(lipgloss.ANSIColor(theme.Repo(c.Repo))).Render(repo) + edgeStyle.Render(owner) +
			faint.Render(fit(branch, inner-lipgloss.Width(repo)-lipgloss.Width(owner))),
	}
	if c.Summary != "" {
		for _, line := range wrap(c.Summary, inner, resultLines) {
			rows = append(rows, style.Render(fit(line, inner)))
		}
	} else if c.Excerpt != "" {
		rows = append(rows, faint.Render(fit("> "+c.Excerpt, inner)))
	}
	if len(c.Keywords) > 0 {
		rows = append(rows, faint.Italic(true).Render(fit(strings.Join(c.Keywords, " · "), inner)))
	}
	for i := range rows {
		rows[i] = ansi.Truncate(edgeStyle.Render(edge)+rows[i], m.width, "")
	}
	return rows
}

// wrap cuts text into at most count lines of at most width cells.
func wrap(s string, width, count int) []string {
	lines := strings.Split(ansi.Wrap(s, width, ""), "\n")
	if len(lines) > count {
		lines = lines[:count]
		lines[count-1] = ansi.Truncate(lines[count-1], max(0, width-1), "") + "…"
	}
	return lines
}
