package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"github.com/BarthelemyRenucci/switch-yard/internal/launch"
	"github.com/BarthelemyRenucci/switch-yard/internal/layout"
	"github.com/BarthelemyRenucci/switch-yard/internal/overview"
)

// attachBackground becomes Claude Code, showing a session that runs in its background. It
// only knows those of its configuration directory, which sy finds.
func attachBackground(files layout.Layout, job string) error {
	o := overview.Read(files, procRoot)
	for _, s := range o.Sessions {
		if !s.Background() || s.Job != job || strings.HasPrefix(job, "-") { // not an option
			continue
		}
		path, err := exec.LookPath("claude")
		if err != nil {
			return err
		}
		return fmt.Errorf("%s: %w", path, syscall.Exec(path, []string{"claude", "attach", job}, jobEnv(files, s)))
	}
	return errors.Join(fmt.Errorf("no background session %q", job), o.SessionsErr)
}

// jobEnv is the environment in which Claude Code finds a background session.
func jobEnv(files layout.Layout, s overview.Session) []string {
	env := launch.WithoutCredentials(launch.CleanEnv(os.Environ()))
	if s.ConfigDir != files.ClaudeDir() {
		env = append(env, "CLAUDE_CONFIG_DIR="+s.ConfigDir)
	}
	return env
}

// endShownJob ends and archives the background session that the terminal of a
// process shows, if any: it would go on without the terminal. Claude Code keeps
// its conversation.
func endShownJob(ctx context.Context, files layout.Layout, pid int) error {
	o := overview.Read(files, procRoot)
	for _, s := range o.Sessions {
		job, ok := o.Shown(s)
		if s.PID != pid || !ok || strings.HasPrefix(job.Job, "-") { // not an option
			continue
		}
		cmd := exec.Command("claude", "stop", job.Job)
		cmd.Env = jobEnv(files, job)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // the terminal closes without waiting for it
		return errors.Join(archive(ctx, files, job.ID, true), cmd.Start())
	}
	return nil
}
