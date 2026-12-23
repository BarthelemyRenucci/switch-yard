// Package registry reads the live-session registry that Claude Code maintains
// in <config dir>/sessions/<pid>.json.
//
// The format is internal to Claude Code. Unknown fields are ignored, and an
// unreadable entry is reported without hiding the others.
package registry

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/BarthelemyRenucci/switch-yard/internal/session"
)

// Reader reads the registries of several configuration directories.
type Reader struct {
	ConfigDirs []string
	ProcRoot   string // normally /proc

	readFile func(string) ([]byte, error) // replaced in tests; nil means os.ReadFile
}

type entry struct {
	PID        int    `json:"pid"`
	ProcStart  string `json:"procStart"`
	SessionID  string `json:"sessionId"`
	CWD        string `json:"cwd"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	WaitingFor string `json:"waitingFor"`
	Kind       string `json:"kind"`
	Entrypoint string `json:"entrypoint"`
	StartedAt  int64  `json:"startedAt"` // Unix milliseconds
}

// Read returns the sessions whose process is running. The error joins every
// problem met along the way; the sessions returned with it are valid.
func (r Reader) Read() ([]session.Live, error) {
	var live []session.Live
	var problems []error
	for _, dir := range r.ConfigDirs {
		sessions, err := r.readDir(filepath.Join(dir, "sessions"))
		for i := range sessions {
			sessions[i].ConfigDir = dir
		}
		live = append(live, sessions...)
		problems = append(problems, err)
	}
	return live, errors.Join(problems...)
}

func (r Reader) readDir(dir string) ([]session.Live, error) {
	files, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil // no session was ever started with this directory
	}
	if err != nil {
		return nil, fmt.Errorf("list live sessions: %w", err)
	}
	var live []session.Live
	var problems []error
	for _, f := range files {
		// The directory also holds <pid>.<hash>.key secrets: open only <pid>.json.
		pid, ok := pidFromName(f.Name())
		if !ok {
			continue
		}
		s, running, err := r.readEntry(filepath.Join(dir, f.Name()), pid)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if running {
			live = append(live, s)
		}
	}
	return live, errors.Join(problems...)
}

func pidFromName(name string) (int, bool) {
	base, ok := strings.CutSuffix(name, ".json")
	if !ok {
		return 0, false
	}
	pid, err := strconv.Atoi(base)
	return pid, err == nil && pid > 0 && strconv.Itoa(pid) == base
}

func (r Reader) readEntry(path string, pid int) (s session.Live, running bool, err error) {
	// Check the process first: a leftover file from a crash is not a problem
	// worth reporting, whatever it contains.
	start, err := r.processStart(pid)
	if err != nil {
		return s, false, err
	}
	if start == "" {
		return s, false, nil
	}
	e, err := r.loadEntry(path, pid)
	if errors.Is(err, fs.ErrNotExist) {
		return s, false, nil // the session ended after the directory was listed
	}
	if err != nil {
		return s, false, err
	}
	if e.ProcStart != start {
		return s, false, nil // the PID now belongs to another process
	}
	return session.Live{
		PID:        e.PID,
		ID:         e.SessionID,
		CWD:        e.CWD,
		Name:       e.Name,
		Status:     session.Status(e.Status),
		WaitingFor: e.WaitingFor,
		Kind:       e.Kind,
		Entrypoint: e.Entrypoint,
		StartedAt:  time.UnixMilli(e.StartedAt),
	}, true, nil
}

const (
	readAttempts = 4
	readRetry    = 5 * time.Millisecond
)

// loadEntry reads an entry, trying again when it is malformed: Claude Code
// rewrites the file in place, so a read can catch it half written.
func (r Reader) loadEntry(path string, pid int) (entry, error) {
	readFile := r.readFile
	if readFile == nil {
		readFile = os.ReadFile
	}
	var problem error
	for attempt := range readAttempts {
		if attempt > 0 {
			time.Sleep(readRetry)
		}
		data, err := readFile(path)
		if err != nil {
			return entry{}, fmt.Errorf("read live session: %w", err)
		}
		e, err := parseEntry(data, pid)
		if err == nil {
			return e, nil
		}
		problem = fmt.Errorf("parse %s: %w", path, err)
	}
	return entry{}, problem
}

func parseEntry(data []byte, pid int) (entry, error) {
	var e entry
	err := json.Unmarshal(data, &e)
	// A field whose type changed is left empty and the others are still decoded.
	// That only matters for the fields checked below.
	var typeErr *json.UnmarshalTypeError
	if err != nil && !errors.As(err, &typeErr) {
		return entry{}, err
	}
	if e.PID != pid || e.SessionID == "" || e.ProcStart == "" {
		return entry{}, errors.New("pid, sessionId or procStart is missing or wrong")
	}
	return e, nil
}

// processStart returns the start time of a process in clock ticks since boot,
// or "" when it is not running.
func (r Reader) processStart(pid int) (string, error) {
	path := filepath.Join(r.ProcRoot, strconv.Itoa(pid), "stat")
	// Reading fails with ESRCH when the process exits after the file is opened.
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read process state: %w", err)
	}
	// Field 2 is the command name in parentheses and may itself contain spaces
	// and parentheses. Fields 3 (state) and 22 (starttime) follow the last ")".
	stat := string(data)
	fields := strings.Fields(stat[strings.LastIndexByte(stat, ')')+1:])
	if len(fields) < 20 {
		return "", fmt.Errorf("parse %s: unexpected format", path)
	}
	if state := fields[0]; state == "Z" || state == "X" {
		return "", nil
	}
	return fields[19], nil
}
