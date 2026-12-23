package command

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestOutput(t *testing.T) {
	// The argument would run a command if a shell were involved.
	out, err := Output(context.Background(), "echo", "$(id) ; é")
	if err != nil || out != "$(id) ; é\n" {
		t.Errorf("got %q, %v", out, err)
	}
}

func TestOutputErrors(t *testing.T) {
	_, err := Output(context.Background(), "sh", "-c", "echo out; echo broken >&2; exit 3")
	if err == nil || !strings.Contains(err.Error(), "broken") || !strings.Contains(err.Error(), "exit status 3") {
		t.Errorf("failure: got %v", err)
	}
	if _, err = Output(context.Background(), "sy-no-such-program"); err == nil {
		t.Error("missing program: want an error")
	}
}

func TestOutputIsBounded(t *testing.T) {
	start := time.Now()
	_, err := output(context.Background(), 50*time.Millisecond, 50*time.Millisecond, nil, "sleep", "20")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("hanging program: got %v", err)
	}
	// The program ends at once, but its child keeps standard output open.
	out, err := output(context.Background(), 10*time.Second, 50*time.Millisecond, nil, "sh", "-c", "sleep 20 & echo done")
	if err != nil || out != "done\n" {
		t.Errorf("lingering child: got %q, %v", out, err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("took %v", d)
	}
}

func TestOutputEnv(t *testing.T) {
	t.Setenv("SY_OUTER", "leaked")
	out, err := OutputEnv(context.Background(), []string{"SY_INNER=1"}, "/bin/sh", "-c", "echo $SY_INNER$SY_OUTER")
	if err != nil || out != "1\n" {
		t.Errorf("got %q, %v", out, err)
	}
}
