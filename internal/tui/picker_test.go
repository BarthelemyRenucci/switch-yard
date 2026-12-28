package tui

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type pickerDriver struct {
	t    *testing.T
	p    Picker
	quit bool
}

var disk = map[string][]string{
	"/":                 {"home", "srv"},
	"/home/me":          {".config", "repo"},
	"/home/me/repo":     {".hidden", "My-app", "app", "app-2", "site"},
	"/home/me/repo/app": nil,
}

// newPicker is opened from ~/repo/app, before the index has answered.
func newPicker(t *testing.T) *pickerDriver {
	d := &pickerDriver{t: t, p: NewPicker(Folders{List: func(dir string) ([]string, error) {
		if names, ok := disk[dir]; ok {
			return names, nil
		}
		return nil, errors.New("cannot list " + dir)
	}}, "/home/me/repo/app", "/home/me")}
	d.send(tea.WindowSizeMsg{Width: 80, Height: 12})
	return d
}

func (d *pickerDriver) send(msg tea.Msg) {
	next, cmd := d.p.Update(msg)
	d.p = next.(Picker)
	if cmd != nil {
		_, d.quit = cmd().(tea.QuitMsg)
	}
}

func (d *pickerDriver) answer() *pickerDriver {
	d.send(knownMsg{dirs: []string{"/srv/site", "/home/me/repo/app", "/home/me/repo/site", "/home/meow"}})
	return d
}

func (d *pickerDriver) press(keys ...string) *pickerDriver {
	special := map[string]tea.Key{"enter": {Code: tea.KeyEnter}, "tab": {Code: tea.KeyTab}, "esc": {Code: tea.KeyEscape},
		"backspace": {Code: tea.KeyBackspace}, "up": {Code: tea.KeyUp}, "down": {Code: tea.KeyDown}}
	for _, k := range keys {
		if key, ok := special[k]; ok {
			d.send(tea.KeyPressMsg(key))
		} else if c, ok := strings.CutPrefix(k, "C-"); ok {
			d.send(tea.KeyPressMsg(tea.Key{Code: rune(c[0]), Mod: tea.ModCtrl}))
		} else {
			for _, r := range k {
				d.send(tea.KeyPressMsg(tea.Key{Code: r, Text: string(r)}))
			}
		}
	}
	return d
}

func (d *pickerDriver) shows(input string, want ...string) {
	d.t.Helper()
	if got := d.p.results(); d.p.input != input || !slices.Equal(got, want) {
		d.t.Errorf("got %q with %q, want %q with %q", got, d.p.input, want, input)
	}
}

func TestPickerProposesTheCurrentDirectoryFirst(t *testing.T) {
	d := newPicker(t).answer()
	d.shows("", "/home/me/repo/app", "/srv/site", "/home/me/repo/site", "/home/meow")
	if d.press("enter"); !d.quit || d.p.Chosen() != "/home/me/repo/app" {
		t.Errorf("chose %q", d.p.Chosen())
	}
	if d = newPicker(t).press("enter"); d.p.Chosen() != "/home/me/repo/app" {
		t.Error("the current directory must not wait for the index")
	}
}

func TestPickerWords(t *testing.T) {
	for words, want := range map[string][]string{
		"site":      {"/srv/site", "/home/me/repo/site"},
		"SITE repo": {"/home/me/repo/site"},
		"home":      {"/home/meow"}, // the others start with ~
		"rpst":      {"/home/me/repo/site"},
		"zzz":       nil,
	} {
		newPicker(t).answer().press(words).shows(words, want...)
	}
	if d := newPicker(t).answer().press("zzz", "enter"); d.quit || !strings.Contains(d.p.render(), "No known directory") {
		t.Errorf("got\n%s", d.p.render())
	}
}

func TestPickerPaths(t *testing.T) {
	const repo = "/home/me/repo"
	for input, want := range map[string][]string{
		"~":                 {"/home/me", repo},
		"~/":                {"/home/me", repo},
		"~/repo/":           {repo, repo + "/My-app", repo + "/app", repo + "/app-2", repo + "/site"},
		"~/repo/app":        {repo + "/app", repo + "/app-2", repo + "/My-app"},
		"~/repo/ap2":        {repo + "/app-2"},
		"~/repo/.h":         {repo + "/.hidden"},
		"~/repo/app/..":     {repo, repo + "/My-app", repo + "/app", repo + "/app-2", repo + "/site"},
		"/home/me/repo/SIT": {repo + "/site"},
		"/":                 {"/", "/home", "/srv"},
		"/absent/x":         nil,
	} {
		newPicker(t).answer().press(input).shows(input, want...)
	}
	if d := newPicker(t).press("/absent/x"); !strings.Contains(d.p.render(), "cannot list /absent") {
		t.Errorf("got\n%s", d.p.render())
	}
}

func TestPickerShowsWhatMatches(t *testing.T) {
	for input, want := range map[string][]string{"rsite": {"r", "site"}, "~/repo/sit": {"sit"}} {
		screen := newPicker(t).answer().press(input).p.render()
		if !strings.Contains(ansi.Strip(screen), "█ ~/repo/site ") {
			t.Errorf("%q: got\n%s", input, screen)
		}
		for _, part := range want {
			if !regexp.MustCompile(`38;5;78[0-9;]*m` + part + `\x1b`).MatchString(screen) {
				t.Errorf("%q: %q is not highlighted in\n%q", input, part, screen)
			}
		}
	}
}

func TestPickerNeutralizesErrors(t *testing.T) {
	d := newPicker(t)
	d.send(tea.PasteMsg{Content: "/absent\x1b[31m/x"})
	if screen := ansi.Strip(d.p.render()); !strings.Contains(screen, "cannot list /absent [31m") {
		t.Errorf("got\n%q", screen)
	}
	d = newPicker(t)
	d.send(knownMsg{err: errors.New("broken\x1b[31m index")})
	if screen := ansi.Strip(d.p.render()); !strings.Contains(screen, "broken [31m index") {
		t.Errorf("got\n%q", screen)
	}
}

func TestPickerWalks(t *testing.T) {
	d := newPicker(t).answer()
	d.press("C-l").shows("~/repo/", "/home/me/repo", "/home/me/repo/My-app", "/home/me/repo/app", "/home/me/repo/app-2", "/home/me/repo/site")
	d.press("C-n", "C-n", "C-n", "C-p", "tab").shows("~/repo/app/", "/home/me/repo/app")
	d.press("x", "C-l").shows("~/repo/app/", "/home/me/repo/app")
	d.press("C-l", "C-l").shows("~/", "/home/me", "/home/me/repo")
	d.press("C-u", "/", "C-l").shows("/", "/", "/home", "/srv")
	if d.press("down", "down", "down", "enter"); d.p.Chosen() != "/srv" {
		t.Errorf("chose %q", d.p.Chosen())
	}
}

func TestPickerKeys(t *testing.T) {
	for _, key := range []string{"C-g", "C-c", "esc"} {
		if d := newPicker(t).answer().press(key); !d.quit || d.p.Chosen() != "" {
			t.Errorf("%s: chose %q", key, d.p.Chosen())
		}
	}
	d := newPicker(t).answer().press("q", "é", "backspace", "backspace", "backspace")
	d.send(tea.PasteMsg{Content: "~/repo/site\n"})
	d.shows("~/repo/site", "/home/me/repo/site")
}

// The index can answer after the user has started to choose.
func TestPickerKeepsTheRowThatWasChosen(t *testing.T) {
	d := newPicker(t).press("~/repo/", "C-n", "C-n").answer()
	if got := d.p.selected(); got != "/home/me/repo/app" {
		t.Errorf("selected %q", got)
	}
	d = newPicker(t).press("site").answer()
	if got := d.p.selected(); got != "/srv/site" {
		t.Errorf("selected %q", got)
	}
}

// Until the index answers, a better match may be missing.
func TestPickerWaitsForTheIndex(t *testing.T) {
	d := newPicker(t).press("rpo", "enter")
	if d.quit {
		t.Fatalf("chose %q too early", d.p.Chosen())
	}
	if d.answer(); !d.quit || d.p.Chosen() != "/home/me/repo/app" {
		t.Errorf("the same directory is still first: chose %q", d.p.Chosen())
	}

	better := knownMsg{dirs: []string{"/srv/rpo"}}
	d = newPicker(t).press("rpo", "enter")
	d.send(better)
	if d.quit || d.p.selected() != "/srv/rpo" || !strings.Contains(d.p.render(), "press RET again") {
		t.Errorf("another directory took its place:\n%s", d.p.render())
	}
	if d.press("enter"); !d.quit || d.p.Chosen() != "/srv/rpo" {
		t.Errorf("chose %q", d.p.Chosen())
	}

	for name, change := range map[string]func(*pickerDriver){
		"key":   func(d *pickerDriver) { d.press(" ") },
		"paste": func(d *pickerDriver) { d.send(tea.PasteMsg{Content: " "}) },
	} {
		d = newPicker(t).press("rpo", "enter")
		if change(d); d.answer().quit {
			t.Errorf("%s: RET was for other words", name)
		}
	}
	if d = newPicker(t).press("~/repo/site", "enter"); d.p.Chosen() != "/home/me/repo/site" {
		t.Error("a path does not depend on the index")
	}
}

func TestPickerScreen(t *testing.T) {
	d := newPicker(t)
	if screen := d.p.render(); !strings.Contains(screen, "searching…") {
		t.Errorf("got\n%s", screen)
	}
	var many []string
	for _, c := range "abcdefghijklmnopqrstuvwxyz" {
		many = append(many, "/srv/日本\x1b[31m"+strings.Repeat("long/", 30)+string(c))
	}
	d.send(knownMsg{dirs: many, err: errors.New("broken index")})
	for range 30 {
		screen := ansi.Strip(d.p.render())
		lines := strings.Split(screen, "\n")
		if len(lines) != 12 || !strings.Contains(screen, "█ ") || !strings.Contains(screen, "日本 [31m") && !strings.Contains(screen, "(here)") || !strings.Contains(screen, "broken index") {
			t.Fatalf("got\n%q", screen)
		}
		for _, line := range lines {
			if lipgloss.Width(line) > 80 {
				t.Errorf("too wide: %q", line)
			}
		}
		d.press("C-n")
	}
	if screen := ansi.Strip(d.p.render()); !strings.Contains(screen, "27/27") || !strings.Contains(screen, "long/z") {
		t.Errorf("got\n%s", screen)
	}
	for w := range 30 {
		for h := range 8 {
			d.send(tea.WindowSizeMsg{Width: w, Height: h}) // must not panic
			d.p.render()
		}
	}
}
