package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/BarthelemyRenucci/switch-yard/internal/account"
	"github.com/BarthelemyRenucci/switch-yard/internal/board"
	"github.com/BarthelemyRenucci/switch-yard/internal/theme"
)

func (d *driver) footerLine() string {
	lines := strings.Split(ansi.Strip(d.m.render()), "\n")
	return lines[len(lines)-1]
}

// run gives the answers of a command to the board.
func (d *driver) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			d.run(c)
		}
		return
	}
	d.run(d.send(msg))
}

func (d *driver) toggle() {
	d.run(d.send(tea.KeyPressMsg(tea.Key{Code: 'u', Text: "u"})))
}

func TestLimits(t *testing.T) {
	d := newDriver(t, 0, card(1, idle, "live"))
	d.limits = board.Limits{Accounts: []account.FiveHour{{Number: 1, Used: 12.4, Known: true}, {Number: 2}, {Number: 3, Used: 80, Known: true}}}
	if strings.Contains(d.footerLine(), "5h") {
		t.Errorf("got %q", d.footerLine())
	}
	cmd := d.send(pastMsg{Past: board.Past{ShowLimits: new(true)}}) // the index has no other choice
	if !strings.HasSuffix(d.footerLine(), "  5h  …") || lipgloss.Width(d.footerLine()) != 100 {
		t.Errorf("before the answer: got %q", d.footerLine())
	}
	d.run(cmd)
	if got := d.footerLine(); !strings.HasSuffix(got, "  5h  1 12%  2 ?  3 80%") || !strings.HasPrefix(got, "RET open") || lipgloss.Width(got) != 100 {
		t.Errorf("got %q", got)
	}
	if !strings.Contains(d.m.render(), alert.Render("80%")) || strings.Contains(d.m.render(), alert.Render("12%")) {
		t.Error("only a high usage stands out")
	}
	if d.delay != refreshLimits {
		t.Errorf("next reading after %v", d.delay)
	}

	d.limits = board.Limits{Err: errors.New("no cswap")}
	d.run(d.send(d.timer))
	if got := d.footerLine(); !strings.HasSuffix(got, "  5h  unknown") {
		t.Errorf("got %q", got)
	}

	d.press("C-s")
	if got := d.footerLine(); strings.Contains(got, "5h") || !strings.Contains(got, "back to the board") {
		t.Errorf("got %q", got)
	}
	d.press("C-g", "enter", "a") // a message needs the room
	if got := d.footerLine(); !strings.Contains(got, "C-x k") || strings.Contains(got, "5h") {
		t.Errorf("got %q", got)
	}
	d.press("C-n")
	d.send(tea.WindowSizeMsg{Width: 30, Height: 10})
	if got := d.footerLine(); strings.Contains(got, "5h") {
		t.Errorf("got %q", got)
	}
}

func (d *driver) chose(want bool) bool {
	shown, made := d.m.LimitsChoice()
	return made && shown == want
}

func TestLimitsChosenEarlier(t *testing.T) {
	d := newDriver(t, 0, card(1, idle, "live"))
	d.run(d.send(pastMsg{Past: board.Past{ShowLimits: new(false)}}))
	d.run(d.send(pastMsg{Past: board.Past{ShowLimits: new(true)}})) // another board has changed it since: not for this one
	if _, made := d.m.LimitsChoice(); made || d.limitReads != 0 || strings.Contains(d.footerLine(), "5h") {
		t.Errorf("made %v, %d readings, got %q", made, d.limitReads, d.footerLine())
	}
	d = newDriver(t, 0, card(1, idle, "live"))
	d.run(d.send(pastMsg{Past: board.Past{Err: errors.New("locked")}}))
	d.run(d.send(pastMsg{Past: board.Past{ShowLimits: new(false)}}))
	if d.limitReads != 0 || d.m.limits.shown {
		t.Error("an index that cannot be read decides nothing")
	}
	d = newDriver(t, 0, card(1, idle, "live"))
	d.toggle() // before the index answers
	d.send(pastMsg{Past: board.Past{ShowLimits: new(false)}})
	if !d.chose(true) {
		t.Error("the choice on this board is lost")
	}
}

func TestToggleLimits(t *testing.T) {
	d := newDriver(t, 0, card(1, idle, "live"))
	d.limits = board.Limits{Accounts: []account.FiveHour{{Number: 1, Known: true}}}
	if d.toggle(); !strings.HasSuffix(d.footerLine(), "5h  1 0%") || !d.chose(true) {
		t.Errorf("got %q", d.footerLine())
	}
	old := d.timer
	if d.toggle(); strings.Contains(d.footerLine(), "5h") || !d.chose(false) {
		t.Errorf("got %q", d.footerLine())
	}
	d.limitReads = 0
	d.run(d.send(old))
	if d.limitReads != 0 {
		t.Error("hidden limits are still read")
	}

	cmd := d.send(tea.KeyPressMsg(tea.Key{Code: 'u', Text: "u"}))
	late := limitsMsg{Limits: board.Limits{Accounts: []account.FiveHour{{Number: 7}}}, epoch: d.m.limits.epoch - 1}
	if d.send(late); !strings.HasSuffix(d.footerLine(), "5h  …") {
		t.Errorf("neither old nor late values may show: got %q", d.footerLine())
	}
	d.run(cmd)
	d.run(d.send(old))
	if d.limitReads != 1 {
		t.Errorf("%d readings: the ticks must not add up", d.limitReads)
	}
	if d.press("C-s", "u"); d.m.search.words != "u" || !d.chose(true) {
		t.Errorf("it is a letter there: words %q", d.m.search.words)
	}
}

func TestLimitsLeaveRoom(t *testing.T) {
	d := newDriver(t, 0, card(1, idle, "live"))
	d.limits = board.Limits{Accounts: []account.FiveHour{{Number: 1, Used: 100, Known: true}, {Number: 2, Used: 79.6, Known: true}}}
	d.run(d.send(pastMsg{Past: board.Past{ShowLimits: new(true)}}))
	for width := range 120 {
		d.send(tea.WindowSizeMsg{Width: width, Height: 24})
		if w := lipgloss.Width(d.footerLine()); w > width {
			t.Errorf("width %d: %d cells", width, w)
		}
	}
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	if got := d.footerLine(); !strings.Contains(got, "C-g close") || !strings.HasSuffix(got, "5h  1 100%  2 80%") {
		t.Errorf("got %q", got)
	}
	if !strings.Contains(d.m.render(), alert.Render("80%")) {
		t.Error("the color must agree with the number")
	}
	for _, n := range []int{1, 2} {
		if want := lipgloss.NewStyle().Foreground(lipgloss.ANSIColor(theme.Account(n))).Render(fmt.Sprint(n)) + " "; !strings.Contains(d.m.renderLimits(), want) {
			t.Errorf("account %d has not its color", n)
		}
	}
	healthy := d.m
	d.m.live.Err = errors.New("x")
	if got := d.footerLine(); !strings.Contains(got, "sy doctor.") || strings.Contains(got, "5h") {
		t.Errorf("got %q", got)
	}
	d.m = healthy
	d.m.past.Err = errors.New("the disk is full")
	if got := d.footerLine(); !strings.Contains(got, "disk is full") || strings.Contains(got, "5h") {
		t.Errorf("got %q", got)
	}
	d.m = healthy
	d.limits = board.Limits{}
	d.run(d.m.loadLimits())
	if got := d.footerLine(); strings.Contains(got, "5h") {
		t.Errorf("without accounts: got %q", got)
	}
}
