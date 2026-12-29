// Package session holds the domain types and the rules that place a session on
// the board. It performs no I/O.
package session

import (
	"strings"
	"time"
)

// Identity designates a Claude login. Both parts matter: one person can belong
// to several organizations, and an organization has several members.
type Identity struct {
	AccountUUID      string
	OrganizationUUID string
}

// Status is the activity Claude Code reports for a live session.
type Status string

const (
	StatusIdle    Status = "idle"
	StatusBusy    Status = "busy"
	StatusWaiting Status = "waiting"
)

// Live is a Claude Code session backed by a running process.
//
// The process, not ID, identifies it over time: /clear gives the same process a
// new session ID.
type Live struct {
	PID        int
	ID         string
	CWD        string
	Name       string
	Status     Status
	WaitingFor string // what the user must provide; set only while waiting
	Kind       string // how the process runs, e.g. interactive, bg or daemon
	Job        string // for bg, what claude attach takes
	// Parked is the job that the terminal of this session shows instead of it, once
	// the user has moved the conversation to the background; empty otherwise.
	Parked     string
	Spare      bool   // started ahead of time by Claude Code, and not used yet
	Entrypoint string // what started it, e.g. cli or sdk-cli
	StartedAt  time.Time
	// StatusSince is when Status last changed, or zero when unknown.
	StatusSince time.Time
	ConfigDir   string // configuration directory, which determines the login in use
}

// Background reports whether Claude Code runs the session in its own background,
// without a terminal.
func (l Live) Background() bool { return l.Kind == "bg" && l.Job != "" }

// Automated reports whether no one is meant to interact with the session: a
// script using `claude -p` or the SDK, a Claude Code service process, or one that
// it keeps ready for later. The board leaves these out. Unknown values count as interactive, so that a new
// kind of session shows up instead of vanishing.
func (l Live) Automated() bool {
	return l.Spare || strings.HasPrefix(l.Entrypoint, "sdk-") || l.Kind == "daemon" || l.Kind == "daemon-worker"
}

// Column is a board column.
type Column int

const (
	ColumnRunning Column = iota
	ColumnWaiting
	ColumnIdle
	ColumnDone
	ColumnArchived
)

func (c Column) String() string {
	switch c {
	case ColumnRunning:
		return "running"
	case ColumnWaiting:
		return "needs you"
	case ColumnIdle:
		return "idle"
	case ColumnDone:
		return "done"
	case ColumnArchived:
		return "archived"
	}
	return "invalid"
}

// Column returns where the session belongs. known is false when Claude Code
// reported a status this version does not understand; such a session is shown
// as idle rather than hidden.
func (l Live) Column() (c Column, known bool) {
	switch l.Status {
	case StatusBusy:
		return ColumnRunning, true
	case StatusWaiting:
		return ColumnWaiting, true
	case StatusIdle:
		return ColumnIdle, true
	}
	return ColumnIdle, false
}

// EndedColumn returns where a session without a running process belongs.
func EndedColumn(archived bool) Column {
	if archived {
		return ColumnArchived
	}
	return ColumnDone
}
