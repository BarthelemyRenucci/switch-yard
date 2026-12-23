// Package doctor reports whether sy can work on this machine.
package doctor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"unicode"

	"github.com/BarthelemyRenucci/switch-yard/internal/account"
	"github.com/BarthelemyRenucci/switch-yard/internal/layout"
	"github.com/BarthelemyRenucci/switch-yard/internal/registry"
	"github.com/BarthelemyRenucci/switch-yard/internal/session"
	"github.com/BarthelemyRenucci/switch-yard/internal/transcript"
)

// Doctor holds what the checks depend on.
type Doctor struct {
	Layout   layout.Layout
	ProcRoot string
	// Run executes a command and returns its standard output.
	Run func(ctx context.Context, name string, args ...string) (string, error)
}

// Report writes the diagnosis to w. ok is false when something prevents sy from
// working; warnings alone keep it true.
func (d Doctor) Report(ctx context.Context, w io.Writer) (ok bool, err error) {
	p := &printer{w: w, ok: true}

	p.result("tmux", d.tmux(ctx))
	p.result("claude", d.version(ctx, "claude"))
	p.result("cswap", d.version(ctx, "cswap"))
	p.result("retention", d.retention())

	dirs, dirsErr := d.Layout.ConfigDirs()
	p.result("paths", d.paths(dirs, dirsErr))

	accounts, accountsErr := account.Load(d.Layout.SwapAccounts())
	p.result("accounts", accountsResult(accounts, accountsErr))

	all, liveErr := registry.Reader{ConfigDirs: dirs, ProcRoot: d.ProcRoot}.Read()
	live := slices.DeleteFunc(slices.Clone(all), session.Live.Automated)
	summary := fmt.Sprintf("%d live", len(live))
	if n := len(all) - len(live); n > 0 {
		summary += fmt.Sprintf(", %d automated not shown", n)
	}
	if liveErr != nil {
		p.result("sessions", warn(summary+"\n"+liveErr.Error()))
	} else {
		p.result("sessions", pass(summary))
	}
	d.sessions(p, live, accounts)
	return p.ok, p.err
}

type level string

const (
	levelOK   level = "ok"
	levelWarn level = "warn"
	levelFail level = "FAIL"
)

type result struct {
	level  level
	detail string
}

func pass(s string) result { return result{levelOK, s} }
func warn(s string) result { return result{levelWarn, s} }
func fail(s string) result { return result{levelFail, s} }

func (d Doctor) version(ctx context.Context, name string) result {
	out, err := d.Run(ctx, name, "--version")
	if err != nil {
		return fail(err.Error())
	}
	return pass(strings.TrimSpace(out))
}

var tmuxVersion = regexp.MustCompile(`(\d+)\.(\d+)`)

// tmux 3.2 introduced display-popup.
func (d Doctor) tmux(ctx context.Context) result {
	out, err := d.Run(ctx, "tmux", "-V")
	if err != nil {
		return fail(err.Error())
	}
	out = strings.TrimSpace(out)
	m := tmuxVersion.FindStringSubmatch(out)
	if m == nil {
		return warn(fmt.Sprintf("cannot read the version in %q; 3.2 or later is required", out))
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	if major < 3 || major == 3 && minor < 2 {
		return fail(out + "; 3.2 or later is required")
	}
	return pass(out)
}

// paths checks that every account's sessions can be read from one place.
func (d Doctor) paths(dirs []string, dirsErr error) result {
	if _, err := os.ReadDir(d.Layout.ClaudeDir()); err != nil {
		return fail(err.Error())
	}
	var problems []error
	problems = append(problems, dirsErr)
	shared, err := os.Stat(d.Layout.Projects())
	if err == nil {
		_, err = os.ReadDir(d.Layout.Projects())
	}
	if err != nil {
		return warn(errors.Join(append(problems, err)...).Error())
	}
	for _, dir := range dirs {
		projects := filepath.Join(dir, "projects")
		info, err := os.Stat(projects)
		switch {
		case errors.Is(err, fs.ErrNotExist): // this profile has no session yet
		case err != nil:
			problems = append(problems, err)
		case !os.SameFile(shared, info):
			problems = append(problems, fmt.Errorf("%s is separate from %s; its sessions cannot be found (was --no-share-history used?)",
				projects, d.Layout.Projects()))
		}
	}
	if err := errors.Join(problems...); err != nil {
		return warn(err.Error())
	}
	return pass(d.Layout.Projects())
}

const defaultRetentionDays = 30

func (d Doctor) retention() result {
	var settings struct {
		CleanupPeriodDays *int `json:"cleanupPeriodDays"`
	}
	data, err := os.ReadFile(d.Layout.Settings())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return warn(err.Error())
	}
	if err == nil {
		if err := json.Unmarshal(data, &settings); err != nil {
			return warn(fmt.Sprintf("parse %s: %v", d.Layout.Settings(), err))
		}
	}
	if settings.CleanupPeriodDays == nil {
		return warn(fmt.Sprintf("Claude Code deletes transcripts after %d days; set cleanupPeriodDays in %s to keep them longer",
			defaultRetentionDays, d.Layout.Settings()))
	}
	detail := fmt.Sprintf("transcripts kept %d days", *settings.CleanupPeriodDays)
	if *settings.CleanupPeriodDays < defaultRetentionDays {
		return warn(detail)
	}
	return pass(detail)
}

func accountsResult(accounts account.List, err error) result {
	switch {
	case err != nil && len(accounts) == 0:
		return fail(err.Error())
	case err != nil:
		return warn(fmt.Sprintf("%d managed by claude-swap\n%v", len(accounts), err))
	case len(accounts) == 0:
		return fail("claude-swap manages no account; run `cswap add`")
	}
	return pass(fmt.Sprintf("%d managed by claude-swap", len(accounts)))
}

func (d Doctor) sessions(p *printer, live []session.Live, accounts account.List) {
	if len(live) == 0 {
		return
	}
	p.printf("\n")
	tw := tabwriter.NewWriter(p, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "PID\tSTATE\tOPENED AS\tDIRECTORY\tTITLE")
	for _, s := range live {
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\n", s.PID, state(s), d.owner(s, accounts), clean(s.CWD), clean(s.Name))
	}
	if err := tw.Flush(); err != nil && p.err == nil {
		p.err = err
	}
}

func state(s session.Live) string {
	column, known := s.Column()
	switch {
	case !known && s.Status == "":
		return column.String() + "?"
	case !known:
		return fmt.Sprintf("%s? (%s)", column, clean(string(s.Status)))
	case column == session.ColumnWaiting && s.WaitingFor != "":
		return fmt.Sprintf("%s (%s)", column, clean(s.WaitingFor))
	}
	return column.String()
}

func (d Doctor) owner(s session.Live, accounts account.List) string {
	id, err := transcript.Owner(d.Layout.Projects(), s.ID)
	if errors.Is(err, transcript.ErrNotFound) {
		return "?" // nothing was sent in this session yet
	}
	if err != nil {
		return "? (" + clean(err.Error()) + ")"
	}
	a, ok := accounts.Find(id)
	if !ok {
		return "not in claude-swap"
	}
	return fmt.Sprintf("%d %s", a.Number, clean(a.Email))
}

// clean neutralizes characters that could drive the terminal, break the table or
// reorder the text: titles come from session content. The zero-width joiner is
// kept because emoji need it.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		if unicode.Is(unicode.Cf, r) && r != '\u200d' {
			return -1
		}
		return r
	}, s)
}

// printer remembers the first write error so that callers need not check each.
type printer struct {
	w   io.Writer
	ok  bool
	err error
}

func (p *printer) Write(b []byte) (int, error) { return p.w.Write(b) }

func (p *printer) printf(format string, args ...any) {
	if _, err := fmt.Fprintf(p.w, format, args...); err != nil && p.err == nil {
		p.err = err
	}
}

func (p *printer) result(name string, r result) {
	if r.level == levelFail {
		p.ok = false
	}
	lines := strings.Split(r.detail, "\n")
	for i := range lines {
		lines[i] = clean(lines[i])
	}
	p.printf("%-4s  %-9s  %s\n", r.level, name, strings.Join(lines, "\n"+strings.Repeat(" ", 17)))
}
