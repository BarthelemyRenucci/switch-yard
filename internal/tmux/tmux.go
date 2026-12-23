// Package tmux drives the private tmux server that hosts sessions. The user's
// own server and configuration are never touched.
package tmux

import (
	"context"
	_ "embed"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

const socket = "switch-yard"

//go:embed tmux.conf
var staticConfig string

// Server is the private server. It starts with the first session.
type Server struct {
	// Run executes a program with an environment and returns its output.
	Run func(ctx context.Context, env []string, name string, args ...string) (string, error)
	// Env is the environment of the tmux client, and of a server it starts.
	Env []string
	// Self is the absolute path of sy, which the key bindings call.
	Self string
}

// Args returns the tmux arguments that address the private server.
func Args(args ...string) []string { return append([]string{"-L", socket}, args...) }

// Session describes a session to create.
type Session struct {
	Argv          []string
	Width, Height int
	// Account and Dir are kept by tmux, to name the session on the board before
	// Claude Code registers it, or if it never does.
	Account string
	Dir     string
	Resumes string // ID of the session it continues, if any
}

// NewSession starts Argv in a new detached session and returns the session ID.
// With an ID, an error means that the session runs on an outdated configuration.
func (s Server) NewSession(ctx context.Context, session Session) (id string, err error) {
	config, err := os.CreateTemp("", "switch-yard-*.conf")
	if err != nil {
		return "", fmt.Errorf("write tmux configuration: %w", err)
	}
	defer os.Remove(config.Name())
	_, err = config.WriteString(configuration(s.Env))
	if closeErr := config.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", fmt.Errorf("write tmux configuration: %w", err)
	}

	// No -c: tmux would expand formats in the directory name.
	// tmux orders sessions by name, so the name is the time of creation.
	name := strconv.FormatInt(time.Now().UnixNano(), 10)
	args := []string{"-f", config.Name(), "new-session", "-d", "-P", "-F", "#{session_id}", "-s", name,
		"-x", strconv.Itoa(session.Width), "-y", strconv.Itoa(session.Height), "--"}
	args = append(args, session.Argv...)
	// In the same command, so that a session never runs without saying which
	// one it continues. Escaped, the values hold no character that tmux or Panes
	// would interpret.
	for _, option := range [][2]string{{"@sy_account", session.Account}, {"@sy_dir", session.Dir}, {"@sy_resumes", session.Resumes}} {
		args = append(args, ";", "set-option", "-t", "="+name+":", option[0], url.QueryEscape(option[1]))
	}
	out, err := s.tmux(ctx, args...)
	if err != nil {
		return "", err
	}
	id = strings.TrimSpace(out)

	// A server that was already running ignored -f, and may come from an older sy.
	if _, err := s.tmux(ctx, "set-environment", "-g", "SY_BIN", s.Self); err != nil {
		return id, fmt.Errorf("configure tmux: %w", err)
	}
	if _, err := s.tmux(ctx, "source-file", config.Name()); err != nil {
		return id, fmt.Errorf("configure tmux: %w", err)
	}
	return id, nil
}

// Pane is the terminal of one session on the private server.
type Pane struct {
	SessionID string
	PID       int  // also the PID of Claude Code
	Dead      bool // the process failed, and the pane shows why
	Created   time.Time
	Account   string // as given to Session, or empty
	Dir       string // likewise
	Resumes   string // likewise
}

// Panes lists the sessions of the private server. No server means no session.
func (s Server) Panes(ctx context.Context) ([]Pane, error) {
	out, err := s.tmux(ctx, "list-panes", "-a", "-F", "#{session_id} #{pane_pid} #{pane_dead} #{session_created} a#{@sy_account} d#{@sy_dir} r#{@sy_resumes}")
	if err != nil {
		if m := err.Error(); strings.Contains(m, "no server running") || strings.Contains(m, "error connecting to") {
			return nil, nil
		}
		return nil, err
	}
	var panes []Pane
	for line := range strings.Lines(out) {
		var p Pane
		var dead, created int64
		var account, dir, resumes string
		if _, err := fmt.Sscan(line, &p.SessionID, &p.PID, &dead, &created, &account, &dir, &resumes); err != nil {
			return panes, fmt.Errorf("unexpected answer from tmux %q: %w", line, err)
		}
		// Values that cannot be decoded were not written by sy.
		p.Account, _ = url.QueryUnescape(strings.TrimPrefix(account, "a"))
		p.Dir, _ = url.QueryUnescape(strings.TrimPrefix(dir, "d"))
		p.Resumes, _ = url.QueryUnescape(strings.TrimPrefix(resumes, "r"))
		p.Dead, p.Created = dead == 1, time.Unix(created, 0)
		panes = append(panes, p)
	}
	return panes, nil
}

// Exists reports whether a session is still there.
func (s Server) Exists(ctx context.Context, id string) bool {
	_, err := s.tmux(ctx, "has-session", "-t", id)
	return err == nil
}

// Show displays a session on one attached client and leaves the others alone.
func (s Server) Show(ctx context.Context, client, id string) error {
	_, err := s.tmux(ctx, "switch-client", "-c", client, "-t", id)
	return err
}

// The option @sy_boards lists the terminals attached by the board, each between
// spaces. Only hook_client is reliable in a hook: other client formats may
// describe another terminal.
const (
	onMove   = `run-shell -b "#{?#{m:* #{hook_client} *,#{@sy_boards}},\"\$SY_BIN\" _moved #{hook_client} || :,:}"`
	onDetach = `run-shell -C "set-option -g @sy_boards \"#{s| #{hook_client} ||:@sy_boards}\""`
)

// AttachFromBoard returns the tmux arguments that display a session in the
// terminal of the board, and bring the board back when that session ends. The
// hooks are set here because an older sy may have started the server. The
// terminal is listed last, so that attaching it does not count as a move.
func (s Server) AttachFromBoard(id string) []string {
	// Should the server have just stopped, tmux would start one, and read the
	// configuration of the user.
	return Args("-f", "/dev/null", "set-environment", "-g", "SY_BIN", s.Self, ";",
		"set-hook", "-g", "client-session-changed", onMove, ";",
		"set-hook", "-g", "client-detached", onDetach, ";",
		"attach-session", "-t", id, ";",
		"run-shell", "-C", "set-option -ga @sy_boards ' #{client_name} '")
}

// Moved handles a terminal of the board that now displays another session. It
// is detached if the previous session has ended, not if the user changed it.
func (s Server) Moved(ctx context.Context, client string) error {
	out, err := s.tmux(ctx, "list-clients", "-F", "#{client_name} #{client_last_session}")
	if err != nil {
		return err
	}
	for line := range strings.Lines(out) {
		// tmux names no last session when it has ended.
		if name, last, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " "); name == client && last == "" {
			_, err = s.tmux(ctx, "detach-client", "-t", client)
		}
	}
	return err
}

func (s Server) tmux(ctx context.Context, args ...string) (string, error) {
	env := append(append([]string{}, s.Env...), "SY_BIN="+s.Self)
	return s.Run(ctx, env, "tmux", Args(args...)...)
}

func configuration(env []string) string {
	return staticConfig + copyCommand(env, exec.LookPath) + forwardedKeys()
}

// copyCommand sends selections to the system clipboard. Terminals such as
// Terminator ignore the escape sequence that tmux would use otherwise.
func copyCommand(env []string, lookPath func(string) (string, error)) string {
	has := func(variable, program string) bool {
		_, err := lookPath(program)
		return err == nil && slices.ContainsFunc(env, func(kv string) bool {
			value, ok := strings.CutPrefix(kv, variable+"=")
			return ok && value != ""
		})
	}
	// Without a tool, keep the current setting: another terminal may use it.
	switch {
	case has("WAYLAND_DISPLAY", "wl-copy"):
		return "set -s copy-command 'wl-copy'\n"
	case has("DISPLAY", "xclip"):
		return "set -s copy-command 'xclip -selection clipboard'\n"
	}
	return ""
}

// forwardedKeys binds every key that Claude Code could use after C-x and that
// sy does not. tmux cannot forward "any other key", so they are listed.
func forwardedKeys() string {
	taken := map[string]bool{"C-x": true, "C-f": true, "C-c": true, "b": true, "k": true}
	keys := []string{"Enter", "Tab", "Space", "BSpace", "Escape", "Up", "Down", "BTab", "C-Space", "C-_", "C-=", "C--"}
	named := []string{"Home", "End", "PPage", "NPage", "IC", "DC"}
	for n := 1; n <= 12; n++ {
		named = append(named, "F"+strconv.Itoa(n))
	}
	keys = append(keys, named...)
	for _, modifier := range []string{"S-", "C-", "M-"} {
		for _, k := range append([]string{"Up", "Down", "Left", "Right"}, named...) {
			keys = append(keys, modifier+k)
		}
	}
	for c := '!'; c <= '~'; c++ {
		keys = append(keys, string(c))
		if c != ';' {
			keys = append(keys, "M-"+string(c))
		}
	}
	for c := 'a'; c <= 'z'; c++ {
		if c != 'i' && c != 'm' { // the same as Tab and Enter
			keys = append(keys, "C-"+string(c))
		}
	}
	var b strings.Builder
	for _, k := range keys {
		if !taken[k] {
			sent := k
			if k == ";" {
				sent = `\;` // bind parses the command again, where ";" separates commands
			}
			fmt.Fprintf(&b, "bind -T cx %s send-keys C-x %s\n", quote(k), quote(sent))
		}
	}
	return b.String()
}

func quote(key string) string {
	return "'" + strings.ReplaceAll(key, "'", `'"'"'`) + "'"
}
