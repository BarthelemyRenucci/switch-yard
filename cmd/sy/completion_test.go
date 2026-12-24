package main

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func script(t *testing.T, shell string) string {
	t.Helper()
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"completion", shell}, &out, &errOut); code != 0 {
		t.Fatalf("exit code %d: %s", code, errOut.String())
	}
	return out.String()
}

func TestCompletionOfAnUnknownShell(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"completion", "fish"}, &out, &errOut); code != 2 || out.Len() > 0 {
		t.Errorf("exit code %d: %s", code, out.String())
	}
}

func TestBashCompletion(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	load := script(t, "bash")
	for line, want := range map[string]string{
		"sy ":                      "-a attach board completion doctor find help index resume summarize",
		"sy bo":                    "board",
		"sy summarize -":           "-auto -max-usage -n",
		"sy summarize -a":          "-auto",
		"sy summarize -auto ":      "on off",
		"sy summarize -auto on ":   "-auto -max-usage -n",
		"sy summarize -n ":         "",
		"sy summarize -max-usage ": "",
		"sy completion ":           "bash zsh",
		"sy completion bash ":      "",
		"sy find -auto ":           "",
		"sy find completion ":      "",
		"sy find ":                 "",
		"sy -a ":                   "",
	} {
		words := strings.Split(line, " ")
		args := append([]string{"-c", load + `IFS=,; [[ $(complete -p sy) == *"-F _sy sy" ]] || echo unset; COMP_WORDS=("$@"); COMP_CWORD=$(($# - 1)); _sy; IFS=" "; echo "${COMPREPLY[*]}"`, "bash"}, words...)
		out, err := exec.Command("bash", args...).CombinedOutput()
		if got := strings.TrimSpace(string(out)); err != nil || got != want {
			t.Errorf("%q: got %q, %v, want %q", line, got, err, want)
		}
	}
}

func TestZshCompletion(t *testing.T) {
	if _, err := exec.LookPath("zsh"); err != nil {
		t.Skip("zsh is not installed")
	}
	w := newWorld(t)
	w.write("bin/sy", fmt.Sprintf("#!/bin/sh\nexec %q \"$@\"\n", w.self))
	term := w.outer("new-session", "-d", "-P", "-F", "#{pane_id}", "-x", "100", "-y", "50", "--", "zsh", "-f")
	enter := func(line string) {
		w.outer("send-keys", "-t", term, "-l", line)
		w.outer("send-keys", "-t", term, "Enter")
	}
	enter("PS1='%% '; autoload -U compinit; compinit -D -u; source <(sy completion zsh); echo rea''dy")
	w.eventually("ready", func() bool { return strings.Contains(w.screen(term), "\nready") })
	for i, tt := range []struct{ line, want string }{
		{"sy bo", "sy board"},
		{"sy ", "summarize   -- describe past sessions"},
		{"sy completion b", "sy completion bash"},
		{"sy completion bash z", "sy completion bash z"},
		{"sy summarize -", "spare an account above"},
		{"sy summarize -au", "sy summarize -auto"},
		{"sy summarize -auto of", "sy summarize -auto off"},
		{"sy summarize some-id -au", "sy summarize some-id -au"},
	} {
		mark := fmt.Sprintf("@%d", i) // tells this screen from the previous one
		w.outer("send-keys", "-t", term, "C-l")
		w.outer("send-keys", "-t", term, "-l", tt.line)
		w.outer("send-keys", "-t", term, "Tab")
		// Typed after the completion, so on the screen only once it has ended.
		w.outer("send-keys", "-t", term, "-l", mark)
		w.eventually(tt.line, func() bool { return strings.Contains(w.screen(term), mark) })
		if got := strings.ReplaceAll(strings.ReplaceAll(w.screen(term), " "+mark, ""), mark, ""); !strings.Contains(got+"\n", tt.want) ||
			strings.HasSuffix(tt.want, tt.line) && !strings.Contains(got+"\n", tt.want+"\n") {
			t.Errorf("%q: got\n%s\nwant %q", tt.line, got, tt.want)
		}
		w.outer("send-keys", "-t", term, "C-u")
	}
}

// The scripts must follow the help text.
func TestCompletionKnowsEveryCommand(t *testing.T) {
	bash, zsh := strings.Fields(script(t, "bash")), script(t, "zsh")
	for _, name := range []string{"'-a[", "'-n[", "'-auto[", "'-max-usage[", "'help:"} {
		if !strings.Contains(zsh, name) {
			t.Errorf("%s is missing for zsh", name)
		}
	}
	section, _, _ := strings.Cut(usage, "\n\n")
	for line := range strings.Lines(section) {
		words := strings.Fields(line)
		if len(words) < 2 || words[0] != "sy" || strings.HasPrefix(words[1], "[") {
			continue
		}
		if !slices.ContainsFunc(bash, func(w string) bool { return strings.Trim(w, "'") == words[1] }) || !strings.Contains(zsh, "'"+words[1]+":") {
			t.Errorf("%s is missing", words[1])
		}
	}
}
