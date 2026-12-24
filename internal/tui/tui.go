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

// The ended sessions change less often, and reading them costs more.
const (
	refresh     = time.Second
	refreshPast = 3 * time.Second
	// comeback is how long a session may be missing while it ends or is resumed.
	comeback = 5 * time.Second
)

// Actions connects the board to the rest of sy.
type Actions struct {
	Live func() board.Snapshot
	// Past returns the ended sessions that match words, and the pull requests of
	// the live sessions with these IDs.
	Past    func(words string, live []string) board.Past
	Open    func(board.Card) tea.Cmd             // joins or resumes, then sends Joined
	Archive func(id string, archived bool) error // of an ended session
}

// Joined reports the outcome of opening a session.
type Joined struct {
	Err  error
	Quit bool // the board has done its job
}

// Model is the state of the board.
type Model struct {
	do    Actions
	now   func() time.Time
	after func(time.Duration, tea.Msg) tea.Cmd // sends a message later

	live      board.Snapshot
	past      board.Past
	loaded    bool   // whether the live sessions were read once
	current   string // key of the session the board was opened from, or empty
	selected  string // key of a card
	id        string // of the selected session, which outlives the key
	lost      string // ID of the session to select again if it comes back soon
	lostAt    time.Time
	epoch     int  // changes when answers about the past become outdated
	searching bool // whether the past does not follow the filter yet
	column    int  // last position of the selection, in board.Columns
	row       int
	filtering bool
	filter    string
	message   string
	first     []int // first visible row of each of board.Columns
	slide     slide
	width     int
	height    int
}

// New returns a board. current is the PID of the session it is opened from, or 0.
func New(do Actions, current int) Model {
	m := Model{do: do, now: time.Now, after: after, first: make([]int, len(board.Columns))}
	if current != 0 {
		m.current = board.LiveKey(current)
	}
	return m
}

type (
	liveMsg     board.Snapshot
	liveTickMsg struct{}
	pastMsg     struct {
		board.Past
		epoch   int
		planned bool // part of the regular refresh, rather than on demand
	}
	pastTickMsg struct{}
	archivedMsg struct {
		card board.Card
		err  error
	}
)

// Init implements tea.Model. The two kinds of sessions load apart: the first
// indexing can take seconds, and must not delay the live ones.
func (m Model) Init() tea.Cmd { return tea.Batch(m.loadLive(), m.loadPast(true)) }

func (m Model) loadLive() tea.Cmd {
	return func() tea.Msg { return liveMsg(m.do.Live()) }
}

func (m Model) loadPast(planned bool) tea.Cmd {
	words, epoch := strings.TrimSpace(m.filter), m.epoch
	var live []string
	for _, c := range m.live.Cards {
		if c.ID != "" {
			live = append(live, c.ID)
		}
	}
	return func() tea.Msg { return pastMsg{m.do.Past(words, live), epoch, planned} }
}

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m, cmd := m.update(msg)
	m.scroll()
	return m, tea.Batch(cmd, m.startSlide())
}

func (m Model) update(msg tea.Msg) (Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case liveMsg:
		before := m.live.Running
		m.live = board.Snapshot(msg)
		if !m.loaded {
			m.loaded = true
			m.selectFirst()
		}
		m.keepSelection()
		// The next load starts after this one, however long it took.
		cmd := tea.Tick(refresh, func(time.Time) tea.Msg { return liveTickMsg{} })
		for id := range before {
			if !m.live.Running[id] { // it has ended: show it there without waiting
				return m, tea.Batch(cmd, m.loadPast(false))
			}
		}
		return m, cmd
	case liveTickMsg:
		return m, m.loadLive()
	case pastMsg:
		if msg.epoch == m.epoch { // or else a newer answer is on its way
			m.past, m.searching = msg.Past, false
			if m.loaded { // the first selection is among the live sessions
				m.keepSelection()
			}
		}
		if msg.planned {
			return m, tea.Tick(refreshPast, func(time.Time) tea.Msg { return pastTickMsg{} })
		}
	case pastTickMsg:
		return m, m.loadPast(true)
	case slideMsg:
		return m, m.advanceSlide(msg)
	case archivedMsg:
		return m.archived(msg)
	case Joined:
		if msg.Err != nil {
			m.message = msg.Err.Error()
		} else if msg.Quit {
			return m, tea.Quit
		}
	case tea.PasteMsg:
		if m.filtering {
			return m.search(m.filter + msg.Content)
		}
	case tea.KeyPressMsg:
		return m.press(msg)
	}
	return m, nil
}

func (m Model) press(key tea.KeyPressMsg) (Model, tea.Cmd) {
	m.message, m.lost = "", ""
	switch key.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "ctrl+g", "esc":
		if !m.filtering {
			return m, tea.Quit
		}
		m.filtering = false
		return m.search("")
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
			return m.search(string(runes[:len(runes)-1]))
		}
	default:
		switch {
		case m.filtering && key.Text != "":
			return m.search(m.filter + key.Text)
		case key.Text == "q":
			return m, tea.Quit
		case key.Text == "a":
			return m.archive()
		}
	}
	return m, nil
}

// search changes the filter. The live sessions follow at once, the others when
// the index has answered.
func (m Model) search(filter string) (Model, tea.Cmd) {
	m.filter = filter
	m.epoch++
	m.searching = true
	m.keepSelection()
	return m, m.loadPast(false)
}

// archive moves the selected session in or out of the archive.
func (m Model) archive() (Model, tea.Cmd) {
	c, ok := m.selection()
	if !ok {
		return m, nil
	}
	if !c.Ended() {
		m.message = "this session is live: C-x k ends and archives it"
		return m, nil
	}
	return m, func() tea.Msg { return archivedMsg{c, m.do.Archive(c.ID, c.Column != session.ColumnArchived)} }
}

func (m Model) archived(msg archivedMsg) (Model, tea.Cmd) {
	if msg.err != nil {
		m.message = msg.err.Error()
		return m, nil
	}
	cards := slices.Clone(m.past.Cards) // a Model is a value: leave older copies alone
	for i := range cards {
		if cards[i].ID == msg.card.ID {
			cards[i].Column = session.EndedColumn(msg.card.Column != session.ColumnArchived)
		}
	}
	m.past.Cards = cards
	m.epoch++
	if m.selected == msg.card.Key() {
		m.selected, m.id = "", "" // go on with the next card, rather than follow this one
		m.selectAt(m.column, m.row)
	}
	m.keepSelection()
	return m, m.loadPast(false)
}

// selection returns the selected card.
func (m Model) selection() (board.Card, bool) {
	for _, column := range board.Columns {
		for _, c := range m.cards(column) {
			if c.Key() == m.selected {
				return c, true
			}
		}
	}
	return board.Card{}, false
}

func (m Model) joinSelected() (Model, tea.Cmd) {
	c, ok := m.selection()
	switch {
	case !ok:
		return m, nil
	case c.Ended() && m.searching:
		m.message = "still searching, try again"
		return m, nil
	case c.Ended():
		return m, m.do.Open(c)
	case c.External:
		m.message = "started outside sy: switch to its terminal"
		return m, nil
	case c.TmuxID == "":
		m.message = "tmux does not answer; run sy doctor"
		return m, nil
	}
	return m, m.do.Open(c)
}

// cards returns the visible cards of a column.
func (m Model) cards(column session.Column) []board.Card {
	var cards []board.Card
	for _, c := range m.live.Cards {
		if c.Column == column && m.matches(c) {
			c.PRs = m.past.PRs[c.ID]
			cards = append(cards, c)
		}
	}
	for _, c := range m.past.Cards { // the index has applied the filter
		if c.Column == column && !m.live.Running[c.ID] {
			if _, ok := m.live.Elsewhere[c.ID]; ok {
				c.Detail = "maybe in a container"
			}
			cards = append(cards, c)
		}
	}
	return cards
}

// matches reports whether a live card contains every word of the filter, or was
// found by the index, which also knows the prompts.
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
			return !m.searching && c.ID != "" && slices.ContainsFunc(m.past.Cards, func(p board.Card) bool { return p.ID == c.ID })
		}
	}
	return true
}

// selectFirst selects the first other session that waits, as the most likely
// destination, or else the session the board was opened from.
func (m *Model) selectFirst() {
	m.selected = m.current
	for _, c := range m.cards(session.ColumnWaiting) {
		if c.Key() != m.current && !c.External {
			m.selected = c.Key()
			return
		}
	}
}

// keepSelection follows the selected session when it changes column, ends or is
// resumed. When it is no longer visible, the card that took its place is
// selected, unless the session comes back soon, before any key is pressed.
func (m *Model) keepSelection() {
	if m.now().Sub(m.lostAt) > comeback {
		m.lost = ""
	}
	if m.lost != "" && m.selectCard(func(c board.Card) bool { return c.ID == m.lost }) {
		m.lost = ""
		return
	}
	if m.selectCard(func(c board.Card) bool { return c.Key() == m.selected }) ||
		m.id != "" && m.selectCard(func(c board.Card) bool { return c.ID == m.id }) {
		return
	}
	if m.lost == "" {
		m.lost, m.lostAt = m.id, m.now()
	}
	if m.selectAt(m.column, m.row) {
		return
	}
	for i := range board.Columns {
		if m.selectAt(i, 0) {
			return
		}
	}
	m.selected, m.id = "", ""
}

func (m *Model) selectCard(is func(board.Card) bool) bool {
	for i, column := range board.Columns {
		if row := slices.IndexFunc(m.cards(column), is); row >= 0 {
			return m.selectAt(i, row)
		}
	}
	return false
}

func (m *Model) selectAt(column, row int) bool {
	cards := m.cards(board.Columns[column])
	if len(cards) == 0 {
		return false
	}
	m.column, m.row = column, min(max(row, 0), len(cards)-1)
	m.selected, m.id = cards[m.row].Key(), cards[m.row].ID
	return true
}

// scroll keeps the selected card visible, and moves the list no more than needed.
func (m *Model) scroll() {
	m.first = slices.Clone(m.first) // a Model is a value: leave older copies alone
	for i, column := range board.Columns {
		cards := len(m.cards(column))
		room := room(cards, m.bodyHeight())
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
