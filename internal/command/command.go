// Package command runs external programs.
package command

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const (
	timeout = 10 * time.Second
	// grace bounds the wait for output pipes that a surviving child of the
	// program keeps open.
	grace = time.Second
)

// Output runs a program without a shell and returns its standard output. The
// error includes what the program wrote to standard error.
func Output(ctx context.Context, name string, args ...string) (string, error) {
	return Program{}.Output(ctx, name, args...)
}

// OutputEnv is Output with an explicit environment.
func OutputEnv(ctx context.Context, env []string, name string, args ...string) (string, error) {
	return Program{Env: env}.Output(ctx, name, args...)
}

// Program says how to run a program. The zero value suits most of them.
type Program struct {
	Env     []string      // nil means the environment of sy
	Dir     string        // empty means the current directory
	Input   string        // for its standard input
	Timeout time.Duration // 0 means 10 seconds

	grace time.Duration // replaced in tests
}

// Output runs the program without a shell and returns its standard output, also
// when it fails. When time is up, the programs it started are stopped too.
func (p Program) Output(ctx context.Context, name string, args ...string) (string, error) {
	if p.Timeout == 0 {
		p.Timeout = timeout
	}
	if p.grace == 0 {
		p.grace = grace
	}
	ctx, cancel := context.WithTimeout(ctx, p.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env, cmd.Dir, cmd.WaitDelay = p.Env, p.Dir, p.grace
	if p.Input != "" {
		cmd.Stdin = strings.NewReader(p.Input)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	out, err := cmd.Output()
	if err == nil || errors.Is(err, exec.ErrWaitDelay) && ctx.Err() == nil { // the program itself succeeded
		return string(out), nil
	}
	if ctx.Err() != nil {
		if cmd.Process != nil { // those that did not end when asked to
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		return string(out), fmt.Errorf("%s: %w", name, ctx.Err())
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && len(exit.Stderr) > 0 {
		return string(out), fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(exit.Stderr)))
	}
	return string(out), fmt.Errorf("%s: %w", name, err)
}
