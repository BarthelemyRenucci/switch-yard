package command

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
	_, err := Program{Timeout: 50 * time.Millisecond, grace: 50 * time.Millisecond}.Output(context.Background(), "sleep", "20")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("hanging program: got %v", err)
	}
	// The program ends at once, but its child keeps standard output open.
	out, err := Program{grace: 50 * time.Millisecond}.Output(context.Background(), "sh", "-c", "sleep 20 & echo done")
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

func TestProgram(t *testing.T) {
	dir := t.TempDir()
	out, err := Program{Dir: dir, Input: "typed"}.Output(context.Background(), "sh", "-c", "pwd; cat; exit 1")
	if err == nil || out != dir+"\ntyped" {
		t.Errorf("got %q, %v", out, err)
	}
}

// A wrapper may leave the program it runs behind, even one that ignores SIGTERM.
func TestTimeoutStopsTheWholeGroup(t *testing.T) {
	file := filepath.Join(t.TempDir(), "pid")
	script := `sh -c 'trap "" TERM; echo $$ > "$0"; while :; do sleep 0.1; done' "$0" & wait`
	_, err := Program{Timeout: time.Second, grace: 50 * time.Millisecond}.Output(context.Background(), "sh", "-c", script, file)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	stat := "/proc/" + strings.TrimSpace(string(data)) + "/stat"
	for range 100 {
		if s, err := os.ReadFile(stat); err != nil || strings.Contains(string(s), ") Z ") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Error("the program is still running")
}
