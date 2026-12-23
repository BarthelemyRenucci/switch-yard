// Package doctor reports whether sy can work on this machine.
package doctor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/BarthelemyRenucci/switch-yard/internal/account"
	"github.com/BarthelemyRenucci/switch-yard/internal/layout"
	"github.com/BarthelemyRenucci/switch-yard/internal/overview"
	"github.com/BarthelemyRenucci/switch-yard/internal/session"
	"github.com/BarthelemyRenucci/switch-yard/internal/text"
	"github.com/BarthelemyRenucci/switch-yard/internal/tmux"
	"github.com/BarthelemyRenucci/switch-yard/internal/transcript"
)

// Doctor holds what the checks depend on.
type Doctor struct {
	Layout   layout.Layout
	ProcRoot string
	// Panes lists the sessions of the private tmux server.
	Panes func(ctx context.Context) ([]tmux.Pane, error)
	// Run executes a command and returns its standard output.
	Run func(ctx context.Context, name string, args ...string) (string, error)
}

// Report writes the diagnosis to w. ok is false when something prevents sy from
// working; warnings alone keep it true.
func (d Doctor) Report(ctx context.Context, w io.Writer) (ok bool, err error) {
	p := &printer{w: w, ok: true}

	p.result("tmux", d.tmux(ctx))
	if panes, err := d.Panes(ctx); err != nil {
		p.result("server", fail(err.Error()))
	} else {
		p.result("server", pass(fmt.Sprintf("%d sessions started by sy", len(panes))))
	}
	p.result("claude", d.version(ctx, "claude"))
	p.result("cswap", d.version(ctx, "cswap"))
	p.result("retention", d.retention())

	dirs, _ := d.Layout.ConfigDirs() // the overview below reports the error
	p.result("paths", d.paths(dirs))

	o := overview.Read(d.Layout, d.ProcRoot)
	p.result("accounts", accountsResult(o.Accounts, o.AccountsErr))
	summary := fmt.Sprintf("%d live", len(o.Sessions))
	if n := len(o.Automated); n > 0 {
		summary += fmt.Sprintf(", %d automated not shown", n)
	}
	var problems []string
	if o.SessionsErr != nil {
		problems = append(problems, o.SessionsErr.Error())
	}
	for _, id := range slices.Sorted(maps.Keys(o.Elsewhere)) {
		problems = append(problems, fmt.Sprintf("%s may run in another container; if not, delete %s to resume it", text.Clean(id), o.Elsewhere[id]))
	}
	if len(problems) > 0 {
		p.result("sessions", warn(summary+"\n"+strings.Join(problems, "\n")))
	} else {
		p.result("sessions", pass(summary))
	}
	d.sessions(p, o)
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

// tmux 3.3 introduced remain-on-exit-format.
func (d Doctor) tmux(ctx context.Context) result {
	out, err := d.Run(ctx, "tmux", "-V")
	if err != nil {
		return fail(err.Error())
	}
	out = strings.TrimSpace(out)
	m := tmuxVersion.FindStringSubmatch(out)
	if m == nil {
		return warn(fmt.Sprintf("cannot read the version in %q; 3.3 or later is required", out))
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	if major < 3 || major == 3 && minor < 3 {
		return fail(out + "; 3.3 or later is required")
	}
	return pass(out)
}

// paths checks that every account's sessions can be read from one place.
func (d Doctor) paths(dirs []string) result {
	if _, err := os.ReadDir(d.Layout.ClaudeDir()); err != nil {
		return fail(err.Error())
	}
	shared, err := os.Stat(d.Layout.Projects())
	if err == nil {
		_, err = os.ReadDir(d.Layout.Projects())
	}
	if err != nil {
		return warn(err.Error())
	}
	var problems []error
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

func (d Doctor) sessions(p *printer, o overview.Overview) {
	if len(o.Sessions) == 0 {
		return
	}
	p.printf("\n")
	tw := tabwriter.NewWriter(p, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "PID\tSTATE\tACCOUNT\tDIRECTORY\tTITLE")
	for _, s := range o.Sessions {
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\n", s.PID, state(s.Live), d.account(s, o.Accounts), text.Clean(s.CWD), text.Clean(s.Name))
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
		return fmt.Sprintf("%s? (%s)", column, text.Clean(string(s.Status)))
	case column == session.ColumnWaiting && s.WaitingFor != "":
		return fmt.Sprintf("%s (%s)", column, text.Clean(s.WaitingFor))
	}
	return column.String()
}

// account names the account a session uses now, and the one it was opened with
// when that differs: `cswap switch` changes the account of sessions running on
// the default login.
func (d Doctor) account(s overview.Session, accounts account.List) string {
	label := "?"
	if s.Account != nil {
		label = fmt.Sprintf("%d %s", s.Account.Number, text.Clean(s.Account.Email))
	}
	id, err := transcript.Owner(d.Layout.Projects(), s.ID)
	if errors.Is(err, transcript.ErrNotFound) {
		return label // nothing was sent in this session yet
	}
	if err != nil {
		return label + " (" + text.Clean(err.Error()) + ")"
	}
	if opened, ok := accounts.Find(id); ok && (s.Account == nil || opened != *s.Account) {
		label += fmt.Sprintf(" (opened as %d)", opened.Number)
	}
	return label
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
		lines[i] = text.Clean(lines[i])
	}
	p.printf("%-4s  %-9s  %s\n", r.level, name, strings.Join(lines, "\n"+strings.Repeat(" ", 17)))
}
