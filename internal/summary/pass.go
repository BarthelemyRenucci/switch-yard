package summary

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/BarthelemyRenucci/switch-yard/internal/account"
	"github.com/BarthelemyRenucci/switch-yard/internal/layout"
	"github.com/BarthelemyRenucci/switch-yard/internal/overview"
	"github.com/BarthelemyRenucci/switch-yard/internal/store"
	"github.com/BarthelemyRenucci/switch-yard/internal/transcript"
)

const (
	workers = 3
	// An account that fails so many times in a row is given up: its quota is
	// exhausted, its login has expired, or there is no network.
	maxInARow = 2
	// pause is how long automatic summaries then leave it alone.
	pause = time.Hour
	// usageEvery is how long claude-swap answers from its cache.
	usageEvery = 3 * time.Minute
	// idleEnough is how long a session that runs must be idle to be summarized.
	idleEnough = 4 * time.Hour
)

// Job is a session to summarize.
type Job struct {
	store.Session
	Account account.Account // the one that opened it, when the job was selected
	// Again makes a new summary even if there is one that is up to date.
	Again bool
}

// Pass summarizes several sessions. Files change while it runs: accounts are
// renumbered, sessions are resumed. Everything is therefore read again before
// each call.
type Pass struct {
	Store    *store.Store
	Files    layout.Layout
	ProcRoot string
	// Ask makes one summary with an account, named as claude-swap expects.
	Ask func(ctx context.Context, account, input string) (Summary, error)
	// Usage returns the known shares of the quotas, by account number.
	Usage func(ctx context.Context) (map[int]float64, error)
	// Limit is the usage from which an account is left alone, in percent.
	Limit float64
	// Auto is set for the summaries that the user does not wait for.
	Auto bool
	// Report receives the outcome of each call, and Notice what was left out.
	Report func(Job, Summary, error)
	Notice func(error)

	mu      sync.Mutex // guards what follows, Report and Notice
	stopped error      // why nothing more must be asked
	usedAt  time.Time
	// By account, whatever its number.
	used      map[string]float64
	failures  map[string]int // in a row
	succeeded map[string]bool
	givenUp   map[string]bool
}

// ErrOff means that automatic summaries were turned off meanwhile.
var ErrOff = errors.New("automatic summaries are off")

// key names an account whatever its number.
func key(a account.Account) string {
	return a.Identity.AccountUUID + " " + a.Identity.OrganizationUUID
}

// owner returns the account that opened a session.
func owner(o overview.Overview, v store.Session) (account.Account, bool) {
	a, ok := o.Accounts.Find(v.Facts.Owner)
	return a, ok && v.Facts.Owner.AccountUUID != ""
}

// inUse reports whether a session runs and may soon change. One that has been
// idle for long is likely to stay as it is; if it goes on, its summary is made
// again later.
func inUse(o overview.Overview, id string) bool {
	if _, elsewhere := o.Elsewhere[id]; elsewhere {
		return true
	}
	if !o.Running[id] {
		return false
	}
	since, idle := o.IdleSince(id)
	return !idle || time.Since(since) < idleEnough
}

// Select keeps the sessions that can be summarized now, and gives notice of the
// others.
func (p *Pass) Select(ctx context.Context, sessions []store.Session, again bool) ([]Job, error) {
	o := overview.Read(p.Files, p.ProcRoot)
	if o.RunningErr != nil {
		return nil, fmt.Errorf("cannot tell which sessions still run: %w", o.RunningErr)
	}
	if o.AccountsErr != nil {
		p.Notice(o.AccountsErr)
	}
	var jobs []Job
	seen, unknown, live := map[string]bool{}, 0, 0
	paused := map[string]bool{}
	for _, v := range sessions {
		a, known := owner(o, v)
		if known && p.Auto {
			if _, done := paused[key(a)]; !done {
				var err error
				if paused[key(a)], err = p.Store.Paused(ctx, key(a)); err != nil {
					return nil, err
				}
			}
		}
		switch {
		case seen[v.ID]:
		case !known:
			unknown++
		case inUse(o, v.ID):
			live++
		case !paused[key(a)]:
			jobs = append(jobs, Job{Session: v, Account: a, Again: again})
		}
		seen[v.ID] = true
	}
	if unknown > 0 {
		p.Notice(fmt.Errorf("%d sessions left out: their account is unknown", unknown))
	}
	if live > 0 {
		p.Notice(fmt.Errorf("%d sessions left out: they are running", live))
	}
	if len(jobs) == 0 {
		return nil, nil // no need to ask for the quotas
	}
	p.readUsage(ctx, o.Accounts)
	busy := map[int]float64{}
	jobs = slices.DeleteFunc(jobs, func(j Job) bool {
		used := p.used[key(j.Account)]
		if used < p.Limit {
			return false
		}
		busy[j.Account.Number] = used
		return true
	})
	for _, n := range slices.Sorted(maps.Keys(busy)) {
		p.Notice(fmt.Errorf("account %d left out: it has used %.0f%% of its quota", n, busy[n]))
	}
	return jobs, nil
}

// readUsage notes the usage of the accounts. Claude refuses by itself when a
// quota is exhausted, so an unknown usage does not prevent summaries.
func (p *Pass) readUsage(ctx context.Context, accounts account.List) {
	used, err := p.Usage(ctx)
	if err != nil {
		p.Notice(err)
	}
	p.used, p.usedAt = map[string]float64{}, time.Now()
	for _, a := range accounts {
		if pct, known := used[a.Number]; known {
			p.used[key(a)] = pct
		}
	}
}

// Run makes the summaries. It returns an error when it had to stop.
func (p *Pass) Run(ctx context.Context, jobs []Job) error {
	// Also proves that the index can be written: a call whose result cannot be
	// kept would be made again and again.
	if err := p.Store.Set(ctx, store.LastPass, time.Now().Unix()); err != nil {
		return err
	}
	p.failures, p.succeeded, p.givenUp = map[string]int{}, map[string]bool{}, map[string]bool{}
	work := make(chan Job)
	var all sync.WaitGroup
	for range workers {
		all.Go(func() {
			for j := range work {
				if p.over(ctx, j) {
					continue
				}
				extract := input(j) // before the checks, for the call to follow them at once
				if c, ok := p.ready(ctx, j); ok {
					made, err := p.Ask(ctx, c.name, extract)
					p.finish(ctx, c, made, err)
				}
			}
		})
	}
	for _, j := range jobs {
		work <- j
	}
	close(work)
	all.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return p.stopped
}

func input(j Job) string {
	var done transcript.Work
	if f, err := os.Open(j.Path); err == nil { // without it, the index still knows the prompts
		done, _ = transcript.ReadWork(f)
		f.Close()
	}
	return Input(j.Repo, j.Facts, done)
}

// over reports whether a job is pointless already, before its transcript is read.
func (p *Pass) over(ctx context.Context, j Job) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return ctx.Err() != nil || p.stopped != nil || p.givenUp[key(j.Account)]
}

// call is a job that is ready.
type call struct {
	Job              // with the account as it is now
	name      string // of the account, for claude-swap
	onDefault bool   // whether claude-swap will use the default login
}

// ready checks everything again just before a call.
func (p *Pass) ready(ctx context.Context, j Job) (c call, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if ctx.Err() != nil || p.stopped != nil {
		return c, false
	}
	if p.Auto {
		if _, on, err := p.Store.Setting(ctx, store.AutoSince); err != nil || !on {
			p.stopped = errors.Join(ErrOff, err)
			return c, false
		}
	}
	if !j.Again {
		done, err := p.Store.Summarized(ctx, j.ID)
		if err != nil {
			p.stopped = err
		}
		if err != nil || done { // by another sy, since the job was selected
			return c, false
		}
	}
	o := overview.Read(p.Files, p.ProcRoot)
	if o.RunningErr != nil {
		p.stopped = fmt.Errorf("cannot tell which sessions still run: %w", o.RunningErr)
		return c, false
	}
	if time.Since(p.usedAt) > usageEvery {
		p.readUsage(ctx, o.Accounts)
	}
	a, known := owner(o, j.Session)
	used := p.used[key(j.Account)]
	switch {
	case p.givenUp[key(j.Account)]:
		return c, false
	case inUse(o, j.ID):
		p.Notice(fmt.Errorf("%s left out: it is running", j.ID))
		return c, false
	case !known:
		p.Notice(fmt.Errorf("%s left out: its account is no longer known", j.ID))
		return c, false
	case used >= p.Limit:
		p.giveUp(ctx, a, fmt.Errorf("account %d left out: it has used %.0f%% of its quota", a.Number, used))
		return c, false
	}
	j.Account = a
	// A number may go to another account before claude-swap reads it. An email
	// does not, but several accounts may share one.
	c = call{Job: j, name: a.Email}
	for _, other := range o.Accounts {
		if a.Email == "" || other.Email == a.Email && other.Number != a.Number {
			c.name = strconv.Itoa(a.Number)
		}
	}
	var err error
	if c.onDefault, err = p.isDefault(a); err != nil {
		p.stopped = err
	}
	return c, err == nil
}

func (p *Pass) isDefault(a account.Account) (bool, error) {
	id, err := account.Login(p.Files.LoginConfig(p.Files.ClaudeDir()))
	return id == a.Identity, err
}

// moved reports whether a call may have reached another account than its own.
// claude-swap cannot prevent it in two cases. It runs plain Claude Code when an
// account is the default login, which may change before Claude Code reads it. It
// takes a number for the account that has it at that moment.
func (p *Pass) moved(c call) error {
	if c.onDefault {
		if still, err := p.isDefault(c.Account); err != nil || !still {
			return errors.Join(errors.New("stopped: the default login of Claude Code changed during a call, which may have used the new one"), err)
		}
	}
	if c.name == strconv.Itoa(c.Account.Number) {
		accounts, err := account.Load(p.Files.SwapAccounts())
		if now, known := accounts.Find(c.Account.Identity); !known || now.Number != c.Account.Number {
			return errors.Join(errors.New("stopped: accounts were renumbered during a call, which may have used another one"), err)
		}
	}
	return nil
}

// giveUp leaves an account out of the rest of the pass, and of the automatic
// ones for a while.
func (p *Pass) giveUp(ctx context.Context, a account.Account, why error) {
	if p.givenUp[key(a)] {
		return
	}
	p.givenUp[key(a)] = true
	p.Notice(why)
	if err := p.Store.Pause(ctx, key(a), time.Now().Add(pause)); err != nil {
		p.stopped = err
	}
}

func (p *Pass) finish(ctx context.Context, j call, made Summary, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	if why := p.moved(j); why != nil {
		p.stopped = why
		return
	}
	if err == nil {
		if err := p.Store.SetSummary(ctx, j.ID, j.Facts.Active, made.Text, made.Keywords); err != nil {
			p.stopped = err
			return
		}
		p.failures[key(j.Account)], p.succeeded[key(j.Account)] = 0, true
		p.Report(j.Job, made, nil)
		return
	}
	// A timeout comes from the session only if the account is known to work: it
	// also happens without a network.
	blamed := errors.Is(err, ErrAnswer) || errors.Is(err, context.DeadlineExceeded) && p.succeeded[key(j.Account)]
	if storeErr := p.Store.SummaryFailed(ctx, j.ID, j.Facts.Active, blamed); storeErr != nil {
		p.stopped = storeErr
	}
	p.Report(j.Job, Summary{}, err)
	if errors.Is(err, ErrAnswer) {
		p.failures[key(j.Account)] = 0
		return
	}
	if p.failures[key(j.Account)]++; p.failures[key(j.Account)] >= maxInARow {
		p.giveUp(ctx, j.Account, fmt.Errorf("account %d left out: it fails repeatedly", j.Account.Number))
	}
}
