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
	for _, args := range [][]string{{"nope"}, {"doctor", "extra"}, {"index", "extra"}, {"-a"}, {"-z"}, {"-a", "1", "prompt"}, {"_status", "x", "0"}} {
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

func TestIndexAndFind(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "")
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	transcript := func(day int, title, account string) string {
		return fmt.Sprintf(`{"type":"user","cwd":"/no/app\u001b","timestamp":"2026-01-%02dT12:00:00Z","message":{"content":"hello"}}
{"type":"ai-title","aiTitle":"%s"}
{"type":"session-owner","accountUuid":%q}
`, day, title, account)
	}
	if code, out, _ := sy("find"); code != 0 || out != "no session found\n" {
		t.Errorf("nothing yet: got %d, %q", code, out)
	}
	write(".local/share/claude-swap/sequence.json", `{"accounts":{"2":{"email":"b@example.com","uuid":"u2"}}}`)
	write(".claude/projects/p/one.jsonl", transcript(1, `Fix\u001b[31m login`, "u2")+"broken\n")
	write(".claude/projects/p/two.jsonl", transcript(2, "Write docs", "other"))
	if code, out, errOut := sy("index"); code != 0 || errOut != "" || out != "2 transcripts, 2 updated\n1 lines could not be read\n" {
		t.Errorf("index: got %d, %q, %q", code, out, errOut)
	}
	if code, out, _ := sy("find"); code != 0 || out != "2026-01-02   ?  two  app                   Write docs\n"+
		"2026-01-01   2  one  app                   Fix [31m login\n" {
		t.Errorf("find: got %d\n%s", code, out)
	}
	// Several words, and a session that the index does not know yet.
	write(".claude/projects/p/three.jsonl", transcript(3, "Login page", "u2"))
	if _, out, _ := sy("find", "log", "PAGE"); strings.Count(out, "\n") != 1 || !strings.Contains(out, "three") {
		t.Errorf("find words: got\n%s", out)
	}
	for i := range findLimit {
		write(fmt.Sprintf(".claude/projects/q/s%d.jsonl", i), transcript(4, "many", ""))
	}
	if _, out, _ := sy("find"); strings.Count(out, "\n") != findLimit+1 || !strings.Contains(out, "more than 50") {
		t.Errorf("limit: got\n%s", out)
	}
	// What can be read is searched despite the rest.
	if err := os.Symlink("/nowhere", filepath.Join(home, ".claude/projects/p/bad\x1b.jsonl")); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := sy("find", "docs"); code != 0 || !strings.Contains(out, "two") || !strings.Contains(errOut, "warning") || strings.Contains(errOut, "\x1b") {
		t.Errorf("got %d, %q, %q", code, out, errOut)
	}
	if code, _, errOut := sy("index"); code != 1 || strings.Contains(errOut, "\x1b") {
		t.Errorf("index: got %d, %q", code, errOut)
	}
}
