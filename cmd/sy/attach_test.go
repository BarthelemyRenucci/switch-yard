package main

import (
	"os"
	"strings"
	"testing"

	"github.com/BarthelemyRenucci/switch-yard/internal/store"
)

func TestAttach(t *testing.T) {
	w := newWorld(t)
	w.write("bin/claude", "#!/bin/sh\necho \"$*, dir ${CLAUDE_CONFIG_DIR-unset}$ANTHROPIC_API_KEY\"\n")
	w.env = append(w.env, "CLAUDE_CONFIG_DIR=/elsewhere", "ANTHROPIC_API_KEY=secret")
	w.process("s1", `,"kind":"bg","jobId":"j1"`)
	w.process("s4", `,"kind":"bg","jobId":"--help"`)
	w.process("s3", `,"kind":"interactive","jobId":"j3"`)
	// The next one belongs to the profile of an account.
	const profile = "/.local/share/claude-swap/sessions/2-b"
	entries, err := os.ReadDir(w.home + "/.claude/sessions")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data, err := os.ReadFile(w.home + "/.claude/sessions/" + e.Name())
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), `"j1"`) {
			w.write(profile[1:]+"/sessions/"+e.Name(), strings.NewReplacer(`"j1"`, `"j2"`, `"s1"`, `"s2"`).Replace(string(data)))
		}
	}
	for job, want := range map[string]string{
		"j1": "attach j1, dir unset", "j2": "attach j2, dir " + w.home + profile,
		"--help": `sy: no background session "--help"`,
		"j3":     `sy: no background session "j3"`, "": `sy: no background session ""`,
	} {
		if out, err := w.try(w.self, "attach", job); out != want || (err == nil) != strings.HasPrefix(want, "attach") {
			t.Errorf("%q: got %q, %v, want %q", job, out, err, want)
		}
	}
}

// C-x k in a terminal that shows a background session ends that one too.
func TestEndingATerminalEndsTheJobItShows(t *testing.T) {
	w := newWorld(t)
	w.write("bin/claude", "#!/bin/sh\necho \"$*\" >> \"$HOME/log/claude\"\n")
	w.process("parent", `,"kind":"interactive","parkedJobId":"j1"`)
	w.process("plain", `,"kind":"interactive"`)
	w.process("job", `,"kind":"bg","jobId":"j1"`)
	w.process("other", `,"kind":"bg","jobId":"j2"`)
	pids := map[string]string{}
	entries, err := os.ReadDir(w.home + "/.claude/sessions")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data, err := os.ReadFile(w.home + "/.claude/sessions/" + e.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"parent", "plain"} {
			if strings.Contains(string(data), `"sessionId":"`+id+`"`) {
				pids[id] = strings.TrimSuffix(e.Name(), ".json")
			}
		}
	}
	if out, code := w.sy("", "_archive", pids["plain"]); code != 0 || len(w.logs("claude")) != 0 {
		t.Errorf("no job to end: got %d, %s, %q", code, out, w.logs("claude"))
	}
	if out, code := w.sy("", "_archive", pids["parent"]); code != 0 {
		t.Errorf("got %d, %s", code, out)
	}
	w.eventually("only the job shown is stopped", func() bool { return strings.Join(w.logs("claude"), "") == "stop j1\n" })
	s, err := store.Open(t.Context(), w.home+"/.local/share/switch-yard/index.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, id := range []string{"parent", "job"} {
		if n, err := s.Put(t.Context(), store.Session{ID: id, State: store.State{Path: "/none"}}); n != 1 || err != nil {
			t.Fatal(n, err)
		}
		if v, err := s.Get(t.Context(), id); err != nil || !v.Archived {
			t.Errorf("%s is not archived: %v", id, err)
		}
	}
}
