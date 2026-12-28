package tui

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/BarthelemyRenucci/switch-yard/internal/fuzzy"
	"github.com/BarthelemyRenucci/switch-yard/internal/text"
)

const matched = lipgloss.ANSIColor(78) // characters that match

const pickerHelp = "RET start here  TAB look inside  C-l parent  C-n/C-p move  C-g cancel"

// Folders connects the picker to the disk and to the index.
type Folders struct {
	Known func() ([]string, error)           // where sessions took place, the last one first
	List  func(dir string) ([]string, error) // names of the directories in dir
}

// Picker asks for the directory of a new session. Words narrow the known
// directories, as in fzf; a path, from / or ~, walks through all of them.
type Picker struct {
	do      Folders
	home    string
	current string   // directory of the session it is opened from, or empty
	known   []string // current first
	loading bool
	input   string
	listed  string   // directory that names come from
	names   []string // directories in listed
	err     error    // of the index
	listErr error

	row      int
	first    int // first visible row
	accepted string
	waiting  bool // whether RET was pressed before the index answered
	message  string
	width    int
	height   int
}

type knownMsg struct {
	dirs []string
	err  error
}

// NewPicker returns a picker that proposes current first, unless it is empty.
func NewPicker(do Folders, current, home string) Picker {
	p := Picker{do: do, home: filepath.Clean(home), current: current, loading: true}
	if current != "" {
		p.known = []string{current}
	}
	return p
}

// Chosen returns the directory, or "" when the user gave up.
func (p Picker) Chosen() string { return p.accepted }

// Init implements tea.Model. The first indexing can take seconds: the current
// directory and the paths can be used meanwhile.
func (p Picker) Init() tea.Cmd {
	return func() tea.Msg {
		dirs, err := p.do.Known()
		return knownMsg{dirs, err}
	}
}

// Update implements tea.Model.
func (p Picker) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		p.width, p.height = msg.Width, msg.Height
	case knownMsg:
		cmd = p.receive(msg)
	case tea.PasteMsg:
		p.enter(p.input + strings.TrimRight(msg.Content, "\r\n"))
	case tea.KeyPressMsg:
		cmd = p.press(msg)
	}
	p.scroll()
	return p, cmd
}

// receive adds the known directories. Until then there is one row at most, so
// the best match can only become the first row. It then accepts the directory
// that the user asked for meanwhile, unless another one has taken its place.
func (p *Picker) receive(msg knownMsg) tea.Cmd {
	selected := p.selected()
	p.loading, p.err = false, msg.err
	known := slices.Clone(p.known) // a Picker is a value: leave older copies alone
	for _, dir := range msg.dirs {
		if !slices.Contains(known, dir) {
			known = append(known, dir)
		}
	}
	p.known = known
	if !p.waiting {
		return nil
	}
	p.waiting = false
	if p.selected() != selected {
		p.message = "the list has changed: check, then press RET again"
		return nil
	}
	return p.accept()
}

func (p *Picker) accept() tea.Cmd {
	if p.accepted = p.selected(); p.accepted == "" {
		return nil
	}
	return tea.Quit
}

func (p *Picker) press(key tea.KeyPressMsg) tea.Cmd {
	p.message, p.waiting = "", false
	switch key.String() {
	case "ctrl+c", "ctrl+g", "esc":
		return tea.Quit
	case "enter":
		_, _, isPath := p.path()
		if p.loading && !isPath && strings.TrimSpace(p.input) != "" { // a better match may come
			p.waiting = true
			return nil
		}
		return p.accept()
	case "ctrl+n", "down":
		p.move(1)
	case "ctrl+p", "up":
		p.move(-1)
	case "tab":
		if dir := p.selected(); dir != "" {
			p.enter(p.inside(dir))
		}
	case "ctrl+l":
		p.up()
	case "ctrl+u":
		p.enter("")
	case "backspace":
		if runes := []rune(p.input); len(runes) > 0 {
			p.enter(string(runes[:len(runes)-1]))
		}
	default:
		if key.Text != "" {
			p.enter(p.input + key.Text)
		}
	}
	return nil
}

func (p *Picker) move(by int) {
	if row := p.row + by; row >= 0 && row < len(p.results()) {
		p.row = row
	}
}

// up shows the parent of what is listed, or the neighbours of a known directory.
func (p *Picker) up() {
	dir, part, isPath := p.path()
	switch {
	case isPath && part != "":
		p.enter(p.inside(dir))
	case isPath:
		p.enter(p.inside(filepath.Dir(dir)))
	case p.selected() != "":
		p.enter(p.inside(filepath.Dir(p.selected())))
	}
}

// enter changes the input, and lists another directory if it names one.
func (p *Picker) enter(input string) {
	p.input, p.row, p.first, p.waiting = input, 0, 0, false // also after a paste
	dir, _, isPath := p.path()
	if !isPath {
		p.listed, p.names, p.listErr = "", nil, nil
	} else if dir != p.listed {
		p.listed = dir
		p.names, p.listErr = p.do.List(dir)
	}
}

// path splits an input that is a path into a directory and the start of a name.
func (p Picker) path() (dir, part string, ok bool) {
	full := p.input
	if full == "~" || strings.HasPrefix(full, "~/") {
		full = p.home + "/" + strings.TrimPrefix(full[1:], "/")
	}
	if !strings.HasPrefix(full, "/") {
		return "", "", false
	}
	i := strings.LastIndex(full, "/")
	dir, part = full[:i+1], full[i+1:]
	if part == ".." {
		dir, part = full, ""
	}
	return filepath.Clean(dir), part, true
}

// results returns the directories that match the input, best match first.
func (p Picker) results() []string {
	dir, part, isPath := p.path()
	if !isPath {
		return p.knownMatches()
	}
	if p.listErr != nil {
		return nil
	}
	var first, names []string
	if part == "" {
		first = []string{dir}
	}
	for _, name := range p.names {
		switch {
		case name == part:
			first = []string{filepath.Join(dir, name)}
		case strings.HasPrefix(name, ".") && !strings.HasPrefix(part, "."): // hidden
		default:
			names = append(names, name)
		}
	}
	for _, name := range rank(names, part, strings.Clone) {
		first = append(first, filepath.Join(dir, name))
	}
	return first
}

func (p Picker) knownMatches() []string {
	return rank(p.known, p.input, p.short) // the home would match in all of them
}

// rank returns the items that match, best first, in the same order when equal.
func rank(items []string, words string, shown func(string) string) []string {
	type match struct {
		item string
		fuzzy.Match
	}
	var found []match
	for _, item := range items {
		if m, ok := fuzzy.Find(shown(item), words); ok {
			found = append(found, match{item, m})
		}
	}
	slices.SortStableFunc(found, func(a, b match) int { return fuzzy.Compare(a.Match, b.Match) })
	var ranked []string
	for _, m := range found {
		ranked = append(ranked, m.item)
	}
	return ranked
}

func (p Picker) selected() string {
	if results := p.results(); p.row < len(results) {
		return results[p.row]
	}
	return ""
}

// short writes a path from ~ when it is in the home directory.
func (p Picker) short(dir string) string {
	if rest, ok := strings.CutPrefix(dir, p.home); ok && p.home != "/" && (rest == "" || rest[0] == '/') {
		return "~" + rest
	}
	return dir
}

// inside is the input that lists dir.
func (p Picker) inside(dir string) string { return strings.TrimSuffix(p.short(dir), "/") + "/" }

func (p Picker) listHeight() int { return max(1, p.height-3) }

func (p *Picker) scroll() {
	room := p.listHeight()
	p.first = min(max(p.first, p.row-room+1), p.row)
	p.first = max(0, min(p.first, len(p.results())-room))
}

// View implements tea.Model.
func (p Picker) View() tea.View {
	v := tea.NewView(p.render())
	v.AltScreen = true
	return v
}

func (p Picker) render() string {
	if p.width < 4 || p.height < 4 {
		return ""
	}
	results := p.results()
	_, _, isPath := p.path()
	position := ""
	switch {
	case p.loading && !isPath:
		position = "searching…"
	case len(results) > 0:
		position = fmt.Sprintf("%d/%d", p.row+1, len(results))
	}
	lines := []string{inputLine("New session in: ", p.input, position, p.width), ""}
	for i := p.first; i < min(len(results), p.first+p.listHeight()); i++ {
		lines = append(lines, p.renderDir(results[i], i == p.row))
	}
	if len(results) == 0 && (isPath || !p.loading) {
		message := "No known directory matches. A path starts with / or ~/."
		if isPath {
			message = "No such directory."
		}
		lines = append(lines, ansi.Truncate(message, p.width, "…"))
	}
	for len(lines) < p.height-1 {
		lines = append(lines, "")
	}
	return strings.Join(append(lines, p.footer()), "\n")
}

func (p Picker) renderDir(dir string, selected bool) string {
	style, edge := lipgloss.NewStyle(), "  "
	if selected {
		style, edge = style.Background(lipgloss.ANSIColor(237)).Bold(true), "█ "
	}
	here := ""
	if dir == p.current {
		here = "  (here)"
	}
	inner := innerWidth(p.width)
	path := p.short(dir)
	shown := shorten(text.Clean(path), inner-len(here))
	rest := style.Render(fit(here, inner-lipgloss.Width(shown)))
	if shown != path { // the positions of the matches are lost
		return style.Render(edge+shown) + rest
	}
	return style.Render(edge) + p.highlight(path, style) + rest
}

// highlight shows which characters match the input.
func (p Picker) highlight(path string, style lipgloss.Style) string {
	words, start := p.input, 0
	if _, part, isPath := p.path(); isPath {
		words, start = part, strings.LastIndex(path, "/")+1
	}
	m, _ := fuzzy.Find(path[start:], words)
	var b strings.Builder
	b.WriteString(style.Render(path[:start]))
	runes, done := []rune(path[start:]), 0
	for i := 0; i < len(m.Positions); {
		from, to := m.Positions[i], m.Positions[i]+1
		for i++; i < len(m.Positions) && m.Positions[i] == to; i++ {
			to++
		}
		b.WriteString(style.Render(string(runes[done:from])) + style.Foreground(matched).Render(string(runes[from:to])))
		done = to
	}
	return b.String() + style.Render(string(runes[done:]))
}

func (p Picker) footer() string {
	_, _, isPath := p.path()
	switch {
	case p.message != "":
		return alert.Render(ansi.Truncate(p.message, p.width, "…"))
	case isPath && p.listErr != nil:
		return alert.Render(ansi.Truncate(text.Clean(p.listErr.Error()), p.width, "…"))
	case !isPath && p.err != nil:
		return alert.Render(ansi.Truncate("Past sessions: "+text.Clean(p.err.Error()), p.width, "…"))
	}
	return dim.Render(ansi.Truncate(pickerHelp, p.width, "…"))
}
