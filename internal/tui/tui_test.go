package tui

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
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
	quit   bool
}

func newDriver(t *testing.T, current int, cards ...board.Card) *driver {
	d := &driver{t: t}
	d.m = New(nil, func(c board.Card) tea.Cmd {
		return func() tea.Msg { d.joined = append(d.joined, c.PID); return Joined{Quit: true} }
	}, current)
	d.m.now = func() time.Time { return start }
	d.send(tea.WindowSizeMsg{Width: 100, Height: 24})
	d.show(cards...)
	return d
}

func (d *driver) send(msg tea.Msg) tea.Cmd {
	next, cmd := d.m.Update(msg)
	d.m = next.(Model)
	return cmd
}

func (d *driver) show(cards ...board.Card) { d.send(loadedMsg(board.Snapshot{Cards: cards})) }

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
		msg := cmd()
		if _, ok := msg.(Joined); ok {
			if cmd = d.send(msg); cmd == nil {
				continue
			}
			msg = cmd()
		}
		_, d.quit = msg.(tea.QuitMsg)
	}
	return d
}

func (d *driver) selects(pid int) {
	d.t.Helper()
	if d.m.selected != pid {
		d.t.Errorf("selected %d, want %d", d.m.selected, pid)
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
	d.send(loadedMsg(board.Snapshot{Cards: d.m.snapshot.Cards, Err: errors.New("x")}))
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
			t.Fatalf("after %s on card %d: first is %d, want %d", step.key, d.m.selected, d.m.first[2], step.first)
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
	loads := 0
	m := New(func() board.Snapshot { loads++; return board.Snapshot{} }, nil, 0)
	msg := m.Init()()
	next, cmd := m.Update(msg)
	if loads != 1 || cmd == nil {
		t.Fatalf("%d loads, next command set: %v", loads, cmd != nil)
	}
	if _, ok := cmd().(tickMsg); !ok {
		t.Fatal("a load must be followed by a tick")
	}
	_, cmd = next.Update(tickMsg{})
	if cmd(); loads != 2 {
		t.Errorf("%d loads after the tick", loads)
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

func TestScreens(t *testing.T) {
	tests := []struct {
		name          string
		width, height int
		cards         []board.Card
		keys          []string
	}{
		{"wide", 120, 30, screenCards(), nil},
		{"80x24", 80, 24, screenCards(), nil},
		{"scrolled", 80, 24, screenCards(), []string{"C-f", "C-n", "C-n", "C-n", "C-n", "C-n"}},
		{"scrolled back", 80, 24, screenCards(), []string{"C-f", "C-n", "C-n", "C-n", "C-n", "C-p", "C-p"}},
		{"narrow", 40, 15, screenCards(), nil},
		{"search", 80, 12, screenCards(), []string{"C-s", "l", "o", "g"}},
		{"empty", 80, 6, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newDriver(t, 1, tt.cards...)
			d.send(tea.WindowSizeMsg{Width: tt.width, Height: tt.height})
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
