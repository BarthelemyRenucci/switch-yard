// Package feed fills the board: with the live sessions, from what Claude Code
// and tmux know, and with the ended ones, from the index.
package feed

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/BarthelemyRenucci/switch-yard/internal/account"
	"github.com/BarthelemyRenucci/switch-yard/internal/board"
	"github.com/BarthelemyRenucci/switch-yard/internal/layout"
	"github.com/BarthelemyRenucci/switch-yard/internal/overview"
	"github.com/BarthelemyRenucci/switch-yard/internal/repo"
	"github.com/BarthelemyRenucci/switch-yard/internal/session"
	"github.com/BarthelemyRenucci/switch-yard/internal/text"
	"github.com/BarthelemyRenucci/switch-yard/internal/tmux"
)

// Live reads the live sessions.
func Live(ctx context.Context, files layout.Layout, server tmux.Server, procRoot string) board.Snapshot {
	o := overview.Read(files, procRoot)
	panes, err := server.Panes(ctx)
	s := board.Snapshot{
		Cards:   cards(o, panes, err == nil, time.Now()),
		Running: o.Running, Elsewhere: o.Elsewhere,
		RunningErr: errors.Join(o.RunningErr, err),
		Err:        errors.Join(o.AccountsErr, o.SessionsErr, err),
	}
	for _, c := range s.Cards {
		if c.ID != "" { // also one that is being resumed, before it registers
			s.Running[c.ID] = true
		}
	}
	return s
}

// startGrace is how long a new session may take to register before it is
// considered stuck on a question.
const startGrace = 5 * time.Second

// cards joins what Claude Code and tmux know. panesKnown is false when tmux
// did not answer.
func cards(o overview.Overview, panes []tmux.Pane, panesKnown bool, now time.Time) []board.Card {
	var all []board.Card
	unregistered := map[int]tmux.Pane{}
	for _, p := range panes {
		unregistered[p.PID] = p
	}
	for _, s := range o.Sessions {
		if slices.ContainsFunc(o.Sessions, func(p overview.Session) bool { return shows(p, s) }) {
			continue // on the card of the terminal that shows it
		}
		pane, inPane := unregistered[s.PID]
		delete(unregistered, s.PID)
		// The card keeps the ID of the terminal's own session, which is the one that
		// ends with it: the job goes on without a terminal.
		if i := slices.IndexFunc(o.Sessions, func(job overview.Session) bool { return shows(s, job) }); i >= 0 {
			job := o.Sessions[i]
			s.Name, s.Status, s.WaitingFor, s.StatusSince = job.Name, job.Status, job.WaitingFor, job.StatusSince
		}
		column, known := s.Column()
		c := board.Card{ID: s.ID, PID: s.PID, TmuxID: pane.SessionID, External: panesKnown && !inPane, Column: column, Title: s.Name,
			Account: s.Account, Detail: s.WaitingFor, Since: s.StatusSince, Started: s.StartedAt}
		if !known {
			c.Detail = "unknown state " + string(s.Status) + "?"
		}
		if c.External && s.Background() {
			c.Job = text.Clean(s.Job)
		}
		locate(&c, s.CWD)
		all = append(all, c)
	}
	for _, p := range unregistered {
		if slices.Contains(o.Automated, p.PID) {
			continue
		}
		c := board.Card{ID: p.Resumes, PID: p.PID, TmuxID: p.SessionID, Column: session.ColumnWaiting, Title: "new session",
			Account: findAccount(o.Accounts, p.Account), Since: p.Created, Started: p.Created}
		switch {
		case p.Dead:
			c.ID = "" // nothing runs: the session can be resumed elsewhere
			c.Title, c.Detail = "failed session", "ended with an error"
		case slices.Contains(o.Unreadable, p.PID):
			c.Title, c.Column, c.Detail = "", session.ColumnIdle, "unknown state?"
		case now.Sub(p.Created) < startGrace:
			c.Column, c.Detail = session.ColumnRunning, "starting"
		default: // usually "Trust this folder?"
			c.Detail = "question at startup"
		}
		locate(&c, p.Dir)
		all = append(all, c)
	}
	for i := range all {
		c := &all[i]
		c.Title, c.Repo, c.Branch, c.Detail = text.Clean(c.Title), text.Clean(c.Repo), text.Clean(c.Branch), text.Clean(c.Detail)
	}
	// Oldest first, so that a card stays in place while others come and go.
	slices.SortFunc(all, func(a, b board.Card) int {
		if d := a.Started.Compare(b.Started); d != 0 {
			return d
		}
		return a.PID - b.PID
	})
	return all
}

// shows reports whether the terminal of a session shows a job, to which the user
// has moved its conversation. Jobs belong to a configuration directory.
func shows(s, job overview.Session) bool {
	return s.Parked != "" && job.Background() && job.Job == s.Parked && job.ConfigDir == s.ConfigDir && job.PID != s.PID
}

// findAccount resolves what the user may give to `sy -a`: a number or an email.
func findAccount(accounts account.List, name string) *account.Account {
	for _, a := range accounts {
		if name == strconv.Itoa(a.Number) || name == a.Email {
			return &a
		}
	}
	return nil
}

func locate(c *board.Card, dir string) {
	if dir != "" {
		c.Repo, c.Branch = repo.Name(dir), repo.Branch(dir)
	}
}
