// Command sy monitors, finds and joins Claude Code sessions from the terminal.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/BarthelemyRenucci/switch-yard/internal/board"
	"github.com/BarthelemyRenucci/switch-yard/internal/command"
	"github.com/BarthelemyRenucci/switch-yard/internal/doctor"
	"github.com/BarthelemyRenucci/switch-yard/internal/launch"
	"github.com/BarthelemyRenucci/switch-yard/internal/layout"
	"github.com/BarthelemyRenucci/switch-yard/internal/statusline"
	"github.com/BarthelemyRenucci/switch-yard/internal/text"
)

const usage = `usage:
  sy [-a account] [-- claude arguments]   start a session in this directory
  sy board                                show the live sessions, open one with RET
  sy find [words]                         search past sessions, all of them without words
  sy index                                update the index of past sessions
  sy doctor                               check the setup and list live sessions

in a session:
  C-x b                 board of the live sessions
  C-x Right, C-x Left   next, previous session
  C-x C-f               new session in the same directory
  C-x k                 end the session
  C-x C-c               leave the session running (detach)
  C-x C-x               send C-x to Claude Code
`

const procRoot = "/proc"

func main() {
	// Closing the terminal must not skip the removal of temporary files.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGHUP, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	err := dispatch(ctx, args, stdout, stderr)
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errUsage):
		fmt.Fprint(stderr, usage)
		return 2
	case !errors.Is(err, errReported):
		fmt.Fprintln(stderr, "sy:", printable(err))
	}
	return 1
}

// printable returns the message of an error, which may name files, without
// anything that a terminal would interpret.
func printable(err error) string {
	lines := strings.Split(err.Error(), "\n")
	for i, line := range lines {
		lines[i] = text.Clean(line)
	}
	return strings.Join(lines, "\n")
}

var (
	errUsage    = errors.New("usage")
	errReported = errors.New("already reported")
)

func dispatch(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	files := layout.New(home, os.Getenv("XDG_DATA_HOME"))
	starter := starter{files: files, stdout: stdout, stderr: stderr}

	name := ""
	if len(args) > 0 {
		name = args[0]
	}
	switch {
	case len(args) == 1 && (name == "help" || name == "-h" || name == "--help"):
		_, err := fmt.Fprint(stdout, usage)
		return err
	case len(args) == 1 && name == "doctor":
		server, err := newServer(os.Environ())
		if err != nil {
			return err
		}
		ok, err := doctor.Doctor{Layout: files, ProcRoot: procRoot, Panes: server.Panes, Run: command.Output}.Report(ctx, stdout)
		if err == nil && !ok {
			return errReported
		}
		return err

	case len(args) == 1 && name == "board":
		return standingBoard(ctx, files)

	case len(args) == 1 && name == "index":
		return updateIndex(ctx, files, stdout)
	case name == "find":
		return find(ctx, files, strings.Join(args[1:], " "), stdout, stderr)

	// The commands below are called by tmux.
	case len(args) == 2 && name == "_pane":
		return launch.Exec(args[1])
	case len(args) == 3 && name == "_status":
		pid, err := strconv.Atoi(args[1])
		if err != nil {
			return errUsage
		}
		server, err := newServer(os.Environ())
		if err != nil {
			return err
		}
		snapshot := board.Read(ctx, files, server, procRoot) // sy doctor reports its errors
		_, err = fmt.Fprintln(stdout, statusline.Render(snapshot, pid, args[2] == "1"))
		return err
	case len(args) == 2 && name == "_moved":
		server, err := newServer(os.Environ())
		if err != nil {
			return err
		}
		return server.Moved(ctx, args[1])
	case len(args) == 3 && name == "_board":
		pid, err := strconv.Atoi(args[1])
		if err != nil {
			return errUsage
		}
		return popupBoard(ctx, files, pid, args[2])
	case len(args) == 3 && name == "_new":
		pid, err := strconv.Atoi(args[1])
		if err != nil {
			return errUsage
		}
		return starter.beside(ctx, pid, args[2])
	}

	flags := flag.NewFlagSet("sy", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	account := flags.String("a", "", "")
	if flags.Parse(args) != nil {
		return errUsage
	}
	claudeArgs := flags.Args()
	// Without the separator, a mistyped command would become a prompt.
	if n := len(args) - len(claudeArgs); len(claudeArgs) > 0 && (n == 0 || args[n-1] != "--") {
		return errUsage
	}
	return starter.here(ctx, *account, claudeArgs)
}
