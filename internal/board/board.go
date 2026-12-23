// Package board turns live sessions into the cards that the board and the bar
// show, so that both follow the same rules.
package board

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/BarthelemyRenucci/switch-yard/internal/account"
	"github.com/BarthelemyRenucci/switch-yard/internal/layout"
	"github.com/BarthelemyRenucci/switch-yard/internal/overview"
	"github.com/BarthelemyRenucci/switch-yard/internal/repo"
	"github.com/BarthelemyRenucci/switch-yard/internal/session"
	"github.com/BarthelemyRenucci/switch-yard/internal/text"
	"github.com/BarthelemyRenucci/switch-yard/internal/tmux"
)

// Columns are the columns of live sessions, from left to right.
var Columns = []session.Column{session.ColumnRunning, session.ColumnWaiting, session.ColumnIdle}

// Card is one session on the board. Its texts are safe to display.
type Card struct {
	PID     int
	TmuxID  string // empty when the session cannot be joined
	Column  session.Column
	Title   string
	Repo    string
	Branch  string
	Account *account.Account // nil when unknown
	Detail  string           // what is particular about the state, if anything
	Since   time.Time        // when the session entered its state; zero when unknown
	Started time.Time
	// External is set for a session started outside sy. A session can be neither
	// external nor joinable, when tmux does not answer.
	External bool
}

// Snapshot is the board at one point in time. The cards are valid even when an
// error is set.
type Snapshot struct {
	Cards []Card
	Err   error
}

// Waiting counts the sessions that wait for the user and that a key can reach,
// except the one whose process is pid.
func (s Snapshot) Waiting(pid int) int {
	n := 0
	for _, c := range s.Cards {
		if c.Column == session.ColumnWaiting && !c.External && c.PID != pid {
			n++
		}
	}
	return n
}

// Find returns the card of a process.
func (s Snapshot) Find(pid int) (Card, bool) {
	i := slices.IndexFunc(s.Cards, func(c Card) bool { return c.PID == pid })
	if i < 0 {
		return Card{}, false
	}
	return s.Cards[i], true
}

// Read takes a new snapshot.
func Read(ctx context.Context, files layout.Layout, server tmux.Server, procRoot string) Snapshot {
	o := overview.Read(files, procRoot)
	panes, err := server.Panes(ctx)
	return Snapshot{
		Cards: cards(o, panes, err == nil, time.Now()),
		Err:   errors.Join(o.AccountsErr, o.SessionsErr, err),
	}
}

// startGrace is how long a new session may take to register before it is
// considered stuck on a question.
const startGrace = 5 * time.Second

// cards joins what Claude Code and tmux know. panesKnown is false when tmux
// did not answer.
func cards(o overview.Overview, panes []tmux.Pane, panesKnown bool, now time.Time) []Card {
	var all []Card
	unregistered := map[int]tmux.Pane{}
	for _, p := range panes {
		unregistered[p.PID] = p
	}
	for _, s := range o.Sessions {
		pane, inPane := unregistered[s.PID]
		delete(unregistered, s.PID)
		column, known := s.Column()
		c := Card{PID: s.PID, TmuxID: pane.SessionID, External: panesKnown && !inPane, Column: column, Title: s.Name,
			Account: s.Account, Detail: s.WaitingFor, Since: s.StatusSince, Started: s.StartedAt}
		if !known {
			c.Detail = "unknown state " + string(s.Status) + "?"
		}
		c.locate(s.CWD)
		all = append(all, c)
	}
	for _, p := range unregistered {
		if slices.Contains(o.Automated, p.PID) {
			continue
		}
		c := Card{PID: p.PID, TmuxID: p.SessionID, Column: session.ColumnWaiting, Title: "new session",
			Account: findAccount(o.Accounts, p.Account), Since: p.Created, Started: p.Created}
		switch {
		case p.Dead:
			c.Title, c.Detail = "failed session", "ended with an error"
		case slices.Contains(o.Unreadable, p.PID):
			c.Title, c.Column, c.Detail = "", session.ColumnIdle, "unknown state?"
		case now.Sub(p.Created) < startGrace:
			c.Column, c.Detail = session.ColumnRunning, "starting"
		default: // usually "Trust this folder?"
			c.Detail = "question at startup"
		}
		c.locate(p.Dir)
		all = append(all, c)
	}
	for i := range all {
		c := &all[i]
		c.Title, c.Repo, c.Branch, c.Detail = text.Clean(c.Title), text.Clean(c.Repo), text.Clean(c.Branch), text.Clean(c.Detail)
	}
	// Oldest first, so that a card stays in place while others come and go.
	slices.SortFunc(all, func(a, b Card) int {
		if d := a.Started.Compare(b.Started); d != 0 {
			return d
		}
		return a.PID - b.PID
	})
	return all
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

func (c *Card) locate(dir string) {
	if dir != "" {
		c.Repo, c.Branch = repo.Name(dir), repo.Branch(dir)
	}
}
