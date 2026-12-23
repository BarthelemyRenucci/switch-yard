package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/term"

	"github.com/BarthelemyRenucci/switch-yard/internal/board"
	"github.com/BarthelemyRenucci/switch-yard/internal/command"
	"github.com/BarthelemyRenucci/switch-yard/internal/launch"
	"github.com/BarthelemyRenucci/switch-yard/internal/layout"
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
		if c.PID == pid { // already shown; tmux would report a move all the same
			return func() tea.Msg { return tui.Joined{Quit: true} }
		}
		return func() tea.Msg { return tui.Joined{Err: joinError(server.Show(ctx, client, c.TmuxID)), Quit: true} }
	})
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
		cmd := exec.CommandContext(ctx, "tmux", server.AttachFromBoard(c.TmuxID)...)
		cmd.Env = env
		// Let tmux restore the terminal if sy is told to stop meanwhile.
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
		cmd.WaitDelay = 2 * time.Second
		return tea.ExecProcess(cmd, func(err error) tea.Msg { return tui.Joined{Err: joinError(err)} })
	})
}

// joinError replaces the message of tmux, which names internal identifiers.
func joinError(err error) error {
	if err == nil {
		return nil
	}
	return errors.New("this session cannot be opened; it may have ended")
}

func runBoard(ctx context.Context, files layout.Layout, server tmux.Server, current int, join func(board.Card) tea.Cmd) error {
	load := func() board.Snapshot { return board.Read(ctx, files, server, procRoot) }
	_, err := tea.NewProgram(tui.New(load, join, current), tea.WithContext(ctx)).Run()
	if ctx.Err() != nil {
		return nil // interrupted by the user, or the terminal is gone
	}
	return err
}
