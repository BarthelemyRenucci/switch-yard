package tui

import (
	"fmt"
	"math"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/BarthelemyRenucci/switch-yard/internal/board"
	"github.com/BarthelemyRenucci/switch-yard/internal/theme"
)

const (
	refreshLimits = 3 * time.Minute // claude-swap keeps its answers that long
	highUsage     = 80              // percent, from which it stands out
	helpRoom      = 20              // cells that the limits leave to the rest of the footer
)

// limits shows how much of its five hour limit each account has used.
type limits struct {
	shown   bool
	decided bool // whether shown is a choice, or still waits for the index
	chosen  bool // on this board
	known   board.Limits
	ready   bool // whether known was ever read
	epoch   int  // changes when the answers and ticks on their way become outdated
}

type (
	limitsMsg struct {
		board.Limits
		epoch int
	}
	limitsTickMsg struct{ epoch int }
)

// decideLimits applies the choice made on an earlier board, unless the user has
// already made another one on this board.
func (m Model) decideLimits(show *bool) (Model, tea.Cmd) {
	if m.limits.decided || show == nil {
		return m, nil
	}
	m.limits.decided, m.limits.shown = true, *show
	return m, m.loadLimits()
}

func (m Model) loadLimits() tea.Cmd {
	if !m.limits.shown {
		return nil
	}
	epoch := m.limits.epoch
	return func() tea.Msg { return limitsMsg{m.do.Limits(), epoch} }
}

// LimitsChoice returns what the user chose on this board, if they did.
func (m Model) LimitsChoice() (shown, made bool) { return m.limits.shown, m.limits.chosen }

// toggleLimits forgets what was known: it may be old when shown again.
func (m Model) toggleLimits() (Model, tea.Cmd) {
	m.limits = limits{shown: !m.limits.shown, decided: true, chosen: true, epoch: m.limits.epoch + 1}
	return m, m.loadLimits()
}

func (m Model) receiveLimits(msg limitsMsg) (Model, tea.Cmd) {
	if msg.epoch != m.limits.epoch {
		return m, nil
	}
	m.limits.known, m.limits.ready = msg.Limits, true
	return m, m.after(refreshLimits, limitsTickMsg{msg.epoch})
}

// renderLimits returns the text for the right of the footer, or nothing.
func (m Model) renderLimits() string {
	known := m.limits.known
	if !m.limits.shown || m.limits.ready && known.Err == nil && len(known.Accounts) == 0 {
		return ""
	}
	parts := []string{dim.Render("5h")}
	switch {
	case !m.limits.ready:
		parts = append(parts, dim.Render("…"))
	case known.Err != nil:
		parts = append(parts, dim.Render("unknown"))
	}
	for _, a := range known.Accounts {
		number := lipgloss.NewStyle().Foreground(lipgloss.ANSIColor(theme.Account(a.Number))).Render(fmt.Sprint(a.Number))
		style, used := dim, "?"
		if a.Known {
			percent := math.Round(a.Used)
			used = fmt.Sprintf("%.0f%%", percent)
			if percent >= highUsage {
				style = alert
			}
		}
		parts = append(parts, number+" "+style.Render(used))
	}
	return strings.Join(parts, "  ")
}
