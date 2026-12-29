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
	"maps"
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
	// Domain names the machine and PID namespace of ProcRoot, as Claude Code does.
	// It is empty when unknown.
	Domain string

	readFile func(string) ([]byte, error) // replaced in tests; nil means os.ReadFile
}

type entry struct {
	PID        int    `json:"pid"`
	PIDDomain  string `json:"pidDomain"`
	ProcStart  string `json:"procStart"`
	SessionID  string `json:"sessionId"`
	CWD        string `json:"cwd"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	WaitingFor string `json:"waitingFor"`
	Kind       string `json:"kind"`
	JobID      string `json:"jobId"`
	Parked     string `json:"parkedJobId"`
	Spare      bool   `json:"spare"`
	Entrypoint string `json:"entrypoint"`
	StartedAt  int64  `json:"startedAt"` // Unix milliseconds
	StatusAt   int64  `json:"statusUpdatedAt"`
}

// Result is what could be read. The sessions are valid even when Err is set.
type Result struct {
	Live       []session.Live
	Unreadable []int // PIDs of running processes whose entry makes no sense
	// Foreign holds the sessions of another machine or container that shares the
	// directory: file by session ID. Whether they still run cannot be known here.
	Foreign map[string]string
	// Unknown holds the files that make no sense although they have just been
	// written, and whose process is not here: another container may be writing one.
	Unknown []string
	Err     error // every problem met along the way
}

// Read returns the sessions whose process is running.
func (r Reader) Read() Result {
	all := Result{Foreign: map[string]string{}}
	var problems []error
	for _, dir := range r.ConfigDirs {
		one := r.readDir(filepath.Join(dir, "sessions"))
		for i := range one.Live {
			one.Live[i].ConfigDir = dir
		}
		all.Live = append(all.Live, one.Live...)
		all.Unreadable = append(all.Unreadable, one.Unreadable...)
		maps.Copy(all.Foreign, one.Foreign)
		all.Unknown = append(all.Unknown, one.Unknown...)
		problems = append(problems, one.Err)
	}
	all.Err = errors.Join(problems...)
	return all
}

func (r Reader) readDir(dir string) (result Result) {
	result.Foreign = map[string]string{}
	files, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return result // no session was ever started with this directory
	}
	if err != nil {
		result.Err = fmt.Errorf("list live sessions: %w", err)
		return result
	}
	var problems []error
	for _, f := range files {
		// The directory also holds <pid>.<hash>.key secrets: open only <pid>.json.
		pid, ok := pidFromName(f.Name())
		if !ok {
			continue
		}
		path := filepath.Join(dir, f.Name())
		s, found, err := r.readEntry(path, pid)
		switch {
		case err != nil:
			problems = append(problems, err)
			result.Unreadable = append(result.Unreadable, pid)
		case found == running:
			result.Live = append(result.Live, s)
		case found == foreign:
			result.Foreign[s.ID] = path
		case found == unknown:
			result.Unknown = append(result.Unknown, path)
		}
	}
	result.Err = errors.Join(problems...)
	return result
}

// LocalDomain returns the domain of this process, or "" when it is unknown.
func LocalDomain() string {
	machine, err := os.ReadFile("/etc/machine-id")
	if err != nil {
		return ""
	}
	namespace, err := os.Readlink("/proc/self/ns/pid")
	if err != nil {
		return ""
	}
	return "linux:" + strings.TrimSpace(string(machine)) + ":" + namespace
}

func pidFromName(name string) (int, bool) {
	base, ok := strings.CutSuffix(name, ".json")
	if !ok {
		return 0, false
	}
	pid, err := strconv.Atoi(base)
	return pid, err == nil && pid > 0 && strconv.Itoa(pid) == base
}

type finding int

const (
	ended finding = iota
	running
	foreign
	unknown
)

func (r Reader) readEntry(path string, pid int) (s session.Live, found finding, err error) {
	start, err := r.processStart(pid)
	if err != nil {
		return s, ended, err
	}
	e, err := r.loadEntry(path, pid)
	if errors.Is(err, fs.ErrNotExist) {
		return s, ended, nil // the session ended after the directory was listed
	}
	if err != nil && start == "" {
		// Not a problem worth reporting: it is probably a leftover from a crash.
		if e.SessionID != "" {
			return session.Live{ID: e.SessionID}, foreign, nil
		}
		if info, err := os.Stat(path); err == nil && time.Since(info.ModTime()) < writeTime {
			return s, unknown, nil
		}
		return s, ended, nil
	}
	if err != nil {
		return s, ended, err
	}
	// The PID of another domain means nothing here, and could be the one of an
	// unrelated process. When the local domain is unknown, only a process that
	// is found is certainly local.
	here := e.ProcStart == start
	if e.PIDDomain != "" && (r.Domain != "" && e.PIDDomain != r.Domain || r.Domain == "" && !here) {
		return session.Live{ID: e.SessionID}, foreign, nil
	}
	if !here {
		return s, ended, nil // a leftover from a crash
	}
	s = session.Live{
		PID:        e.PID,
		ID:         e.SessionID,
		CWD:        e.CWD,
		Name:       e.Name,
		Status:     session.Status(e.Status),
		WaitingFor: e.WaitingFor,
		Kind:       e.Kind,
		Job:        e.JobID,
		Parked:     e.Parked,
		Spare:      e.Spare,
		Entrypoint: e.Entrypoint,
		StartedAt:  time.UnixMilli(e.StartedAt),
	}
	if e.StatusAt > 0 {
		s.StatusSince = time.UnixMilli(e.StatusAt)
	}
	return s, running, nil
}

const (
	readAttempts = 4
	readRetry    = 5 * time.Millisecond
	// writeTime is far more than it takes to write an entry.
	writeTime = time.Minute
)

// loadEntry reads an entry, trying again when it is malformed: Claude Code
// rewrites the file in place, so a read can catch it half written. With an error,
// only the session ID may be set.
func (r Reader) loadEntry(path string, pid int) (entry, error) {
	readFile := r.readFile
	if readFile == nil {
		readFile = os.ReadFile
	}
	var e entry
	var problem error
	for attempt := range readAttempts {
		if attempt > 0 {
			time.Sleep(readRetry)
		}
		data, err := readFile(path)
		if err != nil {
			return entry{}, fmt.Errorf("read live session: %w", err)
		}
		e, err = parseEntry(data, pid)
		if err == nil {
			return e, nil
		}
		problem = fmt.Errorf("parse %s: %w", path, err)
	}
	return entry{SessionID: e.SessionID}, problem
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
		return entry{SessionID: e.SessionID}, errors.New("pid, sessionId or procStart is missing or wrong")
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
