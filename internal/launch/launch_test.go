package launch

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCleanEnv(t *testing.T) {
	in := []string{"PATH=/bin", "CLAUDE_CONFIG_DIR=/x", "CLAUDE_CODE_SESSION_ID=1", "TMUX=a,1,2", "TMUX_TMPDIR=/t",
		"CLAUDE_CODE_USE_BEDROCK=1", "GIT_EDITOR=vi", "SY_BIN=/old", "EMPTY="}
	want := []string{"PATH=/bin", "TMUX_TMPDIR=/t", "CLAUDE_CODE_USE_BEDROCK=1", "GIT_EDITOR=vi", "EMPTY="}
	if got := CleanEnv(in); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := CleanEnv([]string{"GIT_EDITOR=true", "A=1", "CLAUDECODE=1"}); !slices.Equal(got, []string{"A=1"}) {
		t.Errorf("inside Claude Code: got %q", got)
	}
}

func TestPaneEnv(t *testing.T) {
	r := Request{Dir: "/new", Env: []string{"TERM=xterm", "TMUX_PANE=%9", "PWD=/old", "SECRET=caller"}}
	got := r.paneEnv([]string{"TERM=tmux-256color", "TMUX=s,1,0", "SECRET=server", "OTHER=server"})
	if want := []string{"SECRET=caller", "TERM=tmux-256color", "TMUX=s,1,0", "PWD=/new"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSaveIsPrivate(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	path, err := Request{Dir: "/d", Argv: []string{"/x"}}.Save()
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("got %v, %v", info, err)
	}
}

func TestExecFailuresRemoveTheRequest(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Chdir(t.TempDir())
	for name, r := range map[string]Request{
		"no command":        {Dir: "/"},
		"missing directory": {Dir: "/no/such/dir", Argv: []string{"/bin/true"}},
		"missing program":   {Dir: "/", Argv: []string{"/no/such/program"}},
	} {
		path, err := r.Save()
		if err != nil {
			t.Fatal(err)
		}
		if err := Exec(path); err == nil {
			t.Errorf("%s: want an error", name)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s: the request is left behind", name)
		}
	}
}

func TestNewRejectsBadAccount(t *testing.T) {
	for _, a := range []string{"", "--debug"} {
		if _, err := New("/", nil, a, nil); err == nil {
			t.Errorf("%q: want an error", a)
		}
	}
}

// They would replace the account that was asked for.
func TestNewDropsCredentials(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "cswap"), nil, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	env := []string{"ANTHROPIC_API_KEY=x", "A=1", "ANTHROPIC_AUTH_TOKEN=x", "CLAUDE_CODE_OAUTH_TOKEN=x", "ANTHROPIC_MODEL=m"}
	r, err := New("/", env, "1", nil)
	if want := []string{"A=1", "ANTHROPIC_MODEL=m"}; err != nil || !slices.Equal(r.Env, want) {
		t.Errorf("got %q, %v", r.Env, err)
	}
	if env[0] != "ANTHROPIC_API_KEY=x" {
		t.Error("the environment of the caller was changed")
	}
}

func TestFromProcess(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sleep", "60")
	cmd.Dir = dir
	cmd.Env = []string{"A=1 é\nline", "CLAUDE_CONFIG_DIR=/x", "B="}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	// The kernel publishes the environment slightly after Start returns.
	environ := fmt.Sprintf("/proc/%d/environ", cmd.Process.Pid)
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if data, _ := os.ReadFile(environ); len(data) > 0 {
			break
		}
	}
	gotDir, env, err := FromProcess("/proc", cmd.Process.Pid)
	if err != nil || gotDir != dir || !slices.Equal(env, []string{"A=1 é\nline", "B="}) {
		t.Errorf("got %q, %q, %v", gotDir, env, err)
	}
}

func TestFromProcessRefusesUnusableSessions(t *testing.T) {
	proc := t.TempDir()
	if _, _, err := FromProcess(proc, 1); err == nil || !strings.Contains(err.Error(), "has ended") {
		t.Errorf("ended: got %v", err)
	}
	if err := os.Mkdir(filepath.Join(proc, "2"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/", filepath.Join(proc, "2", "cwd")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proc, "2", "environ"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, env, err := FromProcess(proc, 2); err == nil {
		t.Errorf("empty environment: got %q", env)
	}
}
