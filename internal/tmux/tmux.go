// Package tmux drives the private tmux server that hosts sessions. The user's
// own server and configuration are never touched.
package tmux

import (
	"context"
	_ "embed"
	"fmt"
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

// NewSession starts argv in a new detached session and returns the session ID.
// With an ID, an error means that the session runs on an outdated configuration.
func (s Server) NewSession(ctx context.Context, width, height int, argv []string) (id string, err error) {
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
	args := []string{"-f", config.Name(), "new-session", "-d", "-P", "-F", "#{session_id}",
		"-s", strconv.FormatInt(time.Now().UnixNano(), 10),
		"-x", strconv.Itoa(width), "-y", strconv.Itoa(height), "--"}
	out, err := s.tmux(ctx, append(args, argv...)...)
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
	taken := map[string]bool{"C-x": true, "C-f": true, "k": true}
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
