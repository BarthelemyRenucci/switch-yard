package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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
	resumes       string // ID of the session to continue, if any
	width, height int
}

func (s starter) warn(err error) { fmt.Fprintln(s.stderr, "sy: warning:", err) }

// here starts a session in the current directory and attaches this terminal.
func (s starter) here(ctx context.Context, accountName string, claudeArgs []string) error {
	width, height, err := terminalSize()
	if err != nil {
		return err
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	env := launch.CleanEnv(os.Environ())
	server, id, err := s.start(ctx, options{dir: dir, env: env, account: accountName, claudeArgs: claudeArgs, width: width, height: height})
	if err != nil {
		return err
	}
	return attach(ctx, server, id, tmux.Args("attach-session", "-t", id))
}

// terminalSize also makes sure that there is a terminal: a session that none
// can attach to would be left behind.
func terminalSize() (width, height int, err error) {
	width, height, err = term.GetSize(int(os.Stdout.Fd()))
	if err != nil || !term.IsTerminal(int(os.Stdin.Fd())) {
		return 0, 0, errors.New("starting a session needs a terminal")
	}
	return width, height, nil
}

// attach replaces this process with a tmux client. It returns only on failure.
func attach(ctx context.Context, server tmux.Server, id string, args []string) error {
	bin, err := exec.LookPath("tmux")
	if err != nil {
		return err
	}
	// An interrupt from now on must not hide a session that runs.
	if !server.Exists(context.WithoutCancel(ctx), id) {
		return errors.New("the session ended at once; run claude without sy to see its output")
	}
	return fmt.Errorf("attach to the session: %w", syscall.Exec(bin, append([]string{"tmux"}, args...), server.Env))
}

// beside asks for a directory, starts a session there with the environment of
// the session whose process is pid, and shows it on the client that asked. It
// returns errGaveUp when the user chooses no directory.
func (s starter) beside(ctx context.Context, pid int, client string) error {
	current, env, err := launch.FromProcess(procRoot, pid)
	if err != nil { // it has just ended, or failed
		current, env = "", launch.CleanEnv(os.Environ())
	}
	dir, err := pickDir(ctx, s.files, current)
	if err != nil {
		return err
	}
	if dir == "" {
		return errGaveUp
	}
	server, id, err := s.start(ctx, options{dir: dir, env: env, width: 80, height: 24})
	if err != nil {
		return err
	}
	return server.Show(ctx, client, id)
}

// fromBoard asks for a directory and starts a session there, in the terminal of
// the board, which returns when the session ends. It returns errGaveUp likewise.
func (s starter) fromBoard(ctx context.Context) error {
	width, height, err := terminalSize()
	if err != nil {
		return err
	}
	current, err := os.Getwd()
	if err != nil {
		current = "" // deleted under the board
	}
	dir, err := pickDir(ctx, s.files, current)
	if err != nil {
		return err
	}
	if dir == "" {
		return errGaveUp
	}
	server, id, err := s.start(ctx, options{dir: dir, env: launch.CleanEnv(os.Environ()), width: width, height: height})
	if err != nil {
		return err
	}
	return attach(ctx, server, id, server.AttachFromBoard(id))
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
		Argv: []string{server.Self, "_pane", path}, Width: o.width, Height: o.height, Account: o.account, Dir: o.dir, Resumes: o.resumes})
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
	// Like claude-swap, follow links: the mapping of the repository that holds the
	// link must not change.
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	project := repo.Root(dir)
	chosen, err := launch.Choose(ctx, os.Stdin, s.stdout, accounts, project, true)
	if err != nil {
		return "", err
	}
	number := strconv.Itoa(chosen.Account.Number)
	if chosen.Remember {
		if _, err := command.Output(ctx, "cswap", "map", number, project); err != nil {
			s.warn(fmt.Errorf("the account is not remembered: %w", err))
		}
	}
	return number, nil
}
