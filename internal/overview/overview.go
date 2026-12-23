// Package overview joins live sessions with the accounts they use.
package overview

import (
	"errors"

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

// Overview is the state of every account at one point in time. What could be
// read is valid even when an error is set.
type Overview struct {
	Accounts    account.List
	AccountsErr error
	Sessions    []Session
	SessionsErr error
	Automated   []int // PIDs left out because no one interacts with them
	Unreadable  []int // PIDs whose registry entry makes no sense
}

// Read takes a new overview.
func Read(l layout.Layout, procRoot string) Overview {
	var o Overview
	o.Accounts, o.AccountsErr = account.Load(l.SwapAccounts())

	dirs, dirsErr := l.ConfigDirs()
	live := registry.Reader{ConfigDirs: dirs, ProcRoot: procRoot}.Read()
	problems := []error{dirsErr, live.Err}
	o.Unreadable = live.Unreadable

	// The account comes from the configuration directory, not from the
	// transcript: `cswap switch` changes the login under a running session.
	byDir := map[string]*account.Account{}
	for _, s := range live.Live {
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
