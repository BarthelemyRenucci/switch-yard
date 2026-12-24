package tui

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/BarthelemyRenucci/switch-yard/internal/board"
)

const (
	slideWait = 1500 * time.Millisecond // before the title moves, and once its end is visible
	slideStep = 150 * time.Millisecond  // for each cell
)

// slide moves the title of the selected card when it is too long for it.
type slide struct {
	key    string // of the card
	title  string
	room   int // cells for the title
	offset int // cells hidden on the left
	epoch  int // changes when the ticks on their way become outdated
}

type slideMsg struct{ epoch int }

func after(d time.Duration, msg tea.Msg) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return msg })
}

// startSlide starts again from the beginning of the title when the selection,
// its title or the room for it has changed.
func (m *Model) startSlide() tea.Cmd {
	next := slide{room: innerWidth(m.cardWidth()), epoch: m.slide.epoch}
	if c, ok := m.selection(); ok {
		next.key, next.title = c.Key(), m.title(c)
		if m.search.on {
			next.room = m.resultRoom(c)
		}
	}
	next.offset = m.slide.offset
	if next == m.slide {
		return nil
	}
	next.offset = 0
	next.epoch++
	m.slide = next
	if next.room == 0 || next.hidden() <= 0 {
		return nil
	}
	return m.after(slideWait, slideMsg{next.epoch})
}

// advanceSlide moves the title by a cell, or back to its beginning after its end.
func (m *Model) advanceSlide(msg slideMsg) tea.Cmd {
	if msg.epoch != m.slide.epoch {
		return nil
	}
	delay := slideStep
	if m.slide.offset >= m.slide.hidden() {
		m.slide.offset, delay = 0, slideWait
	} else if m.slide.offset++; m.slide.offset == m.slide.hidden() {
		delay = slideWait
	}
	return m.after(delay, msg)
}

// hidden is how many cells of the title do not fit.
func (s slide) hidden() int { return lipgloss.Width(s.title) - s.room }

// slid is the title of a card, without the cells that are hidden for now.
func (m Model) slid(c board.Card) string {
	title := m.title(c)
	if c.Key() == m.slide.key {
		title = skip(title, m.slide.offset)
	}
	return title
}

// skip removes the first cells of s. Half of a wide character becomes a space.
func skip(s string, cells int) string {
	want := max(0, lipgloss.Width(s)-cells)
	for n := cells; ; n++ {
		rest := ansi.TruncateLeft(s, n, "")
		if missing := want - lipgloss.Width(rest); missing >= 0 {
			return strings.Repeat(" ", missing) + rest
		}
	}
}
