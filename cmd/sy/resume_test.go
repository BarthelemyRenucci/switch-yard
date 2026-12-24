package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// past writes the transcript of an ended session, opened by an account.
func (w *world) past(id, dir, account string) {
	w.t.Helper()
	w.write(".claude/projects/p/"+id+".jsonl", fmt.Sprintf(`{"type":"user","cwd":%q,"timestamp":%q,"message":{"content":"ask %s"}}
{"type":"session-owner","accountUuid":%q}
`, dir, time.Now().Add(-time.Hour).UTC().Format(time.RFC3339), id, account))
}

// launched returns the arguments that claude-swap received last.
func (w *world) launched() string {
	logs := w.logs("args.")
	if len(logs) == 0 {
		return ""
	}
	return strings.Join(strings.Fields(logs[len(logs)-1]), " ")
}

func TestResume(t *testing.T) {
	w := newWorld(t)
	w.keepTerminals()
	w.past("old", w.home+"/repo", "u1")
	term := w.terminal(w.home, nil, "resume", "old")
	w.started(1)
	w.eventually("attached", func() bool { return len(w.shown()) == 1 })
	if got := w.launched(); got != "run 1 -- --resume old" { // u2 is the default login
		t.Errorf("launched %q", got)
	}
	if got := strings.TrimSpace(w.logs("pwd.")[0]); got != w.home+"/repo" {
		t.Errorf("in %s", got)
	}
	// Once more: it runs, so this terminal joins it.
	w.terminal(w.home, nil, "resume", "old")
	w.eventually("joined", func() bool { return len(w.shown()) == 2 })
	if n := len(w.sessions()); n != 1 {
		t.Errorf("%d sessions, want 1", n)
	}
	// It is archived when the user ends it, and leaves the archive when resumed.
	w.outer("send-keys", "-t", term, "C-x", "k")
	w.eventually("question", func() bool { return strings.Contains(w.screen(term), "(y/n)") })
	w.outer("send-keys", "-t", term, "y")
	w.eventually("ended", func() bool { return len(w.sessions()) == 0 })
	board := w.terminal(w.home, nil, "board")
	w.eventually("archived", func() bool { return strings.Contains(w.screen(board), "ARCHIVED 1") })
	w.terminal(w.home, nil, "resume", "old")
	w.started(2)
	w.inner("kill-session", "-t", w.sessions()[0])
	w.eventually("not archived any more", func() bool {
		s := w.screen(board)
		return strings.Contains(s, "DONE 1") && strings.Contains(s, "ARCHIVED 0")
	})
}

// Resumes at the same time must not open the conversation twice, even before Claude
// Code registers it.
func TestResumeWhileItStarts(t *testing.T) {
	w := newWorld(t)
	w.past("old", w.home, "u1")
	w.write("asks-first", "")
	const terminals = 5
	for range terminals {
		w.terminal(w.home, nil, "resume", "old")
	}
	w.started(1)
	w.eventually("all attached", func() bool { return len(w.shown()) == terminals })
	if n := len(w.sessions()); n != 1 {
		t.Errorf("%d sessions, want 1", n)
	}
}

// The conversation must not open twice either when the setup of tmux fails, or
// is interrupted, before Claude Code registers.
func TestResumeAfterAFailedSetup(t *testing.T) {
	for name, action := range map[string]string{"fails": "exit 1", "interrupted": "touch $HOME/log/configuring; exec sleep 5"} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.past("old", w.home, "u1")
			w.write("asks-first", "")
			w.failingTmux("source-file", action)
			first := w.terminal(w.home, nil, "resume", "old")
			w.started(1)
			if name == "interrupted" {
				w.eventually("configuring", func() bool { return len(w.logs("configuring")) == 1 })
				w.outer("send-keys", "-t", first, "C-c")
			}
			w.eventually("attached", func() bool { return len(w.shown()) == 1 })
			w.terminal(w.home, nil, "resume", "old")
			w.eventually("joined", func() bool { return len(w.shown()) == 2 })
			if n := len(w.sessions()); n != 1 {
				t.Errorf("%d sessions, want 1", n)
			}
		})
	}
}

// process starts a program and registers it as Claude Code would.
func (w *world) process(id, more string) {
	w.t.Helper()
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", cmd.Process.Pid))
	if err != nil {
		w.t.Fatal(err)
	}
	fields := strings.Fields(string(stat[strings.LastIndex(string(stat), ")")+1:]))
	w.write(fmt.Sprintf(".claude/sessions/%d.json", cmd.Process.Pid),
		fmt.Sprintf(`{"pid":%d,"procStart":%q,"sessionId":%q,"status":"idle"%s}`, cmd.Process.Pid, fields[19], id, more))
}

// refuses checks that sy resume fails with a message.
func (w *world) refuses(id, want string) {
	w.t.Helper()
	// The shell keeps the terminal open: tmux can lose the last output of one that
	// closes at once.
	w.write("shell", fmt.Sprintf("#!/bin/sh\n'%s' \"$@\"\necho \"exit $?\"\nsleep 60\n", w.self))
	self := w.self
	w.self = filepath.Join(w.home, "shell")
	term := w.terminal(w.home, nil, "resume", id)
	w.self = self
	w.eventually(id, func() bool { s := w.screen(term); return strings.Contains(s, want) && strings.Contains(s, "exit 1") })
	if n := len(w.sessions()); n != 0 {
		w.t.Errorf("%s: %d sessions were started", id, n)
	}
}

func TestResumeRefusals(t *testing.T) {
	w := newWorld(t)
	w.past("moved", w.home+"/deleted", "u1")
	w.past("running", w.home, "u1")
	w.process("running", "")
	w.past("script", w.home, "u1")
	w.process("script", `,"entrypoint":"sdk-cli"`)
	w.past("container", w.home, "u1")
	w.write(".claude/sessions/1.json", `{"pid":1,"procStart":"1","sessionId":"container","pidDomain":"linux:other:pid:[1]"}`)
	w.past("lost", w.home, "u1")
	if out, err := w.try(w.self, "index"); err != nil {
		t.Fatal(out)
	}
	if err := os.Remove(filepath.Join(w.home, ".claude/projects/p/lost.jsonl")); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{
		"moved": "directory of this session no longer exists", "running": "already runs outside sy", "script": "already runs outside sy",
		"container": "maybe running in a container", "lost": "transcript of this session no longer exists", "absent": "no session", "": "no session ID",
	} {
		w.refuses(id, want)
	}
	// Any session could be behind an entry that makes no sense.
	w.past("fine", w.home, "u1")
	w.write(".claude/sessions/4194305.json", `{"pid":4194305,"sess`)
	w.refuses("fine", "cannot tell whether it still runs")
}

// Without an answer from tmux, a session that has not registered yet would be
// opened twice.
func TestResumeWithoutAnswerFromTmux(t *testing.T) {
	w := newWorld(t)
	w.past("old", w.home, "u1")
	w.failingTmux("list-panes", "echo boom >&2; exit 1")
	w.refuses("old", "cannot tell whether it still runs")
}

func TestResumeError(t *testing.T) {
	for output, want := range map[string]string{
		"sy: warning: odd\nsy: moved: a\nb\n": "moved: a",
		"sy: warning: odd\n[detached]\n":      "cannot be opened",
		"":                                    "cannot be opened",
	} {
		if err := resumeError(output); !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v", output, err)
		}
	}
}

// Problems that say nothing about what runs must not prevent resuming.
func TestResumeDespiteOtherProblems(t *testing.T) {
	w := newWorld(t)
	w.write(".local/share/claude-swap/sequence.json", `{"accounts":{"odd":{},"1":{"email":"a@example.com","uuid":"u1"}}}`)
	w.past("old", w.home, "u1")
	w.terminal(w.home, nil, "resume", "old")
	w.started(1)
}

// An account without an ID must not match a session without an owner.
func TestResumeWithoutOwner(t *testing.T) {
	w := newWorld(t)
	w.write(".local/share/claude-swap/sequence.json", `{"accounts":{"1":{"email":"a@example.com"},"2":{"email":"b@example.com","uuid":"u2"}}}`)
	w.past("old", w.home, "")
	term := w.terminal(w.home, nil, "resume", "old")
	w.eventually("question", func() bool { return strings.Contains(w.screen(term), "account of this session is unknown") })
}

// Closing the error of a failed resume is not archiving, and does not have to
// be done before trying again.
func TestFailedResume(t *testing.T) {
	w := newWorld(t)
	w.write(".local/share/claude-swap/sequence.json", `{"accounts":{"9":{"email":"z@example.com","uuid":"u9"}}}`)
	w.past("old", w.home, "u9")
	term := w.terminal(w.home, nil, "resume", "old")
	w.eventually("error", func() bool { return strings.Contains(w.screen(term), "no such account") })
	w.terminal(w.home, nil, "resume", "old")
	w.eventually("second try", func() bool { return len(w.sessions()) == 2 })
	board := w.terminal(w.home, nil, "board")
	w.eventually("ended", func() bool { return strings.Contains(w.screen(board), "DONE 1") })
	w.outer("send-keys", "-t", term, "C-x", "k")
	w.eventually("question", func() bool { return strings.Contains(w.screen(term), "(y/n)") })
	w.outer("send-keys", "-t", term, "y")
	w.eventually("closed", func() bool { return len(w.sessions()) == 1 })
	board = w.terminal(w.home, nil, "board") // a new one reads the current state
	w.eventually("not archived", func() bool { return strings.Contains(w.screen(board), "DONE 1") })
}

// The popup also works over a session that failed, which has no environment.
func TestInterruptedQuestionInThePopup(t *testing.T) {
	w := newWorld(t)
	w.past("old", w.home, "someone else")
	term := w.terminal(w.home, nil, "-a", "9")
	w.eventually("error", func() bool { return strings.Contains(w.screen(term), "no such account") })
	w.inner("set-option", "-g", "assume-paste-time", "0")
	w.outer("send-keys", "-t", term, "C-x", "b")
	w.eventually("board", func() bool { return strings.Contains(w.screen(term), "DONE 1") })
	w.outer("send-keys", "-t", term, "C-f", "Enter")
	w.eventually("question", func() bool { return strings.Contains(w.screen(term), "Account number:") })
	w.outer("send-keys", "-t", term, "C-c")
	w.eventually("back on the board", func() bool {
		s := w.screen(term)
		return strings.Contains(s, "DONE 1") && strings.Contains(s, "cancelled")
	})
	if n := len(w.sessions()); n != 1 {
		t.Errorf("%d sessions, want 1", n)
	}
}

func TestInterruptedQuestionReturnsToTheBoard(t *testing.T) {
	w := newWorld(t)
	w.past("old", w.home, "someone else")
	board := w.terminal(w.home, nil, "board")
	w.eventually("card", func() bool { return strings.Contains(w.screen(board), "ask old") })
	w.outer("send-keys", "-t", board, "Enter")
	w.eventually("question", func() bool { return strings.Contains(w.screen(board), "Account number:") })
	w.outer("send-keys", "-t", board, "C-c")
	w.eventually("back on the board", func() bool { return strings.Contains(w.screen(board), "DONE 1") })
	w.outer("send-keys", "-t", board, "C-n") // clears the message, so the board still answers
	if n := len(w.sessions()); n != 0 {
		t.Errorf("%d sessions were started", n)
	}
}

func TestResumeAsksForAnUnknownAccount(t *testing.T) {
	w := newWorld(t)
	w.past("old", w.home+"/repo", "someone else")
	w.terminal(w.home, nil, "-a", "1") // tmux could show it when the other one ends
	w.started(1)
	board := w.terminal(w.home, nil, "board")
	w.eventually("card", func() bool {
		s := w.screen(board)
		return strings.Contains(s, "ask old") && strings.Contains(s, "NEEDS YOU 1")
	})
	w.outer("send-keys", "-t", board, "C-f", "Enter")
	w.eventually("question", func() bool {
		s := w.screen(board)
		return strings.Contains(s, "account of this session is unknown") && strings.Contains(s, "Account number:")
	})
	w.outer("send-keys", "-t", board, "2", "Enter")
	w.started(2)
	if all := strings.Join(strings.Fields(strings.Join(w.logs("args."), " ")), " "); !strings.Contains(all, "run 2 -- --resume old") {
		t.Errorf("launched %q", all)
	}
	w.eventually("attached", func() bool { return len(w.shown()) == 2 })
	// The keys reach Claude Code, not a prompt left behind.
	w.outer("send-keys", "-t", board, "-l", "typed")
	w.eventually("echo", func() bool { return strings.Contains(w.screen(board), "typed") })
	if len(w.logs("map")) > 0 {
		t.Error("the answer was remembered")
	}
	w.inner("kill-session", "-t", "$1")
	w.eventually("back on the board", func() bool { return strings.Contains(w.screen(board), "DONE 1") })
}

func TestResumeFromThePopup(t *testing.T) {
	w := newWorld(t)
	w.past("old", w.home+"/repo", "u2")
	w.past("gone", w.home+"/deleted", "u2")
	w.terminal(w.home, nil, "-a", "1") // tmux starts with an environment that has no mark
	w.started(1)
	term := w.terminal(w.home, []string{"MARK=kept", "ANTHROPIC_API_KEY=secret"}, "-a", "1")
	w.started(2)
	w.eventually("attached", func() bool { return len(w.shown()) == 2 })
	client := w.outer("display-message", "-p", "-t", term, "#{pane_tty}")
	w.outer("send-keys", "-t", term, "C-x", "b")
	w.eventually("board", func() bool { return strings.Contains(w.screen(term), "DONE 2") })
	w.outer("send-keys", "-t", term, "C-s")
	w.outer("send-keys", "-t", term, "-l", "gone")
	w.eventually("found", func() bool { // the mark tells the result from the words
		return strings.Contains(w.screen(term), "█ ask gone")
	})
	w.outer("send-keys", "-t", term, "Enter")
	w.eventually("reason", func() bool { return strings.Contains(w.screen(term), "no longer exists") })
	w.outer("send-keys", "-t", term, "C-g", "C-s")
	w.outer("send-keys", "-t", term, "-l", "ask old")
	w.eventually("found", func() bool { // the mark tells the result from the words
		return strings.Contains(w.screen(term), "█ ask old")
	})
	w.outer("send-keys", "-t", term, "Enter")
	w.started(3)
	w.eventually("shown here", func() bool {
		return w.shown()[client] == "$2" && !strings.Contains(w.screen(term), "Search")
	})
	marked := 0
	for _, env := range w.logs("env.") {
		marked += strings.Count(env, "MARK=kept")
		if strings.Contains(env, "secret") {
			t.Error("a session has the credentials of another one")
		}
	}
	if marked != 2 {
		t.Errorf("%d sessions have the environment of the shell, want 2", marked)
	}
}
