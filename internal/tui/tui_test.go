package tui

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/BarthelemyRenucci/switch-yard/internal/account"
	"github.com/BarthelemyRenucci/switch-yard/internal/board"
	"github.com/BarthelemyRenucci/switch-yard/internal/session"
	"github.com/BarthelemyRenucci/switch-yard/internal/theme"
)

var update = flag.Bool("update", false, "rewrite the expected screens")

var start = time.Unix(1_000_000, 0)

func card(pid int, column session.Column, title string) board.Card {
	return board.Card{PID: pid, TmuxID: fmt.Sprintf("$%d", pid), Column: column, Title: title, Repo: "app",
		Account: &account.Account{Number: 1, Email: "a@example.com"}, Since: start.Add(-3 * time.Minute)}
}

const (
	running = session.ColumnRunning
	waiting = session.ColumnWaiting
	idle    = session.ColumnIdle
)

// driver runs a model without a terminal.
type driver struct {
	t      *testing.T
	m      Model
	joined []int
	opened []string // IDs of ended sessions
	quit   bool

	past     []board.Card
	searched []string
	archived []string
	failure  error   // of Archive
	timer    tea.Msg // the last one asked for by a title that moves
	delay    time.Duration
}

func newDriver(t *testing.T, current int, cards ...board.Card) *driver {
	d := &driver{t: t}
	d.m = New(Actions{
		Past: func(words string, _ []string) board.Past {
			d.searched = append(d.searched, words)
			return board.Past{Cards: d.past}
		},
		Open: func(c board.Card) tea.Cmd {
			return func() tea.Msg {
				if c.Ended() {
					d.opened = append(d.opened, c.ID)
				} else {
					d.joined = append(d.joined, c.PID)
				}
				return Joined{Quit: true}
			}
		},
		Archive: func(id string, archived bool) error {
			d.archived = append(d.archived, fmt.Sprint(id, " ", archived))
			return d.failure
		},
	}, current)
	d.m.now = func() time.Time { return start }
	d.m.after = func(delay time.Duration, msg tea.Msg) tea.Cmd {
		d.timer, d.delay = msg, delay
		return nil
	}
	d.send(tea.WindowSizeMsg{Width: 100, Height: 24})
	d.show(cards...)
	return d
}

func (d *driver) send(msg tea.Msg) tea.Cmd {
	next, cmd := d.m.Update(msg)
	d.m = next.(Model)
	return cmd
}

func (d *driver) show(cards ...board.Card) {
	running := map[string]bool{}
	for _, c := range cards {
		running[c.ID] = true
	}
	d.send(liveMsg(board.Snapshot{Cards: cards, Running: running}))
}

func (d *driver) showPast(cards ...board.Card) {
	d.past = cards
	d.send(pastMsg{Past: board.Past{Cards: cards}, epoch: d.m.epoch})
}

func ended(id string, archived bool) board.Card {
	return board.Card{ID: id, Column: session.EndedColumn(archived), Title: "title " + id, Repo: "app", Since: start.Add(-48 * time.Hour), PRs: []int{42}}
}

func (d *driver) press(keys ...string) *driver {
	special := map[string]tea.Key{
		"enter": {Code: tea.KeyEnter}, "esc": {Code: tea.KeyEscape}, "backspace": {Code: tea.KeyBackspace},
		"up": {Code: tea.KeyUp}, "down": {Code: tea.KeyDown}, "left": {Code: tea.KeyLeft}, "right": {Code: tea.KeyRight},
	}
	for _, k := range keys {
		key, ok := special[k]
		if c, isCtrl := strings.CutPrefix(k, "C-"); isCtrl {
			key = tea.Key{Code: rune(c[0]), Mod: tea.ModCtrl}
		} else if !ok {
			key = tea.Key{Code: []rune(k)[0], Text: k}
		}
		cmd := d.send(tea.KeyPressMsg(key))
		if cmd == nil {
			continue
		}
		for cmd != nil && !d.quit {
			msg := cmd()
			_, d.quit = msg.(tea.QuitMsg)
			cmd = d.send(msg)
		}
	}
	return d
}

func (d *driver) selects(pid int) {
	d.t.Helper()
	want := ""
	if pid != 0 {
		want = board.LiveKey(pid)
	}
	d.selectsKey(want)
}

func (d *driver) selectsKey(want string) {
	d.t.Helper()
	if d.m.selected != want {
		d.t.Errorf("selected %q, want %q", d.m.selected, want)
	}
}

func TestFirstSelection(t *testing.T) {
	external := card(4, waiting, "external")
	external.TmuxID, external.External = "", true
	tests := map[string]struct {
		cards []board.Card
		want  int
	}{
		"another that waits":     {[]board.Card{external, card(1, waiting, ""), card(2, waiting, ""), card(3, idle, "")}, 2},
		"else the current one":   {[]board.Card{card(3, running, ""), external, card(1, idle, "")}, 1},
		"else the first":         {[]board.Card{card(3, idle, ""), card(5, idle, "")}, 3},
		"nothing without a card": {nil, 0},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) { newDriver(t, 1, tt.cards...).selects(tt.want) })
	}
}

func TestMove(t *testing.T) {
	cards := []board.Card{card(1, running, ""), card(2, running, ""), card(3, running, ""), card(4, idle, ""), card(5, idle, "")}
	for _, tt := range []struct {
		keys string
		want int
	}{
		{"C-n", 2}, {"C-n C-n C-n C-n", 3}, {"C-p", 1}, {"C-n C-p", 1},
		{"C-f", 4}, {"C-n C-n C-f", 5}, {"C-f C-f", 4}, {"C-f C-b", 1}, {"C-b", 1},
		{"down", 2}, {"down up", 1}, {"right", 4}, {"right left", 1},
	} {
		newDriver(t, 1, cards...).press(strings.Fields(tt.keys)...).selects(tt.want)
	}
}

func TestSelectionFollowsTheSession(t *testing.T) {
	d := newDriver(t, 0, card(1, running, ""), card(2, running, ""), card(3, running, ""))
	d.press("C-n").selects(2)
	d.show(card(1, running, ""), card(3, running, ""), card(2, waiting, ""))
	d.selects(2)
	d.press("C-b").selects(1)

	// A session that ends leaves the selection to its neighbor.
	d.press("C-n").selects(3)
	d.show(card(1, running, ""), card(2, waiting, ""))
	d.selects(1)
	d.show(card(1, running, ""), card(4, running, ""), card(5, running, ""))
	d.press("C-n").selects(4)
	d.show(card(1, running, ""), card(5, running, ""))
	d.selects(5)
	d.show(card(2, waiting, ""))
	d.selects(2)
	d.show()
	d.selects(0)
	d.press("enter", "C-n", "C-f")
	if len(d.joined) > 0 {
		t.Error("joined a session that does not exist")
	}
	d.show(card(9, idle, ""))
	d.selects(9)
}

func TestJoin(t *testing.T) {
	d := newDriver(t, 1, card(1, running, ""), card(2, running, "")).press("C-n", "enter")
	if len(d.joined) != 1 || d.joined[0] != 2 || !d.quit {
		t.Errorf("joined %v, quit %v", d.joined, d.quit)
	}

	external := card(3, idle, "")
	external.TmuxID, external.External = "", true
	d = newDriver(t, 0, external).press("enter")
	if len(d.joined) != 0 || d.quit || !strings.Contains(d.m.render(), "outside sy") {
		t.Errorf("external: joined %v\n%s", d.joined, d.m.render())
	}
	if d.press("C-n"); strings.Contains(d.m.render(), "outside sy") {
		t.Error("the message must go away")
	}
}

func TestJoinWithoutTmux(t *testing.T) {
	lost := card(1, idle, "")
	lost.TmuxID = ""
	d := newDriver(t, 0, lost).press("enter")
	if s := d.m.render(); len(d.joined) != 0 || strings.Contains(s, "outside sy") || !strings.Contains(s, "sy doctor") {
		t.Errorf("joined %v\n%s", d.joined, s)
	}
}

func TestReadErrorIsMentioned(t *testing.T) {
	d := newDriver(t, 0, card(1, idle, "kept"))
	if strings.Contains(d.m.render(), "sy doctor") {
		t.Error("no error to mention")
	}
	d.send(liveMsg(board.Snapshot{Cards: d.m.live.Cards, Err: errors.New("x")}))
	if s := d.m.render(); !strings.Contains(s, "sy doctor") || !strings.Contains(s, "kept") {
		t.Errorf("got\n%s", s)
	}
}

func TestColors(t *testing.T) {
	a, b := card(1, idle, "one"), card(2, idle, "two")
	b.Account, b.Repo = &account.Account{Number: 2, Email: "b\x1b@example.com"}, "site"
	line := func(screen, content string) string {
		t.Helper()
		for l := range strings.Lines(screen) {
			if strings.Contains(l, content) {
				return l
			}
		}
		t.Fatalf("%q is not on screen", content)
		return ""
	}
	d := newDriver(t, 1, a, b)
	screen := d.m.render()
	for content, want := range map[string]string{
		"one":          "48;5;237",
		"1 a@example":  fmt.Sprintf("38;5;%d", theme.Account(1)),
		"2 b @example": fmt.Sprintf("38;5;%d", theme.Account(2)),
		"● app":        fmt.Sprintf("38;5;%d", theme.Repo("app")),
		"● site":       fmt.Sprintf("38;5;%d", theme.Repo("site")),
	} {
		if got := line(screen, content); !strings.Contains(got, want) {
			t.Errorf("%q: no color %s in %q", content, want, got)
		}
	}
	if strings.Contains(line(screen, "two"), "48;5;237") {
		t.Error("a card that is not selected is highlighted")
	}
}

func TestScrollMovesNoMoreThanNeeded(t *testing.T) {
	var cards []board.Card
	for i := range 8 {
		cards = append(cards, card(i+1, idle, fmt.Sprintf("card %d", i+1)))
	}
	d := newDriver(t, 1, cards...) // 4 cards fit
	for _, step := range []struct {
		key   string
		first int
	}{{"C-n", 0}, {"C-n", 0}, {"C-n", 0}, {"C-n", 1}, {"C-n", 2}, {"C-p", 2}, {"C-p", 2}, {"C-p", 2}, {"C-p", 1}} {
		if d.press(step.key); d.m.first[2] != step.first {
			t.Fatalf("after %s on card %s: first is %d, want %d", step.key, d.m.selected, d.m.first[2], step.first)
		}
	}
	d.show(cards[:3]...)
	if d.m.first[2] != 0 {
		t.Error("a short list must not stay scrolled")
	}
}

func TestShorten(t *testing.T) {
	for _, tt := range []struct {
		in    string
		width int
		want  string
	}{
		{"app", 5, "app"}, {"portal:fix-login", 11, "porta…login"}, {"portal:fix-login", 3, "po…"}, {"日本語日本語", 7, "日…語"},
	} {
		if got := shorten(tt.in, tt.width); got != tt.want {
			t.Errorf("%s at %d: got %q, want %q", tt.in, tt.width, got, tt.want)
		}
	}
	for _, s := range []string{"日本語日本語", "a日本語b日本語", "👩‍💻 portal 👩‍💻👩‍💻"} {
		for width := range 20 {
			if got := shorten(s, width); lipgloss.Width(got) > width {
				t.Errorf("%s at %d: %q is too wide", s, width, got)
			}
		}
	}
}

func TestJoinOutcomes(t *testing.T) {
	d := newDriver(t, 0, card(1, idle, ""))
	if cmd := d.send(Joined{Err: errors.New("it has\x1b ended"), Quit: true}); cmd != nil {
		t.Error("a failure must keep the board open")
	}
	if s := ansi.Strip(d.m.render()); !strings.Contains(s, "it has  ended") {
		t.Errorf("got\n%s", s)
	}
	if cmd := d.send(Joined{}); cmd != nil {
		t.Error("coming back from a session must keep the board open")
	}
}

func TestClose(t *testing.T) {
	for _, key := range []string{"C-g", "esc", "q", "C-c"} {
		if d := newDriver(t, 0, card(1, idle, "")).press(key); !d.quit {
			t.Errorf("%s does not close", key)
		}
	}
}

func TestFilter(t *testing.T) {
	other := card(3, idle, "Écrire la doc")
	other.Repo, other.Branch, other.Account = "site", "quick", &account.Account{Number: 2, Email: "b@example.com"}
	cards := []board.Card{card(1, running, "Fix login"), card(2, running, "Add login test"), other}
	visible := func(d *driver) (n int) {
		for _, c := range board.Columns {
			n += len(d.m.cards(c))
		}
		return n
	}
	for filter, want := range map[string]int{"login": 2, "LOGIN test": 1, "site": 1, "quick": 1, "b@ex": 1, "écrire": 1, "zzz": 0, "  ": 3} {
		d := newDriver(t, 0, cards...).press("C-s").press(strings.Split(filter, "")...)
		if got := visible(d); got != want || d.quit {
			t.Errorf("%q: %d cards, want %d", filter, got, want)
		}
	}

	d := newDriver(t, 0, cards...).press("C-s", "s", "i", "t")
	d.selects(3)
	d.show(cards...) // a refresh keeps the filter
	if visible(d) != 1 || !strings.Contains(d.m.render(), "Search: sit") {
		t.Errorf("got\n%s", d.m.render())
	}
	d.press("x", "backspace").selects(3)
	d.send(tea.PasteMsg{Content: "e\x1b"})
	if !strings.Contains(d.m.render(), "Search: site ") {
		t.Errorf("paste: got\n%s", d.m.render())
	}
	d.press("backspace")
	if d.press("C-g"); d.quit || visible(d) != 3 {
		t.Error("the first C-g must only leave the search")
	}
	d.selects(3)
	if d.press("C-s", "a", "d", "d", "enter"); len(d.joined) != 1 || d.joined[0] != 2 {
		t.Errorf("joined %v, want 2", d.joined)
	}
}

func TestRefreshGoesOn(t *testing.T) {
	live, past := 0, 0
	m := New(Actions{
		Live: func() board.Snapshot {
			live++
			return board.Snapshot{Cards: []board.Card{{ID: "x", PID: 1}}, Running: map[string]bool{"x": true}}
		},
		Past: func(_ string, ids []string) board.Past {
			if past++; past > 1 && !slices.Equal(ids, []string{"x"}) {
				t.Errorf("asked for the pull requests of %q", ids)
			}
			return board.Past{}
		},
	}, 0)
	batch, ok := m.Init()().(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatal("both kinds of sessions must load apart")
	}
	for _, load := range batch {
		next, cmd := m.Update(load())
		m = next.(Model)
		if cmd == nil {
			t.Fatal("a load must be followed by a tick")
		}
		next, cmd = m.Update(cmd())
		m = next.(Model)
		cmd()
	}
	if live != 2 || past != 2 {
		t.Errorf("%d and %d loads, want 2 of each", live, past)
	}
}

func TestEndedSessions(t *testing.T) {
	d := newDriver(t, 0, card(1, idle, "live"))
	d.send(tea.WindowSizeMsg{Width: 140, Height: 24})
	d.showPast(ended("a", false), ended("b", false), ended("c", false), ended("z", true))
	d.selects(1)
	screen := ansi.Strip(d.m.render())
	if !strings.Contains(screen, "2d · #42") || strings.Contains(screen, "title z") {
		t.Errorf("the archive must stay closed:\n%s", screen)
	}
	d.press("C-f").selectsKey("a")
	d.press("C-f").selectsKey("z")
	if screen = ansi.Strip(d.m.render()); !strings.Contains(screen, "title z") {
		t.Errorf("the archive must open:\n%s", screen)
	}
	d.press("C-b", "C-n", "enter")
	if !slices.Equal(d.opened, []string{"b"}) || !d.quit {
		t.Errorf("opened %q", d.opened)
	}
}

// A session that is resumed, or runs somewhere, is not shown twice.
func TestRunningSessionIsNotEnded(t *testing.T) {
	again := card(1, idle, "live")
	again.ID = "a"
	d := newDriver(t, 0, again)
	d.showPast(ended("a", false), ended("b", false))
	if got := d.m.cards(session.ColumnDone); len(got) != 1 || got[0].ID != "b" {
		t.Errorf("got %+v", got)
	}
	// When it ends, the past is read again at once.
	d.searched = nil
	next, cmd := d.m.Update(liveMsg(board.Snapshot{Running: map[string]bool{}}))
	d.m = next.(Model)
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) != 2 {
		t.Fatal("want a tick and a reading of the past")
	}
	if batch[1](); len(d.searched) != 1 {
		t.Error("the past was not read")
	}
}

func TestArchive(t *testing.T) {
	d := newDriver(t, 0, card(1, idle, "live"))
	d.past = []board.Card{ended("a", false), ended("b", false), ended("c", false), ended("z", true)}
	d.showPast(d.past...)
	if d.press("a"); len(d.archived) > 0 || !strings.Contains(d.m.render(), "C-x k") {
		t.Errorf("a live session cannot be archived: %q", d.archived)
	}
	d.press("C-f", "C-n")
	d.past = []board.Card{ended("a", false), ended("c", false), ended("b", true), ended("z", true)}
	d.press("a").selectsKey("c") // the next one, to archive several in a row
	d.failure = errors.New("disk is full")
	if d.press("a").selectsKey("c"); !strings.Contains(d.m.render(), "disk is full") {
		t.Error("the failure is not shown")
	}
	d.failure = nil
	d.past = []board.Card{ended("a", false), ended("c", false), ended("b", false), ended("z", true)}
	d.press("C-f", "C-p").selectsKey("b")
	d.press("a").selectsKey("z")
	if want := []string{"b true", "c true", "b false"}; !slices.Equal(d.archived, want) {
		t.Errorf("got %q, want %q", d.archived, want)
	}
	// While searching, it is a letter.
	if d.press("C-s", "a"); len(d.archived) != 3 || d.m.filter != "a" {
		t.Errorf("archived %q, filter %q", d.archived, d.m.filter)
	}
}

func TestSearchAsksTheIndex(t *testing.T) {
	d := newDriver(t, 0, card(1, idle, "live"))
	d.showPast(ended("a", false))
	d.past = []board.Card{ended("found", true)}
	d.searched = nil
	d.press("C-s", "x", " ", "y", "backspace")
	if want := []string{"x", "x", "x y", "x"}; !slices.Equal(d.searched, want) {
		t.Errorf("asked %q, want %q", d.searched, want)
	}
	d.selectsKey("found")
	if screen := ansi.Strip(d.m.render()); !strings.Contains(screen, "title found") {
		t.Errorf("a search opens the archive:\n%s", screen)
	}
	// A late answer to an earlier search is ignored.
	d.send(pastMsg{Past: board.Past{Cards: []board.Card{ended("late", false)}}, epoch: d.m.epoch - 1})
	d.selectsKey("found")
}

// Until the index answers, the ended sessions are those of the previous search.
func TestNothingOldOpensWhileSearching(t *testing.T) {
	d := newDriver(t, 0)
	d.showPast(ended("old", false))
	d.send(tea.KeyPressMsg(tea.Key{Code: 's', Mod: tea.ModCtrl}))
	d.send(tea.KeyPressMsg(tea.Key{Code: 'x', Text: "x"})) // the answer is on its way
	if d.press("enter"); len(d.opened) > 0 || !strings.Contains(d.m.render(), "still searching") {
		t.Errorf("opened %q", d.opened)
	}
	d.showPast(ended("new", false))
	if d.press("enter"); !slices.Equal(d.opened, []string{"new"}) {
		t.Errorf("opened %q", d.opened)
	}
}

// The index knows the prompts of a live session too, unlike its card.
func TestSearchFindsLiveSessionsThroughTheIndex(t *testing.T) {
	found, other := card(1, idle, "live"), card(2, idle, "other")
	found.ID, other.ID = "a", "b"
	d := newDriver(t, 0, found, other)
	d.past = []board.Card{ended("a", false)}
	d.press("C-s", "z")
	if got := d.m.cards(idle); len(got) != 1 || got[0].ID != "a" {
		t.Errorf("got %+v", got)
	}
}

func TestSelectionFollowsTheSessionAcrossItsEnd(t *testing.T) {
	a, b := card(1, idle, "a"), card(2, idle, "b")
	a.ID, b.ID = "a", "b"
	d := newDriver(t, 1, a, b)
	d.selects(1)
	d.show(b) // it has ended, and the index has not told yet
	d.selects(2)
	d.showPast(ended("a", false))
	d.selectsKey("a")
	again := card(3, running, "a")
	again.ID = "a"
	d.show(b, again) // resumed
	d.selects(3)
	// Much later, the user would not expect the selection to move.
	d.showPast()
	d.show(b)
	d.m.now = func() time.Time { return start.Add(2 * comeback) }
	d.show(b, again)
	d.selects(2)
	d.press("C-b").selects(3)
	// A key means that the user goes on from the card that took its place.
	d.showPast()
	d.show(b)
	d.press("C-n")
	d.showPast(ended("a", false))
	d.selects(2)
}

// A refresh that began before the session was archived must not undo it.
func TestOldRefreshDoesNotUndoArchiving(t *testing.T) {
	d := newDriver(t, 0, card(1, idle, "live"))
	d.showPast(ended("a", false), ended("b", false))
	before := d.m.epoch
	d.press("C-f")
	d.past = []board.Card{ended("a", true), ended("b", false)}
	d.searched = nil
	if d.press("a"); len(d.searched) != 1 {
		t.Errorf("the past was read %d times, want once", len(d.searched))
	}
	d.send(pastMsg{Past: board.Past{Cards: []board.Card{ended("a", false), ended("b", false)}}, epoch: before})
	if got := d.m.cards(session.ColumnArchived); len(got) != 1 {
		t.Errorf("got %+v", got)
	}
}

func TestFirstSelectionIsLive(t *testing.T) {
	d := newDriver(t, 0)
	d.m = New(d.m.do, 0)
	d.send(tea.WindowSizeMsg{Width: 140, Height: 24})
	d.showPast(ended("a", false))
	d.show(card(1, idle, "live"))
	d.selects(1)
}

func TestLeftoverOfAContainerIsShown(t *testing.T) {
	d := newDriver(t, 0)
	d.send(liveMsg(board.Snapshot{Elsewhere: map[string]string{"a": "/file"}}))
	d.showPast(ended("a", false))
	if screen := ansi.Strip(d.m.render()); !strings.Contains(screen, "maybe in a container") {
		t.Errorf("got\n%s", screen)
	}
}

func TestHeaderKeepsTheNumbers(t *testing.T) {
	d := newDriver(t, 0, card(1, idle, "live"))
	d.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	d.send(pastMsg{Past: board.Past{Cards: []board.Card{ended("a", true)}, More: map[session.Column]bool{session.ColumnArchived: true}}})
	if head, _, _ := strings.Cut(ansi.Strip(d.m.render()), "\n"); !strings.Contains(head, "› ARCH 1+") {
		t.Errorf("got %q", head)
	}
}

func TestSummaryOfTheSelectedSession(t *testing.T) {
	d := newDriver(t, 0, card(1, idle, "live"))
	d.send(tea.WindowSizeMsg{Width: 60, Height: 24})
	a, b := ended("a", false), ended("b", false)
	a.Summary = strings.Repeat("Many words. ", 40)
	d.showPast(a, b)
	height := func() int { return strings.Count(d.m.render(), "\n") + 1 }
	lines := func() []string { return strings.Split(ansi.Strip(d.m.render()), "\n") }
	if height() != 24 || strings.Contains(d.m.render(), "Many words") {
		t.Errorf("%d lines:\n%s", height(), d.m.render())
	}
	d.press("C-f").selectsKey("a")
	if l := lines(); height() != 24 || !strings.HasPrefix(l[20], "Many words.") || !strings.HasSuffix(l[22], "…") {
		t.Errorf("%d lines:\n%s", height(), strings.Join(l, "\n"))
	}
	if d.press("C-n"); height() != 24 || strings.Contains(d.m.render(), "Many words") {
		t.Errorf("%d lines:\n%s", height(), d.m.render())
	}
	d.press("C-p")
	d.send(tea.WindowSizeMsg{Width: 60, Height: 12}) // no room
	if height() != 12 || strings.Contains(d.m.render(), "Many words") {
		t.Errorf("%d lines:\n%s", height(), d.m.render())
	}
}

func TestPastErrorIsShown(t *testing.T) {
	d := newDriver(t, 0, card(1, idle, "live"))
	d.send(pastMsg{Past: board.Past{Err: errors.New("disk\x1b is full")}})
	if screen := ansi.Strip(d.m.render()); !strings.Contains(screen, "Past sessions: disk  is full") {
		t.Errorf("got\n%s", screen)
	}
}

func screenCards() []board.Card {
	long := card(2, waiting, "Refactor the 日本語 parser and everything that depends on it 👩‍💻 today")
	long.Repo, long.Branch, long.Detail = "a-repository-with-a-long-name:worktree", "feature/also-long", "permission prompt"
	long.Account = &account.Account{Number: 2, Email: "someone.with.a.long.name@example.com"}
	external := card(3, waiting, "")
	external.TmuxID, external.External, external.Account, external.Since = "", true, nil, start.Add(-50*time.Hour)
	cards := []board.Card{card(1, running, "Fix login"), long, external}
	for i := range 6 {
		c := card(10+i, idle, fmt.Sprintf("Idle %d", i))
		c.Branch, c.Since = "main", start.Add(-time.Duration(i)*time.Hour)
		cards = append(cards, c)
	}
	return cards
}

func pastCards() []board.Card {
	gone := ended("gone", false)
	gone.Detail = "directory is gone"
	return []board.Card{ended("done", false), gone, ended("shelved", true)}
}

func TestScreens(t *testing.T) {
	tests := []struct {
		name          string
		width, height int
		cards         []board.Card
		keys          []string
		past          []board.Card
	}{
		{"wide", 120, 30, screenCards(), nil, nil},
		{"80x24", 80, 24, screenCards(), nil, nil},
		{"scrolled", 80, 24, screenCards(), []string{"C-f", "C-n", "C-n", "C-n", "C-n", "C-n"}, nil},
		{"scrolled back", 80, 24, screenCards(), []string{"C-f", "C-n", "C-n", "C-n", "C-n", "C-p", "C-p"}, nil},
		{"narrow", 40, 15, screenCards(), nil, nil},
		{"search", 80, 12, screenCards(), []string{"C-s", "l", "o", "g"}, nil},
		{"empty", 80, 6, nil, nil, nil},
		{"search in the archive", 140, 12, screenCards(), []string{"C-s", "l", "o", "g"}, pastCards()},
		{"all columns", 140, 12, screenCards(), []string{"C-f", "C-f", "C-f", "C-f"}, pastCards()},
		{"done", 80, 12, screenCards(), []string{"C-f", "C-f", "C-f"}, pastCards()},
		{"past only", 80, 8, nil, nil, pastCards()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newDriver(t, 1, tt.cards...)
			d.send(tea.WindowSizeMsg{Width: tt.width, Height: tt.height})
			d.showPast(tt.past...)
			d.press(tt.keys...)
			got := ansi.Strip(d.m.render())
			path := filepath.Join("testdata", tt.name+".txt")
			if *update {
				if err := os.WriteFile(path, []byte(got+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got+"\n" != string(want) {
				t.Errorf("got\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// Whatever the size, the screen fits and the selected card is on it.
func TestEverySizeFits(t *testing.T) {
	for width := 0; width <= 130; width += 7 {
		for height := range 32 {
			d := newDriver(t, 1, screenCards()...)
			d.send(tea.WindowSizeMsg{Width: width, Height: height})
			d.showPast(pastCards()...)
			d.press("C-f", "C-n", "C-n", "C-n")
			screen := d.m.render()
			if screen == "" {
				continue
			}
			lines := strings.Split(screen, "\n")
			if len(lines) != height {
				t.Fatalf("%dx%d: %d lines", width, height, len(lines))
			}
			for _, line := range lines {
				if w := lipgloss.Width(line); w > width {
					t.Fatalf("%dx%d: a line takes %d cells: %q", width, height, w, line)
				}
			}
			if !strings.Contains(screen, "█") {
				t.Fatalf("%dx%d: the selection is not visible", width, height)
			}
		}
	}
}

func TestAge(t *testing.T) {
	for d, want := range map[time.Duration]string{
		-time.Second: "now", 59 * time.Second: "now", time.Minute: "1m", 59 * time.Minute: "59m",
		time.Hour: "1h", 23 * time.Hour: "23h", 49 * time.Hour: "2d",
	} {
		if got := age(d); got != want {
			t.Errorf("%v: got %s, want %s", d, got, want)
		}
	}
}
