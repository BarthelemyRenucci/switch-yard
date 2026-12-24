package main

import (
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
		env := launch.WithoutCredentials(launch.CleanEnv(os.Environ()))
		if s.ConfigDir != files.ClaudeDir() {
			env = append(env, "CLAUDE_CONFIG_DIR="+s.ConfigDir)
		}
		return fmt.Errorf("%s: %w", path, syscall.Exec(path, []string{"claude", "attach", job}, env))
	}
	return errors.Join(fmt.Errorf("no background session %q", job), o.SessionsErr)
}
