// Package overview joins live sessions with the accounts they use.
package overview

import (
	"errors"
	"fmt"
	"time"

	"github.com/BarthelemyRenucci/switch-yard/internal/account"
	"github.com/BarthelemyRenucci/switch-yard/internal/layout"
	"github.com/BarthelemyRenucci/switch-yard/internal/registry"
	"github.com/BarthelemyRenucci/switch-yard/internal/session"
)

// Session is a live session and the account it uses at the moment.
type Session struct {
	session.Live
	Account *account.Account // nil when claude-swap does not manage the login
}

// Shows reports whether the terminal of a session shows a job, to which the user
// has moved its conversation. Jobs belong to a configuration directory.
func (s Session) Shows(job Session) bool {
	return s.Parked != "" && job.Background() && job.Job == s.Parked && job.ConfigDir == s.ConfigDir && job.PID != s.PID
}

// Overview is the state of every account at one point in time. What could be
// read is valid even when an error is set.
type Overview struct {
	Accounts    account.List
	AccountsErr error
	Sessions    []Session
	SessionsErr error
	Automated   []int             // PIDs left out because no one interacts with them
	Unreadable  []int             // PIDs whose registry entry makes no sense
	Running     map[string]bool   // IDs of the sessions that run here
	Elsewhere   map[string]string // registry file of those that may run elsewhere, by ID
	// RunningErr is set when a session that runs may be missing from the above.
	RunningErr error
}

// Shown returns the job that the terminal of a session shows instead of it.
func (o Overview) Shown(s Session) (job Session, ok bool) {
	for _, job := range o.Sessions {
		if s.Shows(job) {
			return job, true
		}
	}
	return job, false
}

// IdleSince returns when a session that runs here became idle. ok is false when
// it is not idle, or when that is not certain.
func (o Overview) IdleSince(id string) (since time.Time, ok bool) {
	for _, s := range o.Sessions {
		if s.ID != id {
			continue
		}
		if s.Status != session.StatusIdle || s.StatusSince.IsZero() {
			return time.Time{}, false
		}
		if s.StatusSince.After(since) { // the same session may be opened twice
			since = s.StatusSince
		}
	}
	return since, !since.IsZero()
}

// Read takes a new overview.
func Read(l layout.Layout, procRoot string) Overview {
	var o Overview
	o.Accounts, o.AccountsErr = account.Load(l.SwapAccounts())

	dirs, dirsErr := l.ConfigDirs()
	live := registry.Reader{ConfigDirs: dirs, ProcRoot: procRoot, Domain: registry.LocalDomain()}.Read()
	problems := []error{dirsErr, live.Err}
	o.Unreadable = live.Unreadable
	o.Running = map[string]bool{}
	o.Elsewhere = live.Foreign
	o.RunningErr = errors.Join(dirsErr, live.Err)
	for _, path := range live.Unknown {
		o.RunningErr = errors.Join(o.RunningErr, fmt.Errorf("%s is being written; try again in a minute", path))
	}

	// The account comes from the configuration directory, not from the
	// transcript: `cswap switch` changes the login under a running session.
	byDir := map[string]*account.Account{}
	for _, s := range live.Live {
		o.Running[s.ID] = true
		if s.Automated() {
			o.Automated = append(o.Automated, s.PID)
			continue
		}
		a, done := byDir[s.ConfigDir]
		if !done {
			id, err := account.Login(l.LoginConfig(s.ConfigDir))
			problems = append(problems, err)
			if found, ok := o.Accounts.Find(id); ok && id != (session.Identity{}) {
				a = &found
			}
			byDir[s.ConfigDir] = a
		}
		o.Sessions = append(o.Sessions, Session{Live: s, Account: a})
	}
	o.SessionsErr = errors.Join(problems...)
	return o
}
