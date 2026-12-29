package tui

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/BarthelemyRenucci/switch-yard/internal/account"
	"github.com/BarthelemyRenucci/switch-yard/internal/board"
)

func (d *driver) results() string {
	var all []string
	for _, c := range d.m.results() {
		all = append(all, c.Key())
	}
	return strings.Join(all, ", ")
}

func (d *driver) finds(want string) {
	d.t.Helper()
	if d.m.search.selected != want {
		d.t.Errorf("selected %q, want %q among %s", d.m.search.selected, want, d.results())
	}
}

func TestSearchOfLiveSessions(t *testing.T) {
	other := card(3, waiting, "Écrire la doc")
	other.Detail = "permission prompt"
	other.Repo, other.Branch, other.Account = "site", "quick", &account.Account{Number: 2, Email: "b@example.com"}
	cards := []board.Card{card(1, running, "Fix login"), card(2, idle, "Add login test"), other}
	for words, want := range map[string]string{
		"": "pid 3, pid 1, pid 2", "  ": "pid 3, pid 1, pid 2", // the one that waits first
		"login": "pid 1, pid 2", "LOGIN test": "pid 2", "site": "pid 3", "quick": "pid 3", "permission": "pid 3", "b@ex": "pid 3", "écrire": "pid 3", "zzz": "",
	} {
		d := newDriver(t, 0, cards...).press("C-s").press(strings.Split(words, "")...)
		if got := d.results(); got != want || d.quit {
			t.Errorf("%q: got %s, want %s", words, got, want)
		}
	}
}

func TestSearchKeys(t *testing.T) {
	d := newDriver(t, 1, card(1, running, "Fix login"), card(2, idle, "Site"))
	d.selects(1)
	d.press("C-s", "s", "i", "t")
	d.show(card(1, running, "Fix login"), card(2, idle, "Site"))
	if d.finds("pid 2"); !strings.Contains(d.m.render(), "sit█") {
		t.Errorf("got\n%s", d.m.render())
	}
	d.press("x", "backspace", "C-f", "C-b")
	d.send(tea.PasteMsg{Content: "e\x1b"})
	if !strings.Contains(ansi.Strip(d.m.render()), "Search: site █") {
		t.Errorf("paste: got\n%s", d.m.render())
	}
	if d.press("C-g"); d.quit || d.m.search.on {
		t.Error("the first C-g must only leave the search")
	}
	d.selects(1) // as before
	d.press("C-s")
	if d.m.search.words != "" {
		t.Errorf("got %q", d.m.search.words)
	}
	if d.press("q", "backspace", "a", "d", "backspace", "backspace", "s", "enter"); !slices.Equal(d.joined, []int{2}) {
		t.Errorf("joined %v", d.joined)
	}
	if d = newDriver(t, 0).press("C-s", "C-c"); !d.quit {
		t.Error("C-c always quits")
	}
}

func TestSearchAsksTheIndex(t *testing.T) {
	d := newDriver(t, 0, card(1, idle, "live"))
	d.found = []board.Card{ended("best", true), ended("next", false)}
	d.press("C-s", "z", " ", "w", "backspace")
	if want := []string{"", "z", "z", "z w", "z"}; !slices.Equal(d.searched, want) {
		t.Errorf("asked %q, want %q", d.searched, want)
	}
	if d.finds("best"); d.results() != "best, next" {
		t.Errorf("the order of the index is lost: %s", d.results())
	}
	// A late answer to an earlier search is ignored.
	d.send(foundMsg{Found: board.Found{Cards: []board.Card{ended("late", false)}}, epoch: d.m.search.epoch - 1})
	d.finds("best")
	d.reads = 0
	if d.press("C-g"); d.reads != 1 {
		t.Error("the board may be outdated")
	}
	d.send(foundMsg{Found: board.Found{Cards: d.found}, epoch: d.m.search.epoch - 1})
	if len(d.m.search.found.Cards) != 0 {
		t.Error("an answer came after the search")
	}
}

// Until the index answers, the ended sessions are those of the previous search.
func TestNothingOldOpensWhileSearching(t *testing.T) {
	answer := func(d *driver, cards ...board.Card) {
		cmd := d.send(foundMsg{Found: board.Found{Cards: cards}, epoch: d.m.search.epoch})
		if cmd != nil {
			d.send(cmd())
		}
	}
	early := func() *driver {
		d := newDriver(t, 0)
		d.found = []board.Card{ended("old", false)}
		d.press("C-s")
		d.send(tea.KeyPressMsg(tea.Key{Code: 'x', Text: "x"})) // the answer is on its way
		if screen := d.m.render(); !strings.Contains(screen, "searching…") || !strings.Contains(screen, "title old") {
			t.Errorf("got\n%s", screen)
		}
		if d.press("enter"); len(d.opened) > 0 {
			t.Errorf("opened %q", d.opened)
		}
		return d
	}
	d := early()
	d.send(foundMsg{Found: board.Found{Cards: d.found}, epoch: d.m.search.epoch - 1})
	if len(d.opened) > 0 {
		t.Error("this answers other words")
	}
	if answer(d, ended("old", false), ended("new", false)); !slices.Equal(d.opened, []string{"old"}) {
		t.Errorf("opened %q", d.opened)
	}
	if answer(d, ended("old", false)); len(d.opened) != 1 {
		t.Error("it must open once")
	}

	d = early()
	if answer(d, ended("new", false)); len(d.opened) > 0 || !strings.Contains(d.m.render(), "press RET again") {
		t.Errorf("opened %q:\n%s", d.opened, d.m.render())
	}
	if d.press("enter"); !slices.Equal(d.opened, []string{"new"}) {
		t.Errorf("opened %q", d.opened)
	}

	for name, change := range map[string]func(*driver){
		"key":   func(d *driver) { d.press("C-n") },
		"paste": func(d *driver) { d.send(tea.PasteMsg{Content: "more"}) },
	} {
		d = early()
		change(d)
		if answer(d, ended("old", false)); len(d.opened) > 0 {
			t.Errorf("after a %s: opened %q", name, d.opened)
		}
	}

	// An answer to a search that was left.
	d = early()
	old := d.m.search.epoch
	d.press("C-g")
	d.send(tea.KeyPressMsg(tea.Key{Code: 's', Mod: tea.ModCtrl}))
	d.send(tea.KeyPressMsg(tea.Key{Code: 'x', Text: "x"}))
	d.send(foundMsg{Found: board.Found{Cards: []board.Card{ended("old", false)}}, epoch: old})
	if !d.m.search.pending || strings.Contains(d.m.render(), "No session") {
		t.Errorf("got\n%s", d.m.render())
	}

	d = early()
	d.send(foundMsg{Found: board.Found{Err: errors.New("disk is full")}, epoch: d.m.search.epoch})
	if !strings.Contains(d.m.render(), "disk is full") {
		t.Errorf("got\n%s", d.m.render())
	}
}

// The index knows the prompts and the summary of a live session, unlike its card.
func TestSearchFindsLiveSessionsThroughTheIndex(t *testing.T) {
	live, other := card(1, idle, "live"), card(2, idle, "other")
	live.ID, other.ID = "a", "b"
	d := newDriver(t, 0, live, other)
	past := ended("a", false)
	past.Summary, past.Keywords = "What it did.", []string{"alpha"}
	d.found = []board.Card{ended("c", false), past}
	d.press("C-s", "z")
	if got := d.results(); got != "pid 1, c" {
		t.Errorf("got %s", got)
	}
	if screen := d.m.render(); !strings.Contains(screen, "What it did.") || !strings.Contains(screen, "alpha") || !strings.Contains(screen, "#42") {
		t.Errorf("got\n%s", screen)
	}
	d.send(tea.KeyPressMsg(tea.Key{Code: 'y', Text: "y"}))
	if got := d.results(); got != "c" {
		t.Errorf("found is the answer to other words: got %s", got)
	}
}

func TestSelectionInTheResults(t *testing.T) {
	a := card(1, idle, "a")
	a.ID = "a"
	d := newDriver(t, 0, a)
	d.found = []board.Card{ended("x", false), ended("y", false)}
	d.press("C-s", "C-p").finds("pid 1")
	d.press("C-n", "C-n", "C-n").finds("y")
	refresh := func(cards ...board.Card) {
		d.send(foundMsg{Found: board.Found{Cards: cards}, epoch: d.m.search.epoch})
	}
	refresh(ended("z", false), ended("y", false), ended("x", false))
	d.finds("y")
	refresh(ended("z", false)) // it is gone: the one that took its place
	d.finds("z")
	d.press("C-p").finds("pid 1")
	d.show() // the session ends
	refresh(ended("z", false), ended("a", false))
	d.finds("z")
	d.press("C-n").finds("a")
	again := card(5, running, "a")
	again.ID = "a"
	d.show(again) // resumed: same session, other key
	d.finds("pid 5")
	d.press("C-n").finds("z")
	d.press("z") // other words: from the best match again
	d.finds("x")
	refresh(ended("best", false), ended("x", false))
	d.finds("x") // the same words: RET must open what the user has just read
}

// The one that starts to wait goes first, but the user may be about to press RET.
func TestFirstResultStaysSelected(t *testing.T) {
	d := newDriver(t, 0, card(1, idle, "a"), card(2, running, "b"))
	d.press("C-s").finds("pid 2")
	d.show(card(1, waiting, "a"), card(2, running, "b"))
	if d.finds("pid 2"); d.results() != "pid 1, pid 2" {
		t.Errorf("got %s", d.results())
	}
}

func TestBoardFollowsASessionThatEndsDuringASearch(t *testing.T) {
	a, b := card(1, idle, "a"), card(2, idle, "b")
	a.ID, b.ID = "a", "b"
	d := newDriver(t, 1, a, b)
	d.selects(1)
	d.press("C-s")
	d.past, d.found = []board.Card{ended("a", false)}, []board.Card{ended("a", false)}
	d.searched, d.reads = nil, 0
	batch, _ := d.send(liveMsg(board.Snapshot{Cards: []board.Card{b}, Running: map[string]bool{"b": true}}))().(tea.BatchMsg)
	if len(batch) != 3 {
		t.Fatalf("%d commands, want a tick and both lists", len(batch))
	}
	for _, cmd := range batch[1:] {
		d.send(cmd())
	}
	if d.reads != 1 || len(d.searched) != 1 || d.results() != "pid 2, a" {
		t.Errorf("%d and %d readings, results %s", d.reads, len(d.searched), d.results())
	}
	d.press("C-g").selectsKey("a")
}

func TestNothingOpensBeforeTheFirstScreen(t *testing.T) {
	d := newDriver(t, 0)
	d.m.loaded = false
	d.found = []board.Card{ended("a", false)}
	if d.press("C-s", "x", "enter"); d.m.render() != "" || len(d.opened) > 0 {
		t.Errorf("opened %q", d.opened)
	}
	d.show(card(1, idle, "x"))
	if d.finds("pid 1"); d.m.search.row != 0 {
		t.Errorf("the first screen selects row %d", d.m.search.row)
	}
}

func TestResultShowsRepositoryAndAccount(t *testing.T) {
	d := newDriver(t, 0)
	d.send(tea.WindowSizeMsg{Width: 40, Height: 12})
	c := ended("a", false)
	c.Repo, c.Account = strings.Repeat("long", 20), &account.Account{Number: 2, Email: "b\x1b@example.com"}
	d.found = []board.Card{c}
	if screen := ansi.Strip(d.press("C-s").m.render()); !strings.Contains(screen, "● longlo") || !strings.Contains(screen, "   2 b @example") {
		t.Errorf("got\n%s", screen)
	}
}

// The planned refresh goes on, for the list as for the board.
func TestSearchRefreshes(t *testing.T) {
	d := newDriver(t, 0, card(1, idle, "live"))
	d.press("C-s")
	d.searched, d.reads = nil, 0
	msg := d.send(pastTickMsg{})()
	if found, ok := msg.(foundMsg); !ok || !found.planned || len(d.searched) != 1 || d.reads != 0 {
		t.Fatalf("got %#v", msg)
	}
	d.press("C-g")
	if d.send(msg) == nil { // left meanwhile
		t.Error("the refresh stops")
	}
	if msg, ok := d.send(pastTickMsg{})().(pastMsg); !ok || !msg.planned {
		t.Error("the board is not refreshed")
	}
}

func TestResultsScroll(t *testing.T) {
	d := newDriver(t, 0)
	for i := range 20 {
		c := ended(fmt.Sprintf("n%02d", i), false)
		if i%3 == 0 {
			c.Summary, c.Keywords = strings.Repeat("Many words. ", 30), []string{"k"}
		}
		d.found = append(d.found, c)
	}
	d.send(foundMsg{})
	d.press("C-s")
	whole := func(i int) bool {
		lines, screen := d.m.renderResult(d.m.results()[i]), d.m.render()
		return strings.Contains(screen, strings.Join(lines, "\n"))
	}
	for i := range 20 {
		if d.m.search.row != i || !whole(i) {
			t.Fatalf("%d is not visible in\n%s", i, d.m.render())
		}
		d.press("C-n")
	}
	if strings.HasSuffix(strings.TrimSuffix(d.m.render(), "\n"+d.m.footer()), "\n\n\n") {
		t.Errorf("a hole at the end:\n%s", d.m.render())
	}
	if screen := ansi.Strip(d.m.render()); !strings.Contains(screen, "20/20") {
		t.Errorf("got\n%s", screen)
	}
	first := d.m.search.first
	if d.press("C-p"); d.m.search.first != first {
		t.Error("the list must move no more than needed")
	}
	for i := 18; i >= 0; i-- {
		if d.m.search.row != i || !whole(i) {
			t.Fatalf("%d is not visible in\n%s", i, d.m.render())
		}
		d.press("C-p")
	}
	d.press("C-n", "C-n", "C-n", "C-n", "C-n", "C-n", "C-n", "C-n")
	d.found = d.found[:1]
	if d.press("x"); d.m.search.first != 0 {
		t.Error("a short list must not stay scrolled")
	}
}

func TestSearchHeader(t *testing.T) {
	d := newDriver(t, 0)
	d.press("C-s")
	d.send(foundMsg{Found: board.Found{Cards: []board.Card{ended("a", false)}, More: true, Err: errors.New("disk\x1b is full")}, epoch: d.m.search.epoch})
	if screen := ansi.Strip(d.m.render()); !strings.Contains(screen, "1/1+") || !strings.Contains(screen, "Search: disk  is full") {
		t.Errorf("got\n%s", screen)
	}
	d.send(tea.WindowSizeMsg{Width: 40, Height: 10})
	d.send(tea.PasteMsg{Content: strings.Repeat("long ", 20) + "end"})
	if head, _, _ := strings.Cut(ansi.Strip(d.m.render()), "\n"); !strings.Contains(head, "long end█") {
		t.Errorf("the end of the words must be visible: %q", head)
	}
}

func TestLongResultTitleSlides(t *testing.T) {
	d := newDriver(t, 0)
	c := ended("a", false)
	c.Title = strings.Repeat("long ", 30)
	d.found = []board.Card{c}
	d.press("C-s")
	if d.timer == nil {
		t.Fatal("the title does not move")
	}
	d.tick()
	if screen := ansi.Strip(d.m.render()); !strings.Contains(screen, "█ ong long") {
		t.Errorf("got\n%s", screen)
	}
}

func TestBackgroundSession(t *testing.T) {
	c := card(1, idle, "live")
	c.External, c.TmuxID, c.Job = true, "", "11a3482a"
	d := newDriver(t, 0, c)
	d.send(tea.WindowSizeMsg{Width: 50, Height: 24})
	if screen := d.m.render(); !strings.Contains(screen, "background") || strings.Contains(screen, "external") {
		t.Errorf("got\n%s", screen)
	}
	if d.press("C-n", "enter"); len(d.joined) > 0 || !strings.Contains(d.m.render(), "sy attach 11a3482a") {
		t.Errorf("got\n%s", d.m.render())
	}
	if d.press("a"); len(d.archived) > 0 || !strings.Contains(d.m.render(), "claude stop 11a3482a") {
		t.Errorf("got\n%s", d.m.render())
	}
}
