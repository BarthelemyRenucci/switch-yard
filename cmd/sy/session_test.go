package main

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/BarthelemyRenucci/switch-yard/internal/store"
	"github.com/BarthelemyRenucci/switch-yard/internal/tmux"
)

// The test binary doubles as sy, so that tmux can call it back.
func TestMain(m *testing.M) {
	if os.Getenv("SY_TEST_AS_BINARY") == "1" {
		main()
		return
	}
	os.Exit(m.Run())
}

// fakeCswap records what it received, registers itself like Claude Code would,
// then echoes its input.
const fakeCswap = `#!/bin/sh
if [ "$1" = list ]; then [ -e "$HOME/list-fails" ] && exit 1; echo '{"accounts":[{"number":1,"usage":{"fiveHour":{"pct":7}}},{"number":2,"usage":{"fiveHour":{"pct":85}}}]}'; exit; fi
if [ "$1" = map ]; then [ -e "$HOME/map-fails" ] && exit 1; printf '%s\n' "$2|$3" >> "$HOME/log/map"; exit; fi
if [ "$2" = 9 ]; then echo 'no such account' >&2; exit 3; fi
printf '%s\n' "$@" > "$HOME/log/args.$$"
if [ -e "$HOME/asks-first" ]; then pwd > "$HOME/log/pwd.$$"; exec cat; fi
env > "$HOME/log/env.$$"
id=s$$; [ "$4" = --resume ] && id=$5
start=$(sed 's/.*) //' /proc/$$/stat | cut -d' ' -f20)
mkdir -p "$HOME/.claude/sessions"
printf '{"pid":%s,"procStart":"%s","sessionId":"%s","cwd":"%s","name":"title #(touch %s/log/pwned)","status":"waiting"}' \
  $$ "$start" "$id" "$HOME/repo" "$HOME" > "$HOME/.claude/sessions/$$.json"
pwd > "$HOME/log/pwd.$$"
stty raw -echo
exec cat -v
`

type world struct {
	t    *testing.T
	self string // path of sy
	home string
	env  []string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	t.Parallel()                        // every world has its own home and tmux servers
	home, err := os.MkdirTemp("", "sy") // short: socket paths are limited to 108 bytes
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, self: self, home: home}
	for name, content := range map[string]string{
		"bin/cswap": fakeCswap,
		"log/.keep": "", w.socket(".keep")[len(home):]: "", "run/.keep": "", "tmp/.keep": "", "repo/.git/HEAD": "",
		".claude.json":                           `{"oauthAccount":{"accountUuid":"u2"}}`,
		".local/share/claude-swap/sequence.json": `{"accounts":{"1":{"email":"a@example.com","uuid":"u1"},"2":{"email":"b@example.com","uuid":"u2"}}}`,
	} {
		w.write(name, content)
	}
	w.env = []string{"HOME=" + home, "TMUX_TMPDIR=" + home, "XDG_RUNTIME_DIR=" + home + "/run", "SY_TEST_AS_BINARY=1",
		"TMPDIR=" + home + "/tmp",
		"PATH=" + home + "/bin:" + os.Getenv("PATH"), "LANG=C.UTF-8", "TERM=xterm-256color", "SHELL=/bin/sh",
		"GOCOVERDIR=" + home,
		"GORACE=atexit_sleep_ms=0"} // by default, sy would take a second to exit, and a popup to close
	t.Cleanup(func() {
		_, _ = w.try("tmux", "-S", w.socket("outer"), "kill-server")
		_, _ = w.try("tmux", "-S", w.socket("switch-yard"), "kill-server")
		// Processes that are still ending may write there again.
		for range 100 {
			os.RemoveAll(home)
			time.Sleep(50 * time.Millisecond)
			if _, err := os.Stat(home); os.IsNotExist(err) {
				return
			}
		}
		t.Errorf("%s cannot be removed", home)
	})
	return w
}

func (w *world) write(name, content string) {
	w.t.Helper()
	path := filepath.Join(w.home, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		w.t.Fatal(err)
	}
	// A program that a parallel test starts meanwhile would briefly inherit the
	// open file, and running a script that is open for writing fails.
	syscall.ForkLock.RLock()
	err := os.WriteFile(path, []byte(content), 0o700)
	syscall.ForkLock.RUnlock()
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) try(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Env = w.env
	out, err := cmd.CombinedOutput()
	return strings.TrimRight(string(out), "\n"), err
}

// outer drives the terminals; inner is the server of sy.
func (w *world) outer(args ...string) string { w.t.Helper(); return w.must("outer", args) }
func (w *world) inner(args ...string) string { w.t.Helper(); return w.must("switch-yard", args) }

// socket is the path of a tmux server. With only a name, tmux would fall back to
// the servers of the user if the home had been deleted.
func (w *world) socket(name string) string {
	return fmt.Sprintf("%s/tmux-%d/%s", w.home, os.Getuid(), name)
}

func (w *world) must(socket string, args []string) string {
	w.t.Helper()
	out, err := w.try("tmux", append([]string{"-f", "/dev/null", "-S", w.socket(socket)}, args...)...)
	if err != nil {
		w.t.Fatalf("tmux -L %s %q: %v\n%s", socket, args, err, out)
	}
	return out
}

// terminal runs sy in a new terminal and returns its name.
func (w *world) terminal(dir string, extraEnv []string, args ...string) string {
	w.t.Helper()
	cmd := append([]string{"new-session", "-d", "-P", "-F", "#{pane_id}", "-x", "100", "-y", "30", "--",
		"env", "-C", dir, "-u", "TMUX"}, extraEnv...)
	cmd = append(append(cmd, w.self), args...)
	for i, arg := range cmd {
		if rest, ok := strings.CutSuffix(arg, ";"); ok {
			cmd[i] = rest + `\;` // tmux takes a final ";" as a command separator
		}
	}
	return w.outer(cmd...)
}

// keepTerminals leaves the last output of sy on screen after it exits.
func (w *world) keepTerminals() {
	w.t.Helper()
	w.outer("new-session", "-d", "--", "sleep", "60")
	w.outer("set-option", "-g", "remain-on-exit", "on")
	w.outer("set-option", "-g", "remain-on-exit-format", "") // the default scrolls a line away
}

func (w *world) screen(terminal string) string { return w.outer("capture-pane", "-p", "-t", terminal) }

func (w *world) eventually(what string, ok func() bool) {
	w.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	servers, _ := w.try("tmux", "-S", w.socket("switch-yard"), "list-panes", "-a", "-F",
		"#{session_id} dead=#{pane_dead} status=#{pane_dead_status} signal=#{pane_dead_signal} remain=#{remain-on-exit} #{pane_start_command}")
	screens, _ := w.try("sh", "-c", `for p in $(tmux -S "$0" list-panes -a -F '#{pane_id}'); do echo "== $p"; tmux -S "$0" capture-pane -p -t $p; done`, w.socket("outer"))
	w.t.Fatalf("timed out: %s\nsessions:\n%s\nterminals:\n%s", what, servers, screens)
}

// logs returns the content of every log file of one kind, oldest process first.
func (w *world) logs(kind string) []string {
	files, _ := filepath.Glob(filepath.Join(w.home, "log", kind+"*"))
	var all []string
	for _, f := range files {
		data, _ := os.ReadFile(f)
		all = append(all, string(data))
	}
	return all
}

func (w *world) started(n int) {
	w.t.Helper()
	w.eventually(fmt.Sprintf("%d sessions started", n), func() bool { return len(w.logs("pwd.")) == n })
	// Under load, the keys of a test arrive less than a millisecond apart. tmux
	// would take them for a paste, and ignore the bindings.
	_, _ = w.try("tmux", "-S", w.socket("switch-yard"), "set-option", "-g", "assume-paste-time", "0") // it may have ended
}

func (w *world) noTemporaryFiles() {
	w.t.Helper()
	w.eventually("temporary files removed", func() bool {
		requests, _ := filepath.Glob(filepath.Join(w.home, "run", "switch-yard-*"))
		configs, _ := filepath.Glob(filepath.Join(w.home, "tmp", "switch-yard-*"))
		return len(requests)+len(configs) == 0
	})
}

func (w *world) sessions() []string {
	out, _ := w.try("tmux", "-S", w.socket("switch-yard"), "list-sessions", "-F", "#{session_id}")
	if !strings.HasPrefix(out, "$") {
		return nil // no server
	}
	return strings.Fields(out)
}

func (w *world) shown() map[string]string {
	shown := map[string]string{}
	for line := range strings.Lines(w.inner("list-clients", "-F", "#{client_name} #{session_id}")) {
		client, id, _ := strings.Cut(strings.TrimSpace(line), " ")
		shown[client] = id
	}
	return shown
}

func TestLaunch(t *testing.T) {
	w := newWorld(t)
	// tmux expands formats, and shells split words: neither may touch the path.
	dir := filepath.Join(w.home, "repo", `a b 'é" #{pid} #(touch pwned) $HOME;`)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	w.keepTerminals()
	term := w.terminal(dir, []string{"CLAUDE_CONFIG_DIR=/other", "CLAUDECODE=1", "CLAUDE_CODE_SESSION_ID=x", "TOKEN=from caller"},
		"-a", "2", "--", "--model", "x y", "$HOME;")
	w.started(1)

	if got, want := w.logs("args.")[0], "run\n2\n--\n--model\nx y\n$HOME;\n"; got != want {
		t.Errorf("arguments: got %q, want %q", got, want)
	}
	if got := w.logs("pwd.")[0]; got != dir+"\n" {
		t.Errorf("directory: got %q, want %q", got, dir)
	}
	env := "\n" + w.logs("env.")[0]
	for _, want := range []string{"\nTOKEN=from caller\n", "\nTERM=tmux-256color\n", "\nTMUX="} {
		if !strings.Contains(env, want) {
			t.Errorf("environment lacks %q", want)
		}
	}
	for _, unwanted := range []string{"\nCLAUDE", "\nSY_BIN="} {
		if strings.Contains(env, unwanted) {
			t.Errorf("environment contains %q", unwanted)
		}
	}
	w.noTemporaryFiles()
	w.eventually("attached", func() bool { return len(w.shown()) == 1 })
	w.inner("detach-client", "-s", "$0")
	w.eventually("detached", func() bool { return strings.Contains(w.screen(term), "[detached") })
	if screen := w.screen(term); strings.Contains(screen, "warning") {
		t.Errorf("unexpected warning:\n%s", screen)
	}
	term = w.outer("new-session", "-d", "-P", "-F", "#{pane_id}", "-x", "100", "-y", "30", "--",
		"env", "-u", "TMUX", "tmux", "-S", w.socket("switch-yard"), "attach")

	// The pane process is the one Claude Code registers, so the bar finds it.
	w.eventually("status bar", func() bool { return strings.Contains(w.screen(term), "title #(touch") })
	if screen := w.screen(term); !strings.Contains(screen, "repo │ 2 b@example.com") {
		t.Errorf("status bar:\n%s", screen)
	}
	if found, _ := filepath.Glob(filepath.Join(w.home, "*", "pwned")); len(found) > 0 {
		t.Errorf("text was executed as a command: %v", found)
	}
}

// A later session must get the environment of its own shell, not of the server.
func TestEnvironmentIsPerLaunch(t *testing.T) {
	w := newWorld(t)
	w.terminal(w.home, []string{"MARK=first"}, "-a", "1")
	w.started(1)
	w.terminal(w.home, []string{"MARK=second"}, "-a", "1")
	w.started(2)
	all := strings.Join(w.logs("env."), "")
	if strings.Count(all, "MARK=first\n") != 1 || strings.Count(all, "MARK=second\n") != 1 {
		t.Errorf("got:\n%s", all)
	}
}

func TestSwitchBetweenSessions(t *testing.T) {
	w := newWorld(t)
	first := w.terminal(w.home, nil, "-a", "1")
	w.started(1)
	w.terminal(w.home, nil, "-a", "2")
	w.started(2)
	w.eventually("two terminals", func() bool { return len(w.shown()) == 2 })
	before := w.shown()
	client := w.outer("display-message", "-p", "-t", first, "#{pane_tty}")

	for _, key := range []string{"Right", "Left"} {
		was := w.shown()[client]
		w.outer("send-keys", "-t", first, "C-x", key)
		w.eventually("C-x "+key, func() bool { return w.shown()[client] != was })
		for c, id := range w.shown() {
			if c != client && id != before[c] {
				t.Errorf("C-x %s moved another terminal", key)
			}
		}
	}

	// Closing a terminal ends nothing.
	w.outer("kill-pane", "-t", first)
	w.eventually("terminal closed", func() bool { return len(w.shown()) == 1 })
	if n := len(strings.Split(w.inner("list-sessions"), "\n")); n != 2 {
		t.Errorf("got %d sessions, want 2", n)
	}
}

func TestNewSessionBeside(t *testing.T) {
	w := newWorld(t)
	dir := filepath.Join(w.home, "repo", "x 'y' #{pid}")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// tmux and a shell both see the path of sy.
	copied := filepath.Join(w.home, `bin/it's "sy" #{pid} $HOME/sy`)
	if err := os.MkdirAll(filepath.Dir(copied), 0o700); err != nil {
		t.Fatal(err)
	}
	// Written from here, the file could still be open in a process that another
	// test is starting, and would then be refused as "text file busy".
	if out, err := w.try("cp", w.self, copied); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	w.self = copied

	term := w.terminal(dir, []string{"MARK=kept"}, "-a", "1")
	w.started(1)
	// A second terminal on the same session must not move.
	otherPane := w.outer("new-session", "-d", "-P", "-F", "#{pane_id}", "--", "env", "-u", "TMUX", "tmux", "-S", w.socket("switch-yard"), "attach")
	other := w.outer("display-message", "-p", "-t", otherPane, "#{pane_tty}")
	w.eventually("attached", func() bool { return len(w.shown()) == 2 })
	client := w.outer("display-message", "-p", "-t", term, "#{pane_tty}")
	w.outer("send-keys", "-t", term, "C-x", "C-f")
	w.eventually("directories", func() bool { return strings.Contains(w.screen(term), "(here)") })
	w.outer("send-keys", "-t", term, "Enter")
	w.eventually("question", func() bool { return strings.Contains(w.screen(term), "Account number:") })
	w.outer("send-keys", "-t", term, "2", "Enter")
	w.eventually("second question", func() bool { return strings.Contains(w.screen(term), "Always use it") })
	// Without a named client, tmux would act on the last one used: make it the
	// other terminal. tmux compares whole seconds.
	time.Sleep(1100 * time.Millisecond)
	w.outer("send-keys", "-t", otherPane, "x")
	w.eventually("the other terminal is the last used", func() bool {
		return w.inner("display-message", "-p", "-c", other, "#{client_activity}") >
			w.inner("display-message", "-p", "-c", client, "#{client_activity}")
	})
	w.outer("send-keys", "-t", term, "Enter")
	w.started(2)

	for _, got := range w.logs("pwd.") {
		if got != dir+"\n" {
			t.Errorf("directory: got %q, want %q", got, dir)
		}
	}
	for _, env := range w.logs("env.") {
		if !strings.Contains(env, "MARK=kept\n") {
			t.Error("the environment of the first session is lost")
		}
	}
	if got, want := w.logs("map"), "2|"+w.home+"/repo\n"; len(got) != 1 || got[0] != want {
		t.Errorf("remembered: got %q, want %q", got, want)
	}
	w.eventually("the new session is shown", func() bool { return w.shown()[client] == "$1" })
	if got := w.shown()[other]; got != "$0" {
		t.Errorf("the other terminal moved to %q", got)
	}
}

func TestNewSessionInAnotherDirectory(t *testing.T) {
	w := newWorld(t)
	w.write("work/past one/file", "")
	w.write("work/never used/file", "")
	if err := os.Symlink(filepath.Join(w.home, "work/never used"), filepath.Join(w.home, "work/link")); err != nil {
		t.Fatal(err)
	}
	past := filepath.Join(w.home, "work/past one")
	w.write(".claude/projects/p/old.jsonl", fmt.Sprintf(
		`{"type":"user","cwd":%q,"timestamp":"2026-01-01T00:00:00Z","message":{"content":"ask"}}`+"\n", past))
	w.write(".local/share/claude-swap/mappings.json",
		fmt.Sprintf(`{"mappings":{%q:{"email":"b@example.com","organizationUuid":""}}}`, w.home+"/work"))
	term := w.terminal(w.home, nil, "-a", "1")
	w.started(1)
	w.eventually("attached", func() bool { return len(w.shown()) == 1 })
	ask := func() {
		t.Helper()
		w.outer("send-keys", "-t", term, "C-x", "C-f")
		w.eventually("directories", func() bool { return strings.Contains(w.screen(term), "~/work/past one") })
	}
	// The border goes last: until then, the popup would take the next keys.
	closed := func() bool { return !strings.Contains(w.screen(term), "┌") }

	ask()
	w.outer("send-keys", "-t", term, "C-g")
	w.eventually("closed", closed)
	if n := len(w.sessions()); n != 1 {
		t.Fatalf("cancelling left %d sessions", n)
	}

	count := func(dir string) int { return strings.Count(strings.Join(w.logs("pwd."), ""), dir+"\n") }
	ask()
	w.outer("send-keys", "-t", term, "past", "Enter")
	w.started(2)
	if count(past) != 1 {
		t.Errorf("got %q", w.logs("pwd."))
	}
	w.eventually("shown", func() bool { return closed() && slices.Contains(slices.Collect(maps.Values(w.shown())), "$1") })

	ask()
	w.outer("send-keys", "-t", term, "~/work/li", "Enter")
	w.started(3)
	if count(filepath.Join(w.home, "work/link")) != 1 && count(filepath.Join(w.home, "work/never used")) != 1 {
		t.Errorf("got %q", w.logs("pwd."))
	}
}

func TestNewSessionFromTheBoard(t *testing.T) {
	w := newWorld(t)
	w.write(".local/share/claude-swap/mappings.json",
		fmt.Sprintf(`{"mappings":{%q:{"email":"b@example.com","organizationUuid":""}}}`, w.home))
	term := w.terminal(w.home+"/repo", nil, "board")
	shows := func(text string) func() bool {
		return func() bool { return strings.Contains(w.screen(term), text) }
	}
	ask := func() {
		t.Helper()
		w.outer("send-keys", "-t", term, "C-x", "C-f")
		w.eventually("directories", func() bool { return shows("New session in:")() && shows("~/repo  (here)")() })
	}
	w.eventually("empty board", shows("No live session"))
	ask()
	w.outer("send-keys", "-t", term, "C-g")
	w.eventually("back on the board", shows("No live session"))
	ask()
	w.outer("send-keys", "-t", term, "Enter")
	w.started(1)
	w.eventually("attached in place", func() bool { return len(w.shown()) == 1 && shows("repo │ 2 b@example.com")() })

	// The same from the board over a session.
	w.outer("send-keys", "-t", term, "C-x", "b")
	w.eventually("board", shows("NEEDS YOU 1"))
	ask()
	w.outer("send-keys", "-t", term, "C-g")
	w.eventually("the board is still there", shows("NEEDS YOU 1"))
	if n := len(w.sessions()); n != 1 {
		t.Fatalf("cancelling left %d sessions", n)
	}
	ask()
	w.outer("send-keys", "-t", term, "Enter")
	w.started(2)
	// The border goes last: until then, the popup would take the next keys.
	w.eventually("the new session is shown", func() bool {
		return slices.Contains(slices.Collect(maps.Values(w.shown())), "$1") && !shows("┌")()
	})
	w.outer("send-keys", "-t", term, "C-x", "C-c")
	w.eventually("back on the standing board", func() bool { return len(w.shown()) == 0 && shows("NEEDS YOU 2")() })
}

// The window of a session that failed can start another one too.
func TestNewSessionBesideAFailedOne(t *testing.T) {
	w := newWorld(t)
	term := w.terminal(w.home, nil, "-a", "9")
	w.eventually("failure", func() bool { return strings.Contains(w.screen(term), "no such account") })
	_, _ = w.try("tmux", "-S", w.socket("switch-yard"), "set-option", "-g", "assume-paste-time", "0")
	w.outer("send-keys", "-t", term, "C-x", "C-f")
	w.eventually("the picker", func() bool { return strings.Contains(w.screen(term), "New session in:") })
}

// The account is remembered for the repository a link leads to, not for the one
// that holds the link.
func TestNewSessionThroughALink(t *testing.T) {
	w := newWorld(t)
	w.write("other/.git/HEAD", "")
	w.write("other/sub/file", "")
	if err := os.Symlink(filepath.Join(w.home, "other/sub"), filepath.Join(w.home, "repo/link")); err != nil {
		t.Fatal(err)
	}
	term := w.terminal(w.home, nil, "-a", "1")
	w.started(1)
	w.eventually("attached", func() bool { return len(w.shown()) == 1 })
	w.outer("send-keys", "-t", term, "C-x", "C-f")
	w.eventually("directories", func() bool { return strings.Contains(w.screen(term), "(here)") })
	w.outer("send-keys", "-t", term, "~/repo/link", "Enter")
	w.eventually("question", func() bool { return strings.Contains(w.screen(term), "Account number:") })
	w.outer("send-keys", "-t", term, "2", "Enter")
	w.eventually("second question", func() bool { return strings.Contains(w.screen(term), "Always use it") })
	w.outer("send-keys", "-t", term, "Enter")
	w.started(2)
	if got, want := w.logs("map"), "2|"+w.home+"/other\n"; len(got) != 1 || got[0] != want {
		t.Errorf("remembered: got %q, want %q", got, want)
	}
}

func TestNewSessionWhenTheDirectoryIsGone(t *testing.T) {
	w := newWorld(t)
	dir := filepath.Join(w.home, "gone")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	term := w.terminal(dir, nil, "-a", "1")
	w.started(1)
	w.eventually("attached", func() bool { return len(w.shown()) == 1 })
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	w.outer("send-keys", "-t", term, "C-x", "C-f")
	w.eventually("nothing to propose", func() bool { return strings.Contains(w.screen(term), "No known directory") })
	if screen := w.screen(term); strings.Contains(screen, "(here)") {
		t.Errorf("got\n%s", screen)
	}
}

func TestMappedAccountIsUsedSilently(t *testing.T) {
	w := newWorld(t)
	w.write(".local/share/claude-swap/mappings.json",
		fmt.Sprintf(`{"mappings":{%q:{"email":"b@example.com","organizationUuid":""}}}`, w.home+"/repo"))
	w.terminal(filepath.Join(w.home, "repo"), nil)
	w.started(1)
	if got := w.logs("args.")[0]; got != "run\n2\n--\n" {
		t.Errorf("got %q", got)
	}
}

func TestEndSession(t *testing.T) {
	w := newWorld(t)
	w.terminal(w.home, nil, "-a", "1")
	w.started(1)
	term := w.terminal(w.home, nil, "-a", "1")
	w.started(2)
	w.eventually("attached", func() bool { return len(w.shown()) == 2 })
	client := w.outer("display-message", "-p", "-t", term, "#{pane_tty}")
	asked := func() bool { return strings.Contains(w.screen(term), "End this Claude session?") }
	ask := func() {
		t.Helper()
		w.outer("send-keys", "-t", term, "C-x", "k")
		w.eventually("confirmation", asked)
	}
	answer := func(key string) {
		t.Helper()
		w.outer("send-keys", "-t", term, key)
		w.eventually("confirmation closed", func() bool { return !asked() })
	}

	ask()
	answer("n")
	if n := len(w.sessions()); n != 2 {
		t.Fatalf("declining left %d sessions", n)
	}
	ask()
	answer("y")
	w.eventually("only the confirmed session ended, and the other is shown", func() bool {
		s := w.sessions()
		return len(s) == 1 && s[0] == "$0" && w.shown()[client] == "$0"
	})
}

// The session can end by itself while the question is on screen.
func TestEndSessionOnlyEndsTheOneAsked(t *testing.T) {
	w := newWorld(t)
	w.terminal(w.home, nil, "-a", "1")
	w.started(1)
	term := w.terminal(w.home, nil, "-a", "1")
	w.started(2)
	w.eventually("attached", func() bool { return len(w.shown()) == 2 })
	client := w.outer("display-message", "-p", "-t", term, "#{pane_tty}")
	w.outer("send-keys", "-t", term, "C-x", "k")
	w.eventually("confirmation", func() bool { return strings.Contains(w.screen(term), "End this Claude session?") })
	w.inner("kill-session", "-t", "$1")
	w.eventually("moved", func() bool { return w.shown()[client] == "$0" })
	w.outer("send-keys", "-t", term, "y")
	// The echo proves that tmux has handled the answer.
	w.eventually("answer handled", func() bool {
		if !strings.Contains(w.screen(term), "End this Claude session?") {
			w.outer("send-keys", "-t", term, "z")
		}
		return len(w.sessions()) == 0 || strings.Contains(w.screen(term), "z")
	})
	if s := w.sessions(); len(s) != 1 {
		t.Errorf("another session was ended: %v left", s)
	}
}

func TestOnlyAccountIsUsedSilently(t *testing.T) {
	w := newWorld(t)
	w.write(".local/share/claude-swap/sequence.json", `{"accounts":{"4":{"email":"a@example.com"}}}`)
	w.terminal(w.home, nil)
	w.started(1)
	if got := w.logs("args.")[0]; got != "run\n4\n--\n" {
		t.Errorf("got %q", got)
	}
}

func TestUnusableMappingsDoNotPreventLaunch(t *testing.T) {
	w := newWorld(t)
	w.write("map-fails", "")
	w.write(".local/share/claude-swap/mappings.json", `{`)
	term := w.terminal(w.home, nil)
	w.eventually("warning and question", func() bool {
		s := w.screen(term)
		return strings.Contains(s, "sy: warning: parse") && strings.Contains(s, "Account number:")
	})
	w.outer("send-keys", "-t", term, "1", "Enter", "Enter")
	w.started(1)
}

// failingTmux makes one tmux command fail for sy.
func (w *world) failingTmux(command, action string) {
	w.t.Helper()
	real, err := exec.LookPath("tmux")
	if err != nil {
		w.t.Fatal(err)
	}
	w.write("bin/tmux", fmt.Sprintf(`#!/bin/sh
for a in "$@"; do [ "$a" = %s ] && [ "$2" = switch-yard ] && { %s; }; done
exec %s "$@"
`, command, action, real))
}

func TestConfigurationErrorStillShowsTheSession(t *testing.T) {
	w := newWorld(t)
	w.failingTmux("source-file", "echo unknown option >&2; exit 1")
	w.terminal(w.home, nil, "-a", "1")
	w.started(1)
	w.eventually("attached", func() bool { return len(w.shown()) == 1 })
}

func TestInterruptAfterCreationStillShowsTheSession(t *testing.T) {
	w := newWorld(t)
	w.failingTmux("source-file", "touch $HOME/log/configuring; exec sleep 5")
	term := w.terminal(w.home, nil, "-a", "1")
	w.eventually("configuring", func() bool { return len(w.logs("configuring")) == 1 })
	w.outer("send-keys", "-t", term, "C-c")
	w.eventually("attached", func() bool { return len(w.shown()) == 1 })
}

func TestClosingTheTerminalRemovesTheRequest(t *testing.T) {
	w := newWorld(t)
	w.failingTmux("new-session", "touch $HOME/log/launching; exec sleep 5")
	term := w.terminal(w.home, nil, "-a", "1")
	w.eventually("launching", func() bool { return len(w.logs("launching")) == 1 })
	w.outer("kill-pane", "-t", term)
	w.noTemporaryFiles()
}

func TestSessionThatEndsAtOnce(t *testing.T) {
	w := newWorld(t)
	w.write("bin/cswap", "#!/bin/sh\nexit 0\n")
	// Let the session end first. Just after it starts, tmux 3.4 can miss the end
	// of a process until another one ends; normally the status bar provides it.
	w.failingTmux("has-session", `while "$0" -S `+w.socket("switch-yard")+` run-shell -b true >/dev/null 2>&1; do sleep 0.05; done`)
	w.keepTerminals()
	term := w.terminal(w.home, nil, "-a", "1")
	w.eventually("explanation", func() bool { return strings.Contains(w.screen(term), "ended at once") })
}

func TestOlderConfigurationIsReplaced(t *testing.T) {
	w := newWorld(t)
	w.terminal(w.home, nil, "-a", "1")
	w.started(1)
	w.eventually("attached", func() bool { return len(w.shown()) == 1 })
	w.inner("bind-key", "-T", "cx", "é", "kill-server")
	w.terminal(w.home, nil, "-a", "1")
	w.started(2)
	w.eventually("attached", func() bool { return len(w.shown()) == 2 })
	if keys := w.inner("list-keys", "-T", "cx"); strings.Contains(keys, "é") || !strings.Contains(keys, "C-f") {
		t.Errorf("got:\n%s", keys)
	}
	for line := range strings.Lines(w.inner("list-keys", "-T", "root")) {
		if strings.Contains(line, "display-menu") {
			t.Errorf("tmux menu reachable: %s", line)
		}
	}
}

func TestFailedLaunchStaysVisible(t *testing.T) {
	w := newWorld(t)
	term := w.terminal(w.home, nil, "-a", "9")
	w.eventually("the error and how to leave", func() bool {
		s := w.screen(term)
		return strings.Contains(s, "no such account") && strings.Contains(s, "C-x k closes it")
	})
}

// Every key after C-x reaches Claude Code, except the ones sy takes.
func TestKeysReachClaude(t *testing.T) {
	w := newWorld(t)
	term := w.terminal(w.home, nil, "-a", "1")
	w.started(1)
	w.eventually("attached", func() bool { return len(w.shown()) == 1 })
	send := func(keys ...string) {
		t.Helper()
		w.outer(append([]string{"send-keys", "-t", term}, keys...)...)
	}
	var want strings.Builder
	for c := '!'; c <= '~'; c++ {
		if c == 'k' || c == 'b' {
			continue
		}
		key := string(c)
		if c == ';' {
			key = `\;` // tmux takes a lone ";" as a command separator
		}
		send("C-x", key)
		want.WriteString("^X" + string(c))
	}
	for _, c := range "abeks" {
		send("C-x", "C-"+string(c))
		want.WriteString("^X^" + strings.ToUpper(string(c)))
	}
	for key, echo := range map[string]string{"F1": "^[OP", "DC": "^[[3~", "C-Left": "^[[1;5D", "M-x": "^[x"} {
		send("C-x", key)
		w.eventually(key, func() bool {
			return strings.Contains(strings.ReplaceAll(w.screen(term), "\n", ""), "^X"+echo)
		})
		want.WriteString("^X" + echo)
	}
	send("C-x", "C-x", "b") // reaches the binding of Claude Code behind ours
	want.WriteString("^Xb")
	w.eventually("all keys echoed", func() bool {
		return strings.Contains(strings.ReplaceAll(w.screen(term), "\n", ""), want.String())
	})
}

func TestBoardPopup(t *testing.T) {
	w := newWorld(t)
	first := w.terminal(w.home+"/repo", nil, "-a", "1")
	w.started(1)
	second := w.terminal(w.home, nil, "-a", "2")
	w.started(2)
	w.eventually("two terminals", func() bool { return len(w.shown()) == 2 })
	client := w.outer("display-message", "-p", "-t", first, "#{pane_tty}")
	other := w.outer("display-message", "-p", "-t", second, "#{pane_tty}")

	open := func() bool { return strings.Contains(w.screen(first), "NEEDS YOU 2") }
	// A key pressed while the previous popup is closing is lost: press again.
	openBoard := func() {
		t.Helper()
		last := time.Time{}
		w.eventually("board", func() bool {
			if time.Since(last) > time.Second {
				w.outer("send-keys", "-t", first, "C-x", "b")
				last = time.Now()
			}
			return open()
		})
	}
	openBoard()
	if s := w.screen(first); !strings.Contains(s, "(here) title #(") || strings.Contains(w.screen(second), "NEEDS YOU") {
		t.Errorf("got\n%s", s)
	}
	w.outer("send-keys", "-t", first, "C-g")
	w.eventually("closed", func() bool { return !open() })
	if w.shown()[client] != "$0" {
		t.Error("closing the board changed session")
	}

	openBoard()
	w.outer("send-keys", "-t", first, "Enter") // the other session is selected
	w.eventually("joined", func() bool { return w.shown()[client] == "$1" && !open() })

	openBoard()
	w.outer("send-keys", "-t", first, "Enter")
	w.eventually("back", func() bool { return w.shown()[client] == "$0" })
	if w.shown()[other] != "$1" {
		t.Error("the other terminal moved")
	}
}

func TestStandingBoard(t *testing.T) {
	w := newWorld(t)
	term := w.terminal(w.home, nil, "board")
	w.eventually("empty board", func() bool { return strings.Contains(w.screen(term), "No live session") })
	w.terminal(w.home+"/repo", nil, "-a", "2")
	w.started(1)
	card := func() bool { return strings.Contains(w.screen(term), "● repo") }
	w.eventually("the session appears", card)

	for range 2 { // the board survives a visit
		w.outer("send-keys", "-t", term, "Enter")
		w.eventually("attached in place", func() bool {
			return len(w.shown()) == 2 && strings.Contains(w.screen(term), "repo │ 2 b@example.com")
		})
		w.outer("send-keys", "-t", term, "C-x", "C-c")
		w.eventually("back on the board", func() bool {
			return len(w.shown()) == 1 && card() && w.outer("display-message", "-p", "-t", term, "#{pane_title}") == "sy board"
		})
	}
	w.inner("kill-session", "-t", "$0")
	w.eventually("the session disappears", func() bool { return strings.Contains(w.screen(term), "No live session") })
}

func TestFailedSessionIsOnTheBoard(t *testing.T) {
	w := newWorld(t)
	w.terminal(filepath.Join(w.home, "repo"), nil, "-a", "9")
	term := w.terminal(w.home, nil, "board")
	w.eventually("failure", func() bool {
		s := w.screen(term)
		return strings.Contains(s, "ended with an error") && strings.Contains(s, "● repo")
	})
}

// "Trust this folder?" comes before Claude Code registers the session.
func TestSessionAskingBeforeItRegisters(t *testing.T) {
	w := newWorld(t)
	first := w.terminal(w.home, nil, "-a", "1")
	w.started(1)
	w.write("asks-first", "")
	dir := filepath.Join(w.home, "a ;#{pid}\n%41;")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	stuck := w.terminal(dir, nil, "-a", "b@example.com")
	w.started(2)
	board := w.terminal(w.home, nil, "board")
	w.eventually("starting", func() bool { return strings.Contains(w.screen(board), "starting") })
	w.eventually("the question is noticed", func() bool {
		s := w.screen(board)
		return strings.Contains(s, "question at startup") && strings.Contains(s, "● a ;#{pid} %41;") && strings.Contains(s, "2 b@example.com")
	})
	w.eventually("the other bar counts it", func() bool { return strings.Contains(w.screen(first), "1 waiting for you") })
	w.eventually("its own bar names it", func() bool { return strings.Contains(w.screen(stuck), "a ;#{pid} %41; │ 2 b@example.com") })
}

func TestBoardReturnsWhenItsSessionEnds(t *testing.T) {
	w := newWorld(t)
	plain := w.terminal(w.home, nil, "-a", "1")
	w.started(1)
	for n := 2; n <= 3; n++ {
		w.terminal(w.home, nil, "-a", "1")
		w.started(n)
	}
	board := w.terminal(w.home, nil, "board")
	tty := func(term string) string { return w.outer("display-message", "-p", "-t", term, "#{pane_tty}") }
	boardTTY, plainTTY := tty(board), tty(plain)
	onBoard := func() bool {
		_, attached := w.shown()[boardTTY]
		return !attached && strings.Contains(w.screen(board), "NEEDS YOU")
	}
	shows := func(id string) func() bool { return func() bool { return w.shown()[boardTTY] == id } }

	for i, id := range []string{"$0", "$1"} { // a second visit works like the first
		w.eventually("up-to-date board", func() bool {
			return onBoard() && strings.Contains(w.screen(board), fmt.Sprintf("NEEDS YOU %d", 3-i))
		})
		w.outer("send-keys", "-t", board, "Enter")
		w.eventually("opened", shows(id))
		w.eventually("known as a board", func() bool { return strings.Contains(w.inner("show-options", "-gqv", "@sy_boards"), boardTTY) })
		// Neither does choosing the current session, nor moving on purpose, lead
		// back to the board.
		w.outer("send-keys", "-t", board, "C-x", "b")
		w.eventually("popup", func() bool { return strings.Contains(w.screen(board), "(here)") })
		w.outer("send-keys", "-t", board, "C-p", "Enter")
		// Its border stays until sy has exited, and it takes the keys until then.
		w.eventually("popup closed", func() bool { return !strings.Contains(w.screen(board), "┌") })
		time.Sleep(200 * time.Millisecond)
		if !shows(id)() {
			t.Fatal("choosing the current session left it")
		}
		w.outer("send-keys", "-t", board, "C-x", "Right")
		w.eventually("moved", func() bool { return !shows(id)() && !onBoard() })
		w.outer("send-keys", "-t", board, "C-x", "Left")
		w.eventually("moved back", shows(id))
		time.Sleep(200 * time.Millisecond)
		if !shows(id)() {
			t.Fatal("sent back to the board without reason")
		}
		w.outer("send-keys", "-t", board, "C-x", "k")
		w.eventually("question", func() bool { return strings.Contains(w.screen(board), "(y/n)") })
		w.outer("send-keys", "-t", board, "y")
		w.eventually("back on the board", onBoard)
		w.eventually("forgotten", func() bool { return strings.TrimSpace(w.inner("show-options", "-gqv", "@sy_boards")) == "" })
	}
	// The other terminals keep the usual behaviour. $0 was shown by one of them.
	if got := w.shown()[plainTTY]; got != "$2" {
		t.Errorf("the plain terminal shows %q, want the remaining session", got)
	}
}

// Opening a card after the server has stopped must not run the tmux
// configuration of the user.
func TestOpeningWithoutServerIgnoresTheUserConfiguration(t *testing.T) {
	w := newWorld(t)
	w.write(".tmux.conf", "set-environment -g X \"#(touch $HOME/log/user)\"\nrun-shell 'touch $HOME/log/user'\n")
	args := tmux.Server{Self: w.self}.AttachFromBoard("$0")
	if out, err := w.try("tmux", args...); err == nil {
		t.Errorf("attached to nothing: %s", out)
	}
	time.Sleep(200 * time.Millisecond)
	if len(w.logs("user")) > 0 {
		t.Error("the configuration of the user was read")
	}
}

func TestSeveralBoardsOnOneSession(t *testing.T) {
	w := newWorld(t)
	plain := w.terminal(w.home, nil, "-a", "1")
	w.started(1)
	w.terminal(w.home, nil, "-a", "1")
	w.started(2)
	// A server started by an older sy has no hooks, and calls that sy.
	w.inner("set-hook", "-gu", "client-session-changed")
	w.inner("set-hook", "-gu", "client-detached")
	w.inner("set-environment", "-g", "SY_BIN", "/an/older/sy")

	tty := func(term string) string { return w.outer("display-message", "-p", "-t", term, "#{pane_tty}") }
	open := func(term string) {
		t.Helper()
		w.eventually("board", func() bool { return strings.Contains(w.screen(term), "NEEDS YOU 2") })
		w.outer("send-keys", "-t", term, "Enter")
		w.eventually("opened and listed", func() bool {
			return w.shown()[tty(term)] == "$0" && strings.Contains(w.inner("show-options", "-gqv", "@sy_boards"), " "+tty(term)+" ")
		})
	}
	boards := []string{w.terminal(w.home, nil, "board"), w.terminal(w.home, nil, "board")}
	open(boards[0])
	open(boards[1])
	w.outer("send-keys", "-t", boards[0], "C-x", "C-c")
	open(boards[0])
	// A name that only starts like the one of the plain terminal.
	w.inner("set-option", "-ga", "@sy_boards", " "+tty(plain)+"9 ")

	w.inner("kill-session", "-t", "$0")
	for _, b := range boards {
		w.eventually("back on the board", func() bool {
			_, attached := w.shown()[tty(b)]
			return !attached && strings.Contains(w.screen(b), "NEEDS YOU 1")
		})
	}
	time.Sleep(200 * time.Millisecond)
	if got := w.shown()[tty(plain)]; got != "$1" {
		t.Errorf("the plain terminal shows %q, want the remaining session", got)
	}
}

// When tmux does not answer, a session of sy must not pass for an external one.
func TestBoardWithoutAnswerFromTmux(t *testing.T) {
	w := newWorld(t)
	w.terminal(w.home, nil, "-a", "1")
	w.started(1)
	w.failingTmux("list-panes", "echo boom >&2; exit 1")
	term := w.terminal(w.home, nil, "board")
	w.eventually("card and error", func() bool {
		s := w.screen(term)
		return strings.Contains(s, "title #(") && strings.Contains(s, "Run sy doctor")
	})
	if s := w.screen(term); strings.Contains(s, "external") {
		t.Errorf("got\n%s", s)
	}
	w.outer("send-keys", "-t", term, "Enter")
	w.eventually("explanation", func() bool { return strings.Contains(w.screen(term), "tmux does not answer") })
}

func TestBoardMentionsWhatItCannotRead(t *testing.T) {
	for name, file := range map[string]string{
		"session":  fmt.Sprintf(".claude/sessions/%d.json", os.Getpid()),
		"accounts": ".local/share/claude-swap/sequence.json",
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.write(file, "{")
			term := w.terminal(w.home, nil, "board")
			w.eventually("error", func() bool { return strings.Contains(w.screen(term), "Run sy doctor") })
		})
	}
}

func TestStandingBoardReportsWhatItCannotOpen(t *testing.T) {
	w := newWorld(t)
	w.terminal(w.home, nil, "-a", "1")
	w.started(1)
	w.failingTmux("attach-session", "exit 1")
	term := w.terminal(w.home, nil, "board")
	w.eventually("card", func() bool { return strings.Contains(w.screen(term), "title #(") })
	w.outer("send-keys", "-t", term, "Enter")
	w.eventually("error", func() bool { return strings.Contains(w.screen(term), "cannot be opened") })
}

// Being stopped while a session is open must leave a usable terminal.
func TestStoppingTheBoardRestoresTheTerminal(t *testing.T) {
	w := newWorld(t)
	w.terminal(w.home, nil, "-a", "1")
	w.started(1)
	w.write("shell", fmt.Sprintf("#!/bin/sh\n'%s' board\nstty -a > $HOME/log/stty\nsleep 60\n", w.self))
	self := w.self
	w.self = filepath.Join(w.home, "shell")
	term := w.terminal(w.home, nil)
	w.self = self
	w.eventually("card", func() bool { return strings.Contains(w.screen(term), "title #(") })
	w.outer("send-keys", "-t", term, "Enter")
	w.eventually("attached", func() bool { return len(w.shown()) == 2 })
	if out, err := w.try("pkill", "-TERM", "-P", w.outer("display-message", "-p", "-t", term, "#{pane_pid}")); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	w.eventually("shell is back", func() bool { return len(w.logs("stty")) == 1 && w.logs("stty")[0] != "" })
	if got := " " + strings.Join(strings.Fields(w.logs("stty")[0]), " "); strings.Contains(got, " -icanon") || strings.Contains(got, " -echo ") {
		t.Errorf("the terminal is left in raw mode:%s", got)
	}
}

func TestNeedsTerminal(t *testing.T) {
	w := newWorld(t)
	if out, err := w.try(w.self, "-a", "1"); err == nil || !strings.Contains(out, "needs a terminal") {
		t.Errorf("got %q, %v", out, err)
	}
	if out, err := w.try(w.self, "board"); err == nil || !strings.Contains(out, "needs a terminal") {
		t.Errorf("board: got %q, %v", out, err)
	}
	if out, err := w.try("tmux", "-S", w.socket("switch-yard"), "list-sessions"); err == nil {
		t.Errorf("a session was created: %s", out)
	}
}

func TestLimitsOnTheBoard(t *testing.T) {
	w := newWorld(t)
	var term string
	open := func() {
		term = w.terminal(w.home, nil, "board")
		w.eventually("board", func() bool { return strings.Contains(w.screen(term), "RET open") })
	}
	press := func(keys ...string) { w.outer(append([]string{"send-keys", "-t", term}, keys...)...) }
	closed := func() bool {
		_, err := w.try("tmux", "-S", w.socket("outer"), "has-session", "-t", term)
		return err != nil
	}
	shown := func() bool { return strings.Contains(w.screen(term), "5h  1 7%  2 85%") }

	open()
	w.eventually("limits", shown)
	press("u", "C-g") // at once: the choice must not be lost
	w.eventually("closed", closed)

	w.past("old", w.home, "u1")
	open()
	w.eventually("index", func() bool { return strings.Contains(w.screen(term), "DONE 1") })
	if strings.Contains(w.screen(term), "5h") {
		t.Errorf("got\n%s", w.screen(term))
	}
	press("u")
	w.eventually("shown again", shown)
	w.outer("kill-pane", "-t", term) // the choice is kept all the same
	w.eventually("choice", func() bool {
		index, err := store.Open(t.Context(), w.home+"/.local/share/switch-yard/index.db")
		if err != nil {
			return false
		}
		defer index.Close()
		_, hidden, err := index.Setting(t.Context(), store.HideLimits)
		return err == nil && !hidden
	})

	if err := os.WriteFile(filepath.Join(w.home, "list-fails"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	open()
	w.eventually("problem", func() bool { return strings.Contains(w.screen(term), "5h  unknown") })
}
