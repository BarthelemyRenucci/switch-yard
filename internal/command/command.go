// Package command runs external programs.
package command

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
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
	return output(ctx, timeout, grace, nil, name, args...)
}

// OutputEnv is Output with an explicit environment.
func OutputEnv(ctx context.Context, env []string, name string, args ...string) (string, error) {
	return output(ctx, timeout, grace, env, name, args...)
}

func output(ctx context.Context, timeout, grace time.Duration, env []string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = grace
	cmd.Env = env // nil means the environment of sy
	out, err := cmd.Output()
	if err == nil || errors.Is(err, exec.ErrWaitDelay) { // the program itself succeeded
		return string(out), nil
	}
	if ctx.Err() != nil {
		return "", fmt.Errorf("%s: %w", name, ctx.Err())
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && len(exit.Stderr) > 0 {
		return "", fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(exit.Stderr)))
	}
	return "", fmt.Errorf("%s: %w", name, err)
}
