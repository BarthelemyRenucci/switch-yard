package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sy(args ...string) (code int, stdout, stderr string) {
	var out, errOut strings.Builder
	code = run(context.Background(), args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestUsage(t *testing.T) {
	if code, out, _ := sy("help"); code != 0 || out != usage {
		t.Errorf("help: got %d, %q", code, out)
	}
	for _, args := range [][]string{{"nope"}, {"doctor", "extra"}, {"-a"}, {"-z"}, {"-a", "1", "prompt"}, {"_status", "x", "0"}} {
		if code, out, errOut := sy(args...); code != 2 || out != "" || errOut != usage {
			t.Errorf("%v: got %d, %q, %q", args, code, out, errOut)
		}
	}
}

// TestDoctor uses the real /proc, with this test process as the live session.
func TestDoctor(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, "bin")
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("PATH", bin)
	t.Setenv("TMUX_TMPDIR", home)
	for _, name := range []string{"tmux", "claude", "cswap"} {
		write("bin/"+name, "#!/bin/sh\n[ \"$1\" = -L ] && exit\necho 'fake 9.9'\n")
	}
	stat, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(string(stat[strings.LastIndex(string(stat), ")")+1:]))
	pid := os.Getpid()
	write("data/claude-swap/sequence.json", `{"accounts":{"1":{"email":"a@example.com"}}}`)
	write(".claude/projects/.keep", "")
	write(fmt.Sprintf(".claude/sessions/%d.json", pid),
		fmt.Sprintf(`{"pid":%d,"procStart":%q,"sessionId":"x","status":"busy"}`, pid, fields[19]))

	code, out, errOut := sy("doctor")
	if code != 0 || errOut != "" || !strings.Contains(out, "1 live") || !strings.Contains(out, "fake 9.9") {
		t.Errorf("got %d, stderr %q:\n%s", code, errOut, out)
	}
	if err := os.Remove(filepath.Join(bin, "cswap")); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := sy("doctor"); code != 1 || !strings.Contains(out, "FAIL  cswap") {
		t.Errorf("without cswap: got %d:\n%s", code, out)
	}
}
