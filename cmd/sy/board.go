package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/term"

	"github.com/BarthelemyRenucci/switch-yard/internal/account"
	"github.com/BarthelemyRenucci/switch-yard/internal/board"
	"github.com/BarthelemyRenucci/switch-yard/internal/command"
	"github.com/BarthelemyRenucci/switch-yard/internal/feed"
	"github.com/BarthelemyRenucci/switch-yard/internal/launch"
	"github.com/BarthelemyRenucci/switch-yard/internal/layout"
	"github.com/BarthelemyRenucci/switch-yard/internal/store"
	"github.com/BarthelemyRenucci/switch-yard/internal/tmux"
	"github.com/BarthelemyRenucci/switch-yard/internal/tui"
)

// newServer returns the private server, driven with a clean environment.
func newServer(env []string) (tmux.Server, error) {
	self, err := os.Executable()
	return tmux.Server{Run: command.OutputEnv, Env: env, Self: self}, err
}

// popupBoard runs the board over the session whose process is pid, and shows
// the chosen session on the client that asked.
func popupBoard(ctx context.Context, files layout.Layout, pid int, client string) error {
	server, err := newServer(launch.CleanEnv(os.Environ()))
	if err != nil {
		return err
	}
	return runBoard(ctx, files, server, pid, func(c board.Card) tea.Cmd {
		switch {
		case c.PID == pid: // already shown; tmux would report a move all the same
			return func() tea.Msg { return tui.Joined{Quit: true} }
		case c.Ended():
			return resumeCommand(ctx, server, true, c.ID, strconv.Itoa(pid), client)
		}
		return func() tea.Msg { return tui.Joined{Err: joinError(server.Show(ctx, client, c.TmuxID)), Quit: true} }
	}, func() tea.Cmd { return newCommand(ctx, server, true, strconv.Itoa(pid), client) })
}

// standingBoard runs the board in this terminal. A session opens in its place,
// and the board returns when the user detaches or when the session ends.
func standingBoard(ctx context.Context, files layout.Layout) error {
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		return errors.New("the board needs a terminal")
	}
	env := launch.CleanEnv(os.Environ())
	server, err := newServer(env)
	if err != nil {
		return err
	}
	return runBoard(ctx, files, server, 0, func(c board.Card) tea.Cmd {
		if c.Ended() {
			return resumeCommand(ctx, server, false, c.ID)
		}
		return foreground(ctx, env, "tmux", server.AttachFromBoard(c.TmuxID), func(err error, _ string) tea.Msg {
			return tui.Joined{Err: joinError(err)}
		})
	}, func() tea.Cmd { return newCommand(ctx, server, false) })
}

// resumeCommand resumes a session in a process of its own: it may ask for the
// account, and then becomes the tmux client.
func resumeCommand(ctx context.Context, server tmux.Server, quit bool, args ...string) tea.Cmd {
	return foreground(ctx, server.Env, server.Self, append([]string{"_resume"}, args...), func(err error, output string) tea.Msg {
		if err != nil {
			err = resumeError(output)
		}
		return tui.Joined{Err: err, Quit: quit}
	})
}

// newCommand asks for a directory and starts a session there, in a process of its
// own, which may ask for the account and then becomes the tmux client.
func newCommand(ctx context.Context, server tmux.Server, quit bool, args ...string) tea.Cmd {
	return foreground(ctx, server.Env, server.Self, append([]string{"_new_from_board"}, args...), func(err error, output string) tea.Msg {
		switch {
		case err != nil && output == "": // the user gave up
			return tui.Joined{}
		case err != nil:
			err = resumeError(output)
		}
		return tui.Joined{Err: err, Quit: quit}
	})
}

// resumeError returns what sy reported, which its first line sums up. It
// reports nothing once it has become the tmux client.
func resumeError(output string) error {
	err := joinError(errors.New(output))
	for line := range strings.Lines(output) {
		message, ok := strings.CutPrefix(strings.TrimSpace(line), "sy: ")
		if ok && !strings.HasPrefix(message, "warning: ") {
			err = errors.New(message)
		}
	}
	return err
}

// foreground lends the terminal to a program. done receives what it wrote to
// its standard error.
func foreground(ctx context.Context, env []string, name string, args []string, done func(error, string) tea.Msg) tea.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env
	var problems strings.Builder
	cmd.Stderr = &problems
	// Let it restore the terminal if sy is told to stop meanwhile.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 2 * time.Second
	return tea.ExecProcess(cmd, func(err error) tea.Msg { return done(err, problems.String()) })
}

// joinError replaces the message of tmux, which names internal identifiers.
func joinError(err error) error {
	if err == nil {
		return nil
	}
	return errors.New("this session cannot be opened; it may have ended")
}

func runBoard(ctx context.Context, files layout.Layout, server tmux.Server, current int, open func(board.Card) tea.Cmd, begin func() tea.Cmd) error {
	do := tui.Actions{
		Live:    func() board.Snapshot { return feed.Live(ctx, files, server, procRoot) },
		Past:    func(live []string) board.Past { return feed.Past(ctx, files, live) },
		Search:  func(words string) board.Found { return feed.Search(ctx, files, words) },
		Open:    open,
		New:     begin,
		Archive: func(id string, archived bool) error { return archive(ctx, files, id, archived) },
		Limits: func() board.Limits {
			out, err := listAccounts(ctx, server.Env)
			if err != nil {
				return board.Limits{Err: err}
			}
			accounts, err := account.FiveHours(out)
			return board.Limits{Accounts: accounts, Err: err}
		},
	}
	summarizing, stop := context.WithCancel(ctx)
	defer stop()
	go keepSummarizing(summarizing, server.Self, server.Env)
	last, err := tea.NewProgram(tui.New(do, current), tea.WithContext(ctx), tea.WithoutSignalHandler()).Run()
	var unsaved error
	if m, ok := last.(tui.Model); ok {
		if shown, made := m.LimitsChoice(); made {
			// Also when the terminal is gone, which ends ctx.
			saving, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancel()
			unsaved = showLimits(saving, files, shown)
		}
	}
	if ctx.Err() != nil {
		return nil // interrupted by the user, or the terminal is gone
	}
	return errors.Join(err, unsaved)
}

// showLimits keeps the choice of the user for the next boards.
func showLimits(ctx context.Context, files layout.Layout, shown bool) error {
	s, err := store.Open(ctx, files.Index())
	if err != nil {
		return err
	}
	defer s.Close()
	if shown {
		return s.Unset(ctx, store.HideLimits)
	}
	return s.Set(ctx, store.HideLimits, 1)
}

func archive(ctx context.Context, files layout.Layout, id string, archived bool) error {
	s, err := store.Open(ctx, files.Index())
	if err != nil {
		return err
	}
	defer s.Close()
	return s.Archive(ctx, id, archived)
}

// archiveProcess archives the session of a process that is about to be ended,
// with the background session that it shows.
func archiveProcess(ctx context.Context, files layout.Layout, server tmux.Server, pid int) error {
	err := endShownJob(ctx, files, pid)
	c, _ := feed.Live(ctx, files, server, procRoot).Find(pid)
	if c.ID == "" {
		return err // nothing was ever asked there
	}
	return errors.Join(err, archive(ctx, files, c.ID, true))
}
