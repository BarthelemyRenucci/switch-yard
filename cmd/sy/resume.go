package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"syscall"
	"time"

	"github.com/BarthelemyRenucci/switch-yard/internal/account"
	"github.com/BarthelemyRenucci/switch-yard/internal/feed"
	"github.com/BarthelemyRenucci/switch-yard/internal/index"
	"github.com/BarthelemyRenucci/switch-yard/internal/launch"
	"github.com/BarthelemyRenucci/switch-yard/internal/store"
	"github.com/BarthelemyRenucci/switch-yard/internal/tmux"
)

// resume continues an ended session in this terminal. fromBoard makes the board
// return when the session ends.
func (s starter) resume(ctx context.Context, id string, fromBoard bool) error {
	width, height, err := terminalSize()
	if err != nil {
		return err
	}
	env := launch.CleanEnv(os.Environ())
	server, tmuxID, err := s.startAgain(ctx, id, options{env: env, width: width, height: height})
	if err != nil {
		return err
	}
	if fromBoard {
		return attach(ctx, server, tmuxID, server.AttachFromBoard(tmuxID))
	}
	return attach(ctx, server, tmuxID, tmux.Args("attach-session", "-t", tmuxID))
}

// resumeBeside continues an ended session with the environment of the session
// whose process is pid, and shows it on the client that asked.
func (s starter) resumeBeside(ctx context.Context, id string, pid int, client string) error {
	_, env, err := launch.FromProcess(procRoot, pid)
	if err != nil { // it has just ended, or failed
		env = launch.CleanEnv(os.Environ())
	}
	server, tmuxID, err := s.startAgain(ctx, id, options{env: env, width: 80, height: 24})
	if err != nil {
		return err
	}
	return joinError(server.Show(ctx, client, tmuxID))
}

// startAgain resumes a session with its own account and directory. Claude Code
// would corrupt or copy a conversation opened twice, so a session that runs is
// joined, or refused when it runs elsewhere.
func (s starter) startAgain(ctx context.Context, id string, o options) (server tmux.Server, tmuxID string, err error) {
	if server, err = newServer(o.env); err != nil {
		return server, "", err
	}
	if tmuxID, err = s.running(ctx, server, id); err != nil || tmuxID != "" {
		return server, tmuxID, err
	}
	history, err := s.updatedIndex(ctx)
	if err != nil {
		return server, "", err
	}
	defer history.Close()
	v, err := history.Get(ctx, id)
	if err != nil {
		return server, "", err
	}
	if _, err := os.Stat(v.Path); err != nil {
		return server, "", errors.New("the transcript of this session no longer exists")
	}
	if info, err := os.Stat(v.Facts.CWD); err != nil || !info.IsDir() {
		return server, "", fmt.Errorf("the directory of this session no longer exists: %s", v.Facts.CWD)
	}
	if o.account, err = s.ownerAccount(ctx, v); err != nil {
		return server, "", err
	}
	o.dir, o.resumes, o.claudeArgs = v.Facts.CWD, id, []string{"--resume", id}

	// Another sy may be resuming it too. The lock covers the time until tmux
	// knows which session this one continues, but not the question above.
	unlock, err := lock(ctx, s.files.ResumeLock())
	if err != nil {
		return server, "", err
	}
	defer unlock()
	if tmuxID, err = s.running(ctx, server, id); err != nil || tmuxID != "" {
		return server, tmuxID, err
	}
	if server, tmuxID, err = s.start(ctx, o); err != nil {
		return server, "", err
	}
	if v.Archived {
		if err := history.Archive(ctx, id, false); err != nil {
			s.warn(err)
		}
	}
	return server, tmuxID, nil
}

// running returns the tmux session where a session runs, or "" when it has
// ended. It fails when the session runs elsewhere, or when that is not certain.
func (s starter) running(ctx context.Context, server tmux.Server, id string) (tmuxID string, err error) {
	if id == "" { // that of a session which has not registered
		return "", errors.New("no session ID")
	}
	live := feed.Live(ctx, s.files, server, procRoot)
	for _, c := range live.Cards {
		if c.ID == id && c.TmuxID != "" {
			return c.TmuxID, nil
		}
	}
	if live.Running[id] {
		return "", errors.New("this session already runs outside sy")
	}
	if path, ok := live.Elsewhere[id]; ok {
		return "", fmt.Errorf("maybe running in a container; sy doctor says more: %s", path)
	}
	if live.RunningErr != nil {
		return "", fmt.Errorf("cannot tell whether it still runs; see sy doctor: %w", live.RunningErr)
	}
	return "", nil
}

// lock waits for an exclusive lock on a file, which the system releases if this
// process dies.
func lock(ctx context.Context, path string) (unlock func(), err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			f.Close()
			return nil, fmt.Errorf("lock %s: %w", path, err)
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func (s starter) updatedIndex(ctx context.Context) (*store.Store, error) {
	notice := time.AfterFunc(time.Second, func() { fmt.Fprintln(s.stdout, "Updating the index...") })
	defer notice.Stop()
	opened, err := store.Open(ctx, s.files.Index())
	if err != nil {
		return nil, err
	}
	if _, err := index.Update(ctx, opened, s.files.Projects()); err != nil {
		s.warn(err) // the session may be known all the same
	}
	return opened, nil
}

// ownerAccount returns the account a session was opened with. When it is not
// managed any more, the user decides: a conversation must not move to another
// account by itself.
func (s starter) ownerAccount(ctx context.Context, v store.Session) (string, error) {
	accounts, err := account.Load(s.files.SwapAccounts())
	if a, ok := accounts.Find(v.Facts.Owner); ok && v.Facts.Owner.AccountUUID != "" {
		return strconv.Itoa(a.Number), nil
	}
	if len(accounts) == 0 {
		return "", errors.Join(errors.New("claude-swap manages no account"), err)
	}
	fmt.Fprintln(s.stdout, "The account of this session is unknown.")
	chosen, err := launch.Choose(ctx, os.Stdin, s.stdout, accounts, v.Facts.CWD, false)
	if err != nil {
		return "", err
	}
	return strconv.Itoa(chosen.Account.Number), nil
}
