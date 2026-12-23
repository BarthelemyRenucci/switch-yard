// Package tui is the interactive board. It performs no I/O itself: the caller
// provides what loads the board and what joins a session.
package tui

import (
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/BarthelemyRenucci/switch-yard/internal/board"
	"github.com/BarthelemyRenucci/switch-yard/internal/session"
)

const refresh = time.Second

// Joined reports the outcome of joining a session.
type Joined struct {
	Err  error
	Quit bool // the board has done its job
}

// Model is the state of the board.
type Model struct {
	load func() board.Snapshot
	join func(board.Card) tea.Cmd // sends Joined when done
	now  func() time.Time

	snapshot  board.Snapshot
	loaded    bool
	current   int // PID of the session the board was opened from, or 0
	selected  int // PID
	column    int // last position of the selection, in board.Columns
	row       int
	filtering bool
	filter    string
	message   string
	first     []int // first visible row of each of board.Columns
	width     int
	height    int
}

// New returns a board. current is the PID of the session it is opened from, or 0.
func New(load func() board.Snapshot, join func(board.Card) tea.Cmd, current int) Model {
	return Model{load: load, join: join, now: time.Now, current: current, first: make([]int, len(board.Columns))}
}

type loadedMsg board.Snapshot
type tickMsg struct{}

// Init implements tea.Model.
func (m Model) Init() tea.Cmd { return m.reload() }

func (m Model) reload() tea.Cmd {
	load := m.load
	return func() tea.Msg { return loadedMsg(load()) }
}

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m, cmd := m.update(msg)
	m.scroll()
	return m, cmd
}

func (m Model) update(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case loadedMsg:
		m.snapshot = board.Snapshot(msg)
		if !m.loaded {
			m.loaded = true
			m.selectFirst()
		}
		m.keepSelection()
		// The next load starts after this one, however long it took.
		return m, tea.Tick(refresh, func(time.Time) tea.Msg { return tickMsg{} })
	case tickMsg:
		return m, m.reload()
	case Joined:
		if msg.Err != nil {
			m.message = msg.Err.Error()
		} else if msg.Quit {
			return m, tea.Quit
		}
	case tea.PasteMsg:
		if m.filtering {
			m.filter += msg.Content
			m.keepSelection()
		}
	case tea.KeyPressMsg:
		return m.press(msg)
	}
	return m, nil
}

func (m Model) press(key tea.KeyPressMsg) (Model, tea.Cmd) {
	m.message = ""
	switch key.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "ctrl+g", "esc":
		if !m.filtering {
			return m, tea.Quit
		}
		m.filtering, m.filter = false, ""
		m.keepSelection()
	case "ctrl+n", "down":
		m.moveRow(1)
	case "ctrl+p", "up":
		m.moveRow(-1)
	case "ctrl+f", "right":
		m.moveColumn(1)
	case "ctrl+b", "left":
		m.moveColumn(-1)
	case "ctrl+s":
		m.filtering = true
	case "enter":
		return m.joinSelected()
	case "backspace":
		if runes := []rune(m.filter); m.filtering && len(runes) > 0 {
			m.filter = string(runes[:len(runes)-1])
			m.keepSelection()
		}
	default:
		switch {
		case m.filtering && key.Text != "":
			m.filter += key.Text
			m.keepSelection()
		case !m.filtering && key.Text == "q":
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m Model) joinSelected() (Model, tea.Cmd) {
	c, ok := m.snapshot.Find(m.selected)
	switch {
	case !ok:
		return m, nil
	case c.External:
		m.message = "started outside sy: switch to its terminal"
		return m, nil
	case c.TmuxID == "":
		m.message = "tmux does not answer; run sy doctor"
		return m, nil
	}
	return m, m.join(c)
}

// cards returns the visible cards of a column.
func (m Model) cards(column session.Column) []board.Card {
	var cards []board.Card
	for _, c := range m.snapshot.Cards {
		if c.Column == column && m.matches(c) {
			cards = append(cards, c)
		}
	}
	return cards
}

// matches reports whether a card contains every word of the filter.
func (m Model) matches(c board.Card) bool {
	if m.filter == "" {
		return true // spares the cost of the comparison
	}
	fields := []string{c.Title, c.Repo, c.Branch, c.Detail}
	if c.Account != nil {
		fields = append(fields, c.Account.Email)
	}
	content := strings.ToLower(strings.Join(fields, "\n"))
	for word := range strings.FieldsSeq(strings.ToLower(m.filter)) {
		if !strings.Contains(content, word) {
			return false
		}
	}
	return true
}

// selectFirst selects the first other session that waits, as the most likely
// destination, or else the session the board was opened from.
func (m *Model) selectFirst() {
	m.selected = m.current
	for _, c := range m.cards(session.ColumnWaiting) {
		if c.PID != m.current && !c.External {
			m.selected = c.PID
			return
		}
	}
}

// keepSelection follows the selected session when it changes column. When it is
// no longer visible, the card that took its place is selected.
func (m *Model) keepSelection() {
	for i, column := range board.Columns {
		if row := slices.IndexFunc(m.cards(column), func(c board.Card) bool { return c.PID == m.selected }); row >= 0 {
			m.column, m.row = i, row
			return
		}
	}
	if m.selectAt(m.column, m.row) {
		return
	}
	for i := range board.Columns {
		if m.selectAt(i, 0) {
			return
		}
	}
	m.selected = 0
}

func (m *Model) selectAt(column, row int) bool {
	cards := m.cards(board.Columns[column])
	if len(cards) == 0 {
		return false
	}
	m.column, m.row = column, min(max(row, 0), len(cards)-1)
	m.selected = cards[m.row].PID
	return true
}

// scroll keeps the selected card visible, and moves the list no more than needed.
func (m *Model) scroll() {
	m.first = slices.Clone(m.first) // a Model is a value: leave older copies alone
	for i, column := range board.Columns {
		cards := len(m.cards(column))
		room := room(cards, m.height-2)
		if i == m.column {
			m.first[i] = min(max(m.first[i], m.row-room+1), m.row)
		}
		m.first[i] = max(0, min(m.first[i], cards-room))
	}
}

func (m *Model) moveRow(by int) { m.selectAt(m.column, m.row+by) }

// moveColumn skips empty columns.
func (m *Model) moveColumn(by int) {
	for i := m.column + by; i >= 0 && i < len(board.Columns); i += by {
		if m.selectAt(i, m.row) {
			return
		}
	}
}
