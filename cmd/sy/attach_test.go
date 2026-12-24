package main

import (
	"os"
	"strings"
	"testing"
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
