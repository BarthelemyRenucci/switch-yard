package tui

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/BarthelemyRenucci/switch-yard/internal/board"
)

const long = "Fix the login redirect of the portal"

// titleRow is the first line of the only card of the first column.
func (d *driver) titleRow() string {
	line := strings.Split(ansi.Strip(d.m.render()), "\n")[1]
	return strings.TrimRight(ansi.Truncate(line, d.m.cardWidth(), ""), " ")
}

func (d *driver) tick() { d.send(d.timer) }

func TestLongTitleSlides(t *testing.T) {
	d := newDriver(t, 0, card(1, running, long), card(2, waiting, "short"))
	d.press("left") // the one that waits was selected
	if got := d.titleRow(); got != "█ Fix the login redirec…" || d.delay != slideWait {
		t.Fatalf("got %q, then %v", got, d.delay)
	}
	d.tick()
	if got := d.titleRow(); got != "█ ix the login redirect…" || d.delay != slideStep {
		t.Errorf("got %q, then %v", got, d.delay)
	}
	d.show(card(1, running, long), card(2, waiting, "short"))
	if got := d.titleRow(); got != "█ ix the login redirect…" {
		t.Errorf("a refresh must not start it again: got %q", got)
	}
	for range d.m.slide.hidden() - 2 {
		d.tick()
	}
	if d.delay != slideStep {
		t.Errorf("one cell before the end: %v", d.delay)
	}
	d.tick()
	if got := d.titleRow(); got != "█ redirect of the portal" || d.delay != slideWait {
		t.Errorf("got %q, then %v", got, d.delay)
	}
	d.tick()
	if got := d.titleRow(); got != "█ Fix the login redirec…" || d.delay != slideWait {
		t.Errorf("got %q, then %v", got, d.delay)
	}
	d.tick()
	if got := d.titleRow(); got != "█ ix the login redirect…" {
		t.Errorf("got %q", got)
	}
}

func TestSlideStartsAgain(t *testing.T) {
	slid := func() *driver {
		d := newDriver(t, 0, card(1, running, long), card(2, running, long+"!"))
		d.tick()
		d.tick()
		if d.m.slide.offset != 2 {
			t.Fatalf("got %d", d.m.slide.offset)
		}
		return d
	}
	for name, change := range map[string]func(*driver){
		"selection": func(d *driver) { d.press("down") },
		"title":     func(d *driver) { d.show(card(1, running, "Other: "+long)) },
		"width":     func(d *driver) { d.send(tea.WindowSizeMsg{Width: 90, Height: 24}) },
	} {
		d := slid()
		old := d.timer
		d.delay = 0
		change(d)
		if d.m.slide.offset != 0 || d.delay != slideWait {
			t.Errorf("%s: offset %d, then %v", name, d.m.slide.offset, d.delay)
		}
		d.delay = 0
		d.send(old)
		if d.m.slide.offset != 0 || d.delay != 0 {
			t.Errorf("%s: an outdated tick moved the title", name)
		}
	}
	d := slid()
	d.press("down", "up")
	if got := d.titleRow(); got != "█ Fix the login redirec…" {
		t.Errorf("got %q", got)
	}
}

func TestTitleThatFitsStays(t *testing.T) {
	d := newDriver(t, 0, card(1, running, strings.Repeat("x", 22)))
	if d.m.slide.room != 22 || d.timer != nil {
		t.Errorf("room %d, timer %v", d.m.slide.room, d.timer)
	}
	d.show(card(1, running, strings.Repeat("x", 23)))
	if d.timer == nil {
		t.Error("one cell is missing")
	}
	d.show()
	d.timer = nil
	d.send(tea.WindowSizeMsg{Width: 10, Height: 24})
	if d.timer != nil {
		t.Error("nothing to move")
	}
}

func TestSkip(t *testing.T) {
	for _, tt := range []struct {
		in    string
		cells int
		want  string
	}{{"abc", 0, "abc"}, {"abc", 2, "c"}, {"abc", 3, ""}, {"abc", 9, ""}, {"日本語", 1, " 本語"}, {"日本語", 2, "本語"}, {"日本語", 5, " "}} {
		if got := skip(tt.in, tt.cells); got != tt.want {
			t.Errorf("%s without %d: got %q, want %q", tt.in, tt.cells, got, tt.want)
		}
	}
	for _, s := range []string{"a日本語b日本語", "👩‍💻 portal 👩‍💻👩‍💻"} {
		for n := range lipgloss.Width(s) + 1 {
			if got := lipgloss.Width(skip(s, n)); got != lipgloss.Width(s)-n {
				t.Errorf("%s without %d: %d cells", s, n, got)
			}
		}
	}
}

// The other tests replace the timer.
func TestSlideTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := New(Actions{Past: func(string, []string) board.Past { return board.Past{} }}, 1)
		next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
		began := time.Now()
		next, cmd := next.Update(liveMsg(board.Snapshot{Cards: []board.Card{card(1, running, long)}}))
		batch, _ := cmd().(tea.BatchMsg)
		var tick tea.Msg
		for _, c := range batch {
			if msg, ok := c().(slideMsg); ok {
				tick = msg
			}
		}
		if waited := time.Since(began); tick == nil || waited != 1500*time.Millisecond {
			t.Fatalf("got %v after %v", tick, waited)
		}
		began = time.Now()
		_, cmd = next.Update(tick)
		if cmd == nil {
			t.Fatal("the title stops")
		}
		if msg, waited := cmd(), time.Since(began); msg != tick || waited != 150*time.Millisecond {
			t.Errorf("got %v after %v", msg, waited)
		}
	})
}

func TestOnlyTheSelectedTitleSlides(t *testing.T) {
	d := newDriver(t, 0, card(1, running, long), card(2, running, long))
	d.tick()
	if screen := ansi.Strip(d.m.render()); !strings.Contains(screen, "█ ix the login") || !strings.Contains(screen, "┃ Fix the login") {
		t.Errorf("got\n%s", screen)
	}
}

func TestWidthOfTheTitle(t *testing.T) {
	for _, tt := range []struct {
		title   string
		current int
		slides  bool
	}{{strings.Repeat("x", 16), 0, false}, {strings.Repeat("x", 16), 1, true}, {strings.Repeat("é", 22), 0, false}} { // 1 adds "(here) "
		if d := newDriver(t, tt.current, card(1, running, tt.title)); (d.timer != nil) != tt.slides {
			t.Errorf("%s from %d: timer %v", tt.title, tt.current, d.timer)
		}
	}
}
