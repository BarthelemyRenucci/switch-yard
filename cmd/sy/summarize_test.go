package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/BarthelemyRenucci/switch-yard/internal/store"
)

// answers makes claude answer to prompts, unless the input holds a line that
// tells how to fail.
func (w *world) answers() {
	w.t.Helper()
	w.write("bin/cswap", `#!/bin/sh
if [ "$1" = list ]; then echo "$SY_USAGE"; exit; fi
[ "$4" = -p ] || exit 9
input=$(cat)
n=$(sed "s/.*\"\([0-9]\)\":{\"email\":\"$2\".*/\1/" "$HOME/.local/share/claude-swap/sequence.json")
printf '%s %s\n' "$n" "$(printf '%s' "$input" | sed -n 's/^Title: //p')" >> "$HOME/log/asked"
[ -e "$HOME/slow" ] && sleep 1
case $input in
*quota*) echo '{"is_error":true,"result":"limit reached"}'; exit 1;;
*nonsense*) echo hello; exit;;
esac
echo '{"structured_output":{"summary":"A clear text.","keywords":["zebra","k2","k3"]}}'
`)
}

func (w *world) asked() string { return strings.Join(w.logs("asked"), "") }

func (w *world) sy(input string, args ...string) (string, int) {
	w.t.Helper()
	script := "printf '" + input + `' | "$0" "$@"; echo "exit $?"`
	out, _ := w.try("sh", append([]string{"-c", script, w.self}, args...)...)
	i := strings.LastIndex(out, "exit ")
	var code int
	if _, err := fmt.Sscanf(out[i:], "exit %d", &code); err != nil {
		w.t.Fatal(out)
	}
	return out[:i], code
}

func TestSummarize(t *testing.T) {
	w := newWorld(t)
	w.answers()
	w.past("a", w.home, "u1")
	w.past("b", w.home, "u2")
	w.past("stranger", w.home, "u3")
	w.past("nobody", w.home, "")
	w.past("running", w.home, "u1")
	w.process("running", "")

	for _, no := range []string{"", "n\\n", "\\n"} {
		if out, code := w.sy(no, "summarize"); code != 1 || !strings.Contains(out, "2 sessions to summarize") || !strings.Contains(out, "1 with account 2 b@example.com") {
			t.Errorf("%q: got %d:\n%s", no, code, out)
		}
	}
	if w.asked() != "" {
		t.Fatalf("asked without the user's agreement:\n%s", w.asked())
	}
	out, code := w.sy("y\\n", "summarize")
	if code != 0 || !strings.Contains(out, "2 sessions left out: their account is unknown") || !strings.Contains(out, "2 of 2 sessions summarized") {
		t.Errorf("got %d:\n%s", code, out)
	}
	// Each with its own account, and with no other.
	if got := w.asked(); got != "1 ask a\n2 ask b\n" && got != "2 ask b\n1 ask a\n" {
		t.Errorf("asked\n%s", got)
	}
	if out, _ := w.sy("", "find", "zebra"); strings.Count(out, "A clear text.") != 2 {
		t.Errorf("got\n%s", out)
	}
	if out, code := w.sy("", "summarize"); code != 0 || !strings.Contains(out, "nothing to summarize") {
		t.Errorf("got %d:\n%s", code, out)
	}
	// Naming a session is agreeing, but does not give it an account.
	if out, code := w.sy("", "summarize", "a", "stranger"); code != 0 || !strings.Contains(out, "1 of 1 ") {
		t.Errorf("got %d:\n%s", code, out)
	}
	before := strings.Count(w.asked(), "\n")
	if out, code := w.sy("", "summarize", "a", "a"); code != 0 || strings.Count(w.asked(), "\n") != before+1 {
		t.Errorf("got %d:\n%s", code, out)
	}
	if strings.Contains(w.asked(), "stranger") || strings.Contains(w.asked(), "nobody") || strings.Contains(w.asked(), "running") {
		t.Errorf("asked\n%s", w.asked())
	}
}

func TestSummarizeSome(t *testing.T) {
	w := newWorld(t)
	w.answers()
	for i := range 5 {
		w.past(fmt.Sprintf("s%d", i), w.home, "u1")
	}
	w.write(".claude/projects/p/now.jsonl", fmt.Sprintf(`{"type":"user","cwd":"/","timestamp":%q,"message":{"content":"ask now"}}
{"type":"session-owner","accountUuid":"u1"}
`, time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)))
	if out, code := w.sy("y\\n", "summarize", "-n", "2"); code != 0 || !strings.Contains(out, "2 sessions to summarize") || strings.Count(w.asked(), "\n") != 2 {
		t.Errorf("got %d:\n%s\n%s", code, out, w.asked())
	}
	if out, _ := w.sy("n\\n", "summarize"); !strings.Contains(out, "3 sessions to summarize") { // one has only just ended
		t.Errorf("got\n%s", out)
	}
	if out, code := w.sy("", "summarize", "s1", "-n", "1"); code != 1 || !strings.Contains(out, "options go before") {
		t.Errorf("got %d:\n%s", code, out)
	}
	unlock, err := tryLock(w.home + "/.local/share/switch-yard/summary.lock")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if out, code := w.sy("", "summarize", "s1"); code != 1 || !strings.Contains(out, "another sy") {
		t.Errorf("got %d:\n%s", code, out)
	}
}

// What Claude answers must not reach the terminal as it is.
func TestSummaryIsCleaned(t *testing.T) {
	w := newWorld(t)
	w.write("bin/cswap", `#!/bin/sh
[ "$1" = list ] || printf '{"structured_output":{"summary":"**red** x\\u001b[31m","keywords":["a","b\\u001b]0;x","c"]}}'
`)
	w.past("a", w.home, "u1")
	if out, code := w.sy("", "summarize", "a"); code != 0 || strings.ContainsAny(out, "\x1b*") || !strings.Contains(out, "red x") {
		t.Errorf("got %d: %q", code, out)
	}
	if out, code := w.sy("", "find"); code != 0 || strings.ContainsAny(out, "\x1b*") || !strings.Contains(out, "red x") {
		t.Errorf("got %d: %q", code, out)
	}
}

func TestSummarizeFailures(t *testing.T) {
	w := newWorld(t)
	w.answers()
	for _, id := range []string{"nonsense", "good"} {
		w.past(id, w.home, "u1")
	}
	for i := range 9 {
		w.past(fmt.Sprintf("quota%d", i), w.home, "u2")
	}
	out, code := w.sy("y\\n", "summarize")
	if code != 1 || !strings.Contains(out, "1 of 11") || !strings.Contains(out, "limit reached") || !strings.Contains(out, "unusable answer") {
		t.Errorf("got %d:\n%s", code, out)
	}
	// The other account is not called for each session, nor used instead.
	if n := strings.Count(w.asked(), "2 ask quota"); n < 2 || n > 5 || strings.Contains(w.asked(), "1 ask quota") {
		t.Errorf("asked\n%s", w.asked())
	}
}

func TestSummarizeSparesTheQuota(t *testing.T) {
	w := newWorld(t)
	w.answers()
	w.env = append(w.env, `SY_USAGE={"accounts":[{"number":1,"usage":{"fiveHour":{"pct":85}}},{"number":2,"usage":{"fiveHour":{"pct":70}}}]}`)
	w.past("a", w.home, "u1")
	w.past("b", w.home, "u2")
	if out, code := w.sy("y\\n", "summarize"); code != 0 || !strings.Contains(out, "account 1 left out: it has used 85%") || w.asked() != "2 ask b\n" {
		t.Errorf("got %d:\n%s\n%s", code, out, w.asked())
	}
	if out, code := w.sy("", "summarize", "-max-usage", "90"); code != 0 || !strings.Contains(out, "90%") || !strings.Contains(out, "summaries: off") {
		t.Errorf("got %d:\n%s", code, out)
	}
	if out, code := w.sy("y\\n", "summarize"); code != 0 || w.asked() != "2 ask b\n1 ask a\n" {
		t.Errorf("got %d:\n%s\n%s", code, out, w.asked())
	}
}

// Summaries of new sessions are made by an open board, once turned on.
func TestAutomaticSummaries(t *testing.T) {
	w := newWorld(t)
	w.answers()
	w.past("before", w.home, "u1") // an hour ago
	board := func() string {
		t.Helper()
		term := w.terminal(w.home, nil, "board")
		w.eventually("board", func() bool { return strings.Contains(w.screen(term), "ask before") })
		return term
	}
	board()
	if out, code := w.sy("", "_summarize"); code != 0 || w.asked() != "" {
		t.Errorf("not turned on: got %d:\n%s\n%s", code, out, w.asked())
	}
	if out, code := w.sy("", "summarize", "-auto", "on"); code != 0 || !strings.Contains(out, "summaries: on") {
		t.Errorf("got %d:\n%s", code, out)
	}
	if out, code := w.sy("", "_summarize"); code != 0 || w.asked() != "" {
		t.Errorf("an older session: got %d:\n%s\n%s", code, out, w.asked())
	}
	// As if it had been turned on two hours ago.
	db := w.home + "/.local/share/switch-yard/index.db"
	since := time.Now().Add(-2 * time.Hour).Unix()
	setAutoSince(t, db, since)
	unlock, err := tryLock(w.home + "/.local/share/switch-yard/summary.lock")
	if err != nil {
		t.Fatal(err)
	}
	if out, code := w.sy("", "_summarize"); code != 0 || w.asked() != "" {
		t.Errorf("another sy is at work: got %d:\n%s\n%s", code, out, w.asked())
	}
	unlock()
	w.write("slow", "")
	term := board()
	w.eventually("summary", func() bool { return w.asked() == "1 ask before\n" })
	w.outer("kill-pane", "-t", term) // the call goes on without its board
	w.eventually("found", func() bool { out, _ := w.sy("", "find", "zebra"); return strings.Contains(out, "A clear text.") })
	if out, code := w.sy("", "summarize", "-auto", "on"); code != 0 {
		t.Errorf("got %s", out)
	}
	if got := autoSince(t, db); got != since {
		t.Error("turning it on again must not forget the sessions in between")
	}
	if out, code := w.sy("", "summarize", "-auto", "off"); code != 0 || !strings.Contains(out, "summaries: off") {
		t.Errorf("got %d:\n%s", code, out)
	}
}

// The board may close before it has indexed what has just ended.
func TestAutomaticSummariesUpdateTheIndex(t *testing.T) {
	w := newWorld(t)
	w.answers()
	if out, code := w.sy("", "index"); code != 0 {
		t.Fatal(out)
	}
	setAutoSince(t, w.home+"/.local/share/switch-yard/index.db", 1)
	w.past("new", w.home, "u1")
	if out, code := w.sy("", "_summarize"); code != 0 || w.asked() != "1 ask new\n" {
		t.Errorf("got %d:\n%s\n%s", code, out, w.asked())
	}
}

func TestTurningAutomaticSummariesOffStopsThem(t *testing.T) {
	w := newWorld(t)
	w.answers()
	w.write("slow", "")
	for i := range 12 {
		w.past(fmt.Sprintf("s%d", i), w.home, "u1")
	}
	if out, code := w.sy("", "index"); code != 0 {
		t.Fatal(out)
	}
	setAutoSince(t, w.home+"/.local/share/switch-yard/index.db", 1)
	ended := make(chan string)
	go func() {
		out, _ := w.try(w.self, "_summarize")
		ended <- out
	}()
	w.eventually("first call", func() bool { return w.asked() != "" })
	if out, code := w.sy("", "summarize", "-auto", "off"); code != 0 {
		t.Error(out)
	}
	out := <-ended
	if n := strings.Count(w.asked(), "\n"); n > 6 || !strings.Contains(out, "summaries are off") {
		t.Errorf("%d calls: %s", n, out)
	}
}

func TestSummarizeUsage(t *testing.T) {
	w := newWorld(t)
	for _, args := range []string{"-auto maybe", "-n -1", "-max-usage 101", "-max-usage -5", "-auto on -n 3", "-auto on id", "-x"} {
		if _, code := w.sy("", append([]string{"summarize"}, strings.Fields(args)...)...); code != 2 {
			t.Errorf("%s: exit code %d", args, code)
		}
	}
	if _, err := os.Stat(w.home + "/.local/share/switch-yard/summary.lock"); err == nil {
		t.Error("something was started")
	}
}

func setAutoSince(t *testing.T, path string, at int64) {
	t.Helper()
	s, err := store.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Set(t.Context(), store.AutoSince, at); err != nil {
		t.Fatal(err)
	}
}

func autoSince(t *testing.T, path string) int64 {
	t.Helper()
	s, err := store.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at, _, err := s.Setting(t.Context(), store.AutoSince)
	if err != nil {
		t.Fatal(err)
	}
	return at
}
