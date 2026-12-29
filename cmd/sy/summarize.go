package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/BarthelemyRenucci/switch-yard/internal/account"
	"github.com/BarthelemyRenucci/switch-yard/internal/command"
	"github.com/BarthelemyRenucci/switch-yard/internal/index"
	"github.com/BarthelemyRenucci/switch-yard/internal/launch"
	"github.com/BarthelemyRenucci/switch-yard/internal/store"
	"github.com/BarthelemyRenucci/switch-yard/internal/summary"
	"github.com/BarthelemyRenucci/switch-yard/internal/text"
)

const (
	// Before that, the session may well be resumed.
	settled = 10 * time.Minute
	// Above this share of its quota, an account is left alone.
	defaultMaxUsage = 80
	summaryTimeout  = 90 * time.Second
)

// summarize reads the arguments of `sy summarize`.
func (s starter) summarize(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("summarize", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	limit := flags.Int("n", 0, "")
	auto := flags.String("auto", "", "")
	const unset = -1
	maxUsage := flags.Int64("max-usage", unset, "")
	if flags.Parse(args) != nil || *limit < 0 || !slices.Contains([]string{"", "on", "off"}, *auto) || *maxUsage < unset || *maxUsage > 100 {
		return errUsage
	}
	history, err := s.updatedIndex(ctx)
	if err != nil {
		return err
	}
	defer history.Close()

	if *auto != "" || *maxUsage != unset {
		if flags.NArg() > 0 || *limit > 0 {
			return errUsage
		}
		return s.configure(ctx, history, *auto, *maxUsage)
	}
	pass, err := s.newPass(ctx, history)
	if err != nil {
		return err
	}
	var chosen []store.Session
	for _, id := range flags.Args() {
		if strings.HasPrefix(id, "-") {
			return errors.New("options go before the session IDs")
		}
		v, err := history.Get(ctx, id)
		if err != nil {
			return err
		}
		chosen = append(chosen, v)
	}
	named := len(chosen) > 0
	if !named {
		if chosen, err = history.ToSummarize(ctx, time.Time{}, time.Now().Add(-settled), true); err != nil {
			return err
		}
	}
	jobs, err := pass.Select(ctx, chosen, named)
	if err != nil {
		return err
	}
	if *limit > 0 {
		jobs = jobs[:min(*limit, len(jobs))]
	}
	if len(jobs) == 0 {
		fmt.Fprintln(s.stdout, "nothing to summarize")
		return nil
	}
	unlock, err := s.lockSummaries()
	if err != nil {
		return err
	}
	if !named {
		unlock() // the answer may take hours
		if err := s.confirm(ctx, jobs); err != nil {
			return err
		}
		if unlock, err = s.lockSummaries(); err != nil {
			return err
		}
	}
	defer unlock()
	done := 0
	pass.Report = func(j summary.Job, made summary.Summary, err error) {
		if err != nil {
			s.warn(fmt.Errorf("%s: %s", text.Clean(j.ID), printable(err)))
			return
		}
		done++
		fmt.Fprintf(s.stdout, "%s\n  %s\n  %s\n", text.Clean(j.Facts.Title()), text.Plain(text.Clean(made.Text)), text.Clean(strings.Join(made.Keywords, ", ")))
	}
	err = pass.Run(ctx, jobs)
	fmt.Fprintf(s.stdout, "%d of %d sessions summarized\n", done, len(jobs))
	if ctx.Err() != nil || err == nil && done < len(jobs) {
		return errReported
	}
	return err
}

func (s starter) lockSummaries() (unlock func(), err error) {
	unlock, err = tryLock(s.files.SummaryLock())
	if errors.Is(err, errLocked) {
		err = errors.New("another sy is summarizing sessions; try again later")
	}
	return unlock, err
}

// listAccounts asks claude-swap for the accounts and what they have used. It may
// have to ask Anthropic. A nil env means the environment of sy.
func listAccounts(ctx context.Context, env []string) (string, error) {
	return command.Program{Env: env, Timeout: 30 * time.Second}.Output(ctx, "cswap", "list", "--json")
}

// newPass prepares calls to Claude Haiku.
func (s starter) newPass(ctx context.Context, history *store.Store) (*summary.Pass, error) {
	limit, err := usageLimit(ctx, history)
	asker := summary.Asker{Env: launch.CleanEnv(os.Environ()), Dir: filepath.Dir(s.files.Index()), Timeout: summaryTimeout}
	return &summary.Pass{
		Store: history, Files: s.files, ProcRoot: procRoot, Limit: float64(limit),
		Ask: asker.Ask,
		Usage: func(ctx context.Context) (map[int]float64, error) {
			out, err := listAccounts(ctx, nil)
			if err != nil {
				return nil, err
			}
			return account.Usage(out)
		},
		Report: func(summary.Job, summary.Summary, error) {},
		Notice: func(err error) { s.warn(errors.New(printable(err))) },
	}, err
}

func (s starter) configure(ctx context.Context, history *store.Store, auto string, maxUsage int64) error {
	var err error
	switch auto {
	case "on":
		// Older sessions wait for `sy summarize`, which says how many there are.
		if _, set, readErr := history.Setting(ctx, store.AutoSince); readErr != nil || !set {
			err = errors.Join(readErr, history.Set(ctx, store.AutoSince, time.Now().Unix()))
		}
	case "off":
		err = history.Unset(ctx, store.AutoSince)
	}
	if err == nil && maxUsage >= 0 {
		err = history.Set(ctx, store.MaxUsage, maxUsage)
	}
	if err != nil {
		return err
	}
	_, on, err := history.Setting(ctx, store.AutoSince)
	if err != nil {
		return err
	}
	limit, err := usageLimit(ctx, history)
	if err != nil {
		return err
	}
	state := "off"
	if on {
		state = "on, while a board is open"
	}
	fmt.Fprintf(s.stdout, "automatic summaries: %s\nnone when an account has used %d%% of its quota\n", state, limit)
	return nil
}

func usageLimit(ctx context.Context, history *store.Store) (int64, error) {
	limit, set, err := history.Setting(ctx, store.MaxUsage)
	if !set {
		limit = defaultMaxUsage
	}
	return limit, err
}

// summarizeNew summarizes what ended, or was left idle, since automatic summaries
// were turned on.
// Nobody sees its errors, which are noted in the index.
func (s starter) summarizeNew(ctx context.Context) error {
	history, err := store.Open(ctx, s.files.Index())
	if err != nil {
		return err
	}
	defer history.Close()
	since, on, err := history.Setting(ctx, store.AutoSince)
	if err != nil || !on {
		return err
	}
	unlock, err := tryLock(s.files.SummaryLock())
	if errors.Is(err, errLocked) {
		return nil
	}
	if err != nil {
		return err
	}
	defer unlock()
	// The board that starts this may close before it has updated the index.
	if _, err := index.Update(ctx, history, s.files.Projects()); err != nil {
		s.warn(err) // the others can be summarized all the same
	}
	chosen, err := history.ToSummarize(ctx, time.Unix(since, 0), time.Now().Add(-settled), false)
	if err != nil || len(chosen) == 0 {
		return err
	}
	pass, err := s.newPass(ctx, history)
	if err != nil {
		return err
	}
	pass.Auto = true
	jobs, err := pass.Select(ctx, chosen, false)
	if err != nil || len(jobs) == 0 {
		return err
	}
	return pass.Run(ctx, jobs)
}

func (s starter) confirm(ctx context.Context, jobs []summary.Job) error {
	count := map[string]int{}
	for _, j := range jobs {
		count[fmt.Sprintf("%d %s", j.Account.Number, j.Account.Email)]++
	}
	fmt.Fprintf(s.stdout, "%d sessions to summarize, with one call to Claude Haiku each:\n", len(jobs))
	for _, name := range slices.Sorted(maps.Keys(count)) {
		fmt.Fprintf(s.stdout, "  %4d with account %s\n", count[name], text.Clean(name))
	}
	fmt.Fprint(s.stdout, "Go on? (y/N) ")
	yes, err := launch.Confirm(ctx, os.Stdin)
	if err == nil && !yes {
		err = launch.ErrCancelled
	}
	return err
}

// keepSummarizing starts `sy _summarize` now and then while a board is open. It
// is a process of its own, which goes on when the board closes.
func keepSummarizing(ctx context.Context, self string, env []string) {
	for {
		cmd := exec.Command(self, "_summarize")
		cmd.Env = env
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // closing the popup would end it
		if cmd.Start() == nil {
			_ = cmd.Wait() // it does nothing when another one is at work
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}
