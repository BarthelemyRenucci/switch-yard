// Package board holds the cards that the board and the bar show, and the rules
// that both follow.
package board

import (
	"slices"
	"strconv"
	"time"

	"github.com/BarthelemyRenucci/switch-yard/internal/account"
	"github.com/BarthelemyRenucci/switch-yard/internal/session"
)

// Columns are the columns of the board, from left to right.
var Columns = []session.Column{session.ColumnRunning, session.ColumnWaiting, session.ColumnIdle, session.ColumnDone, session.ColumnArchived}

// Card is one session on the board. Its texts are safe to display.
type Card struct {
	ID      string // of the Claude Code session; empty when unknown
	PID     int    // 0 when the session has ended
	TmuxID  string // empty when the session cannot be joined
	Column  session.Column
	Title   string
	Repo    string
	Branch  string
	Account *account.Account // nil when unknown
	Detail  string           // what is particular about the state, if anything
	Since   time.Time        // when the session entered its state; zero when unknown
	Started time.Time
	PRs     []int // numbers of its pull requests
	Summary string
	// For the results of a search. Excerpt is a prompt.
	Keywords []string
	Excerpt  string
	// External is set for a session started outside sy. A session can be neither
	// external nor joinable, when tmux does not answer.
	External bool
	// Job is set when Claude Code runs the session in its own background, and is
	// what sy attach takes. The session is external too.
	Job string
}

// Ended reports whether the session has no process any more.
func (c Card) Ended() bool { return c.PID == 0 }

// Key identifies the card over time. A live session is its process, since
// /clear changes its ID.
func (c Card) Key() string {
	if c.Ended() {
		return c.ID
	}
	return LiveKey(c.PID)
}

// LiveKey is the key of the session whose process is pid.
func LiveKey(pid int) string { return "pid " + strconv.Itoa(pid) }

// Snapshot holds the live sessions at one point in time. The cards are valid
// even when an error is set.
type Snapshot struct {
	Cards []Card
	// Running holds the IDs of all sessions that run, including those without a
	// card. Elsewhere holds those that may run in another container, with the file
	// that says so. None of them can be resumed.
	Running   map[string]bool
	Elsewhere map[string]string
	// RunningErr is set when Running may be incomplete. Err also covers less
	// serious problems.
	RunningErr error
	Err        error
}

// Past holds the ended sessions of the board. Some may be running again.
type Past struct {
	Cards []Card
	PRs   map[string][]int // pull requests of the live sessions, by session ID
	// More tells which columns are incomplete, having too many sessions.
	More map[session.Column]bool
	// ShowLimits is the choice of the user on an earlier board, or nil if it could
	// not be read.
	ShowLimits *bool
	Err        error
}

// Found holds the sessions that match a search, best match first, whether they
// have ended or not.
type Found struct {
	Cards []Card
	More  bool // whether there are too many to show
	Err   error
}

// Limits holds what the accounts have used of their five hour limit.
type Limits struct {
	Accounts []account.FiveHour
	Err      error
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
