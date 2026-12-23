package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"syscall"

	"golang.org/x/term"

	"github.com/BarthelemyRenucci/switch-yard/internal/account"
	"github.com/BarthelemyRenucci/switch-yard/internal/command"
	"github.com/BarthelemyRenucci/switch-yard/internal/launch"
	"github.com/BarthelemyRenucci/switch-yard/internal/layout"
	"github.com/BarthelemyRenucci/switch-yard/internal/repo"
	"github.com/BarthelemyRenucci/switch-yard/internal/tmux"
)

// starter starts sessions.
type starter struct {
	files  layout.Layout
	stdout io.Writer
	stderr io.Writer
}

// options describe the session to start.
type options struct {
	dir           string
	env           []string
	account       string // empty to use the mapped account, or ask
	claudeArgs    []string
	width, height int
}

func (s starter) warn(err error) { fmt.Fprintln(s.stderr, "sy: warning:", err) }

// here starts a session in the current directory and attaches this terminal.
func (s starter) here(ctx context.Context, accountName string, claudeArgs []string) error {
	// Check first: a session no terminal can attach to would be left behind.
	width, height, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || !term.IsTerminal(int(os.Stdin.Fd())) {
		return errors.New("starting a session needs a terminal")
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	bin, err := exec.LookPath("tmux")
	if err != nil {
		return err
	}
	env := launch.CleanEnv(os.Environ())
	server, id, err := s.start(ctx, options{dir, env, accountName, claudeArgs, width, height})
	if err != nil {
		return err
	}
	// An interrupt from now on must not hide a session that runs.
	if !server.Exists(context.WithoutCancel(ctx), id) {
		return errors.New("the session ended at once; run claude without sy to see its output")
	}
	argv := append([]string{"tmux"}, tmux.Args("attach-session", "-t", id)...)
	return fmt.Errorf("attach to the session: %w", syscall.Exec(bin, argv, env))
}

// beside starts a session in the directory of the session whose process is pid,
// and shows it on the client that asked.
func (s starter) beside(ctx context.Context, pid int, client string) error {
	dir, env, err := launch.FromProcess(procRoot, pid)
	if err != nil {
		return err
	}
	server, id, err := s.start(ctx, options{dir: dir, env: env, width: 80, height: 24})
	if err != nil {
		return err
	}
	return server.Show(ctx, client, id)
}

func (s starter) start(ctx context.Context, o options) (server tmux.Server, id string, err error) {
	if o.account == "" {
		if o.account, err = s.pickAccount(ctx, o.dir); err != nil {
			return server, "", err
		}
	}
	request, err := launch.New(o.dir, o.env, o.account, o.claudeArgs)
	if err != nil {
		return server, "", err
	}
	if server, err = newServer(o.env); err != nil {
		return server, "", err
	}
	path, err := request.Save()
	if err != nil {
		return server, "", err
	}
	id, err = server.NewSession(ctx, tmux.Session{
		Argv: []string{server.Self, "_pane", path}, Width: o.width, Height: o.height, Account: o.account, Dir: o.dir})
	if id == "" { // no pane will read the request
		os.Remove(path)
		return server, "", err
	}
	if err != nil {
		// The session runs: show it rather than leave it hidden.
		s.warn(err)
	}
	return server, id, nil
}

// pickAccount returns the account mapped to dir, or asks for it.
func (s starter) pickAccount(ctx context.Context, dir string) (string, error) {
	accounts, err := account.Load(s.files.SwapAccounts())
	if len(accounts) == 0 {
		if err != nil {
			return "", err
		}
		return "", errors.New("claude-swap manages no account; run `cswap add`")
	}
	if len(accounts) == 1 {
		return strconv.Itoa(accounts[0].Number), nil
	}
	mapped, ok, err := accounts.Mapped(s.files.SwapMappings(), dir)
	if err != nil {
		s.warn(err)
	}
	if ok {
		return strconv.Itoa(mapped.Number), nil
	}
	project := repo.Root(dir)
	chosen, remember, err := launch.Choose(ctx, os.Stdin, s.stdout, accounts, project)
	if err != nil {
		return "", err
	}
	number := strconv.Itoa(chosen.Number)
	if remember {
		if _, err := command.Output(ctx, "cswap", "map", number, project); err != nil {
			s.warn(fmt.Errorf("the account is not remembered: %w", err))
		}
	}
	return number, nil
}
