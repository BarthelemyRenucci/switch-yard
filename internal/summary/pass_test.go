package summary

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BarthelemyRenucci/switch-yard/internal/account"
	"github.com/BarthelemyRenucci/switch-yard/internal/layout"
	"github.com/BarthelemyRenucci/switch-yard/internal/session"
	"github.com/BarthelemyRenucci/switch-yard/internal/store"
	"github.com/BarthelemyRenucci/switch-yard/internal/transcript"
)

// office is a machine with accounts a, b and c, and a Claude that notes which
// account each session really reaches, as claude-swap resolves it when called.
type office struct {
	t       *testing.T
	home    string
	pass    *Pass
	asked   []string // "account:session", in order
	notices []string
	reports map[string]error
	during  func(name string) error // called with the session, during a call
	turn    sync.Mutex              // one at a time
}

func newOffice(t *testing.T) *office {
	o := &office{t: t, home: t.TempDir(), reports: map[string]error{}}
	files := layout.New(o.home, "")
	o.accounts("a", "b", "c")
	s, err := store.Open(t.Context(), files.Index())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	o.pass = &Pass{Store: s, Files: files, ProcRoot: filepath.Join(o.home, "proc"), Limit: 80,
		Usage:  func(context.Context) (map[int]float64, error) { return nil, nil },
		Report: func(j Job, _ Summary, err error) { o.reports[j.ID] = err },
		Notice: func(err error) { o.notices = append(o.notices, err.Error()) },
		Ask: func(_ context.Context, name, input string) (Summary, error) {
			accounts, err := account.Load(files.SwapAccounts())
			if err != nil {
				t.Error(err)
			}
			i := slices.IndexFunc(accounts, func(a account.Account) bool { return name == strconv.Itoa(a.Number) || name == a.Email })
			id := strings.TrimPrefix(strings.SplitN(input, "\n", 2)[0], "Title: ")
			o.pass.mu.Lock()
			o.asked = append(o.asked, accounts[i].Identity.AccountUUID+":"+id)
			during := o.during
			o.pass.mu.Unlock()
			if during != nil {
				o.turn.Lock()
				defer o.turn.Unlock()
				if err := during(id); err != nil {
					return Summary{}, err
				}
			}
			return Summary{Text: "done", Keywords: []string{"zebra"}}, nil
		}}
	return o
}

func (o *office) write(name, content string) {
	o.t.Helper()
	path := filepath.Join(o.home, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		o.t.Fatal(err)
	}
	// In one step, as another goroutine may be reading it.
	if err := os.WriteFile(path+".new", []byte(content), 0o600); err != nil {
		o.t.Fatal(err)
	}
	if err := os.Rename(path+".new", path); err != nil {
		o.t.Fatal(err)
	}
}

// accounts gives the numbers 1, 2... to accounts.
func (o *office) accounts(names ...string) {
	o.t.Helper()
	var all []string
	for i, n := range names {
		all = append(all, fmt.Sprintf(`"%d":{"email":"%s@example.com","uuid":%q}`, i+1, n, n))
	}
	o.write(".local/share/claude-swap/sequence.json", `{"accounts":{`+strings.Join(all, ",")+`}}`)
}

func (o *office) login(name string) {
	o.t.Helper()
	o.write(".claude.json", fmt.Sprintf(`{"oauthAccount":{"accountUuid":%q}}`, name))
}

func (o *office) running(id, more string) {
	o.t.Helper()
	o.write("proc/10/stat", "10 (claude) S 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 77 20")
	o.write(".claude/sessions/10.json", fmt.Sprintf(`{"pid":10,"procStart":"77","sessionId":%q%s}`, id, more))
}

var noon = time.Unix(1_000_000, 0)

// sessions stores sessions named after their account, the first one being the
// most recent, and returns those to summarize.
func (o *office) sessions(ids ...string) []store.Session {
	o.t.Helper()
	for i, id := range ids {
		v := store.Session{ID: id, State: store.State{Path: "/none"}, Facts: transcript.Facts{CustomTitle: id,
			Owner: session.Identity{AccountUUID: id[:1]}, Active: noon.Add(-time.Duration(i) * time.Minute)}}
		if id[0] == '-' {
			v.Facts.Owner.AccountUUID = ""
		}
		if n, err := o.pass.Store.Put(o.t.Context(), v); n != 1 || err != nil {
			o.t.Fatal(n, err)
		}
	}
	return o.pending()
}

func (o *office) pending() []store.Session {
	o.t.Helper()
	all, err := o.pass.Store.ToSummarize(o.t.Context(), time.Time{}, noon.Add(time.Hour), !o.pass.Auto)
	if err != nil {
		o.t.Fatal(err)
	}
	return all
}

func (o *office) selected(all []store.Session) []Job {
	o.t.Helper()
	jobs, err := o.pass.Select(o.t.Context(), all, false)
	if err != nil {
		o.t.Fatal(err)
	}
	return jobs
}

func names(jobs []Job) string {
	var all []string
	for _, j := range jobs {
		all = append(all, j.ID)
	}
	return strings.Join(all, " ")
}

// rightAccounts fails if a session reached another account than its own.
func (o *office) rightAccounts() {
	o.t.Helper()
	for _, call := range o.asked {
		if owner, id, _ := strings.Cut(call, ":"); owner != id[:1] {
			o.t.Errorf("%s was sent to %s", id, owner)
		}
	}
}

func many(prefix string, n int) (ids []string) {
	for i := range n {
		ids = append(ids, fmt.Sprintf("%s%02d", prefix, i))
	}
	return ids
}

func TestPass(t *testing.T) {
	o := newOffice(t)
	all := o.sessions("a1", "b1", "x-unknown", "-nobody", "a2")
	jobs := o.selected(append(all, all[0]))
	if names(jobs) != "a1 b1 a2" || !slices.Equal(o.notices, []string{"2 sessions left out: their account is unknown"}) {
		t.Errorf("selected %q, notices %q", names(jobs), o.notices)
	}
	if err := o.pass.Run(t.Context(), jobs); err != nil {
		t.Fatal(err)
	}
	slices.Sort(o.asked)
	if want := []string{"a:a1", "a:a2", "b:b1"}; !slices.Equal(o.asked, want) || len(o.reports) != 3 {
		t.Errorf("asked %q", o.asked)
	}
	if v, err := o.pass.Store.Get(t.Context(), "a1"); err != nil || v.Summary != "done" {
		t.Errorf("got %+v, %v", v, err)
	}
	// The same jobs again, as if another sy had just made them.
	if err := o.pass.Run(t.Context(), jobs); err != nil || len(o.asked) != 3 {
		t.Errorf("asked %q, %v", o.asked, err)
	}
	jobs[0].Again = true
	if err := o.pass.Run(t.Context(), jobs); err != nil || len(o.asked) != 4 {
		t.Errorf("asked %q, %v", o.asked, err)
	}
}

// An account without an ID must not pass for the owner of a session without one.
func TestAccountWithoutID(t *testing.T) {
	o := newOffice(t)
	o.accounts("")
	if jobs := o.selected(o.sessions("-nobody")); len(jobs) != 0 {
		t.Errorf("selected %q", names(jobs))
	}
}

func TestAccountsAreRenumbered(t *testing.T) {
	t.Run("before", func(t *testing.T) { // while the question waits for its answer
		o := newOffice(t)
		jobs := o.selected(o.sessions(append(many("a", 3), many("b", 3)...)...))
		o.accounts("b", "a")
		if err := o.pass.Run(t.Context(), jobs); err != nil || len(o.asked) != 6 {
			t.Errorf("asked %q, %v", o.asked, err)
		}
		o.rightAccounts()
	})
	t.Run("meanwhile", func(t *testing.T) {
		o := newOffice(t)
		jobs := o.selected(o.sessions(many("a", 12)...))
		o.during = func(string) error { o.accounts("b", "a"); return nil }
		if err := o.pass.Run(t.Context(), jobs); err != nil || len(o.asked) != 12 {
			t.Errorf("asked %q, %v", o.asked, err)
		}
		o.rightAccounts()
	})
	t.Run("removed", func(t *testing.T) {
		o := newOffice(t)
		jobs := o.selected(o.sessions("a1"))
		o.accounts("b", "c")
		if err := o.pass.Run(t.Context(), jobs); err != nil || len(o.asked) != 0 || !strings.Contains(o.notices[0], "no longer known") {
			t.Errorf("asked %q, %v, notices %q", o.asked, err, o.notices)
		}
	})
}

// An email that does not change is safer than a number, unless it is shared.
func TestAccountNames(t *testing.T) {
	o := newOffice(t)
	o.write(".local/share/claude-swap/sequence.json", `{"accounts":{"1":{"email":"x@example.com","uuid":"a"},"2":{"email":"x@example.com","uuid":"b"},
		"3":{"email":"y@example.com","uuid":"c"},"4":{"uuid":"d"}}}`)
	got := map[string]string{}
	o.pass.Ask = func(_ context.Context, name, input string) (Summary, error) {
		o.pass.mu.Lock()
		defer o.pass.mu.Unlock()
		got[strings.TrimPrefix(strings.SplitN(input, "\n", 2)[0], "Title: ")] = name
		return Summary{Text: "x"}, nil
	}
	if err := o.pass.Run(t.Context(), o.selected(o.sessions("a", "b", "c", "d"))); err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"a": "1", "b": "2", "c": "y@example.com", "d": "4"}; !maps.Equal(got, want) {
		t.Errorf("got %v", got)
	}
}

// Only a number can name an account that shares its email.
func TestSharedEmailIsRenumberedDuringACall(t *testing.T) {
	o := newOffice(t)
	number := func(a, b string) {
		o.write(".local/share/claude-swap/sequence.json", fmt.Sprintf(
			`{"accounts":{"1":{"email":"x@example.com","uuid":%q},"2":{"email":"x@example.com","uuid":%q}}}`, a, b))
	}
	number("a", "b")
	jobs := o.selected(o.sessions(many("a", 9)...))
	o.during = func(string) error { number("b", "a"); return nil }
	if err := o.pass.Run(t.Context(), jobs); err == nil || !strings.Contains(err.Error(), "renumbered") || len(o.asked) == 9 { // those that start after the change are safe
		t.Errorf("asked %q, %v", o.asked, err)
	}
	number("a", "b")
	o.pass.stopped, o.asked = nil, nil
	if err := o.pass.Run(t.Context(), jobs[8:]); err == nil || len(o.asked) != 1 {
		t.Errorf("asked %q, %v", o.asked, err)
	}
	if done, err := o.pass.Store.Summarized(t.Context(), jobs[8].ID); err != nil || done {
		t.Errorf("a doubtful summary was kept, %v", err)
	}
}

func TestQuotasFollowTheAccounts(t *testing.T) {
	o := newOffice(t)
	o.pass.Usage = func(context.Context) (map[int]float64, error) { return map[int]float64{1: 10, 2: 95}, nil }
	jobs := o.selected(o.sessions("a1"))
	o.accounts("b", "a")
	if err := o.pass.Run(t.Context(), jobs); err != nil || len(o.asked) != 1 {
		t.Errorf("asked %q, %v, notices %q", o.asked, err, o.notices)
	}
}

func TestDefaultLoginChangesDuringACall(t *testing.T) {
	o := newOffice(t)
	o.login("a")
	jobs := o.selected(o.sessions(many("a", 9)...))
	o.during = func(string) error { o.login("b"); return nil }
	if err := o.pass.Run(t.Context(), jobs); err == nil || !strings.Contains(err.Error(), "default login") || len(o.asked) == 9 { // those that start after the change are safe
		t.Errorf("asked %q, %v", o.asked, err)
	}
	// Without knowing the login, nothing can be compared.
	o = newOffice(t)
	jobs = o.selected(o.sessions("a1"))
	o.write(".claude.json", "damaged")
	if err := o.pass.Run(t.Context(), jobs); err == nil || len(o.asked) != 0 {
		t.Errorf("asked %q, %v", o.asked, err)
	}
	// It does not matter to an account that is not the default login.
	o = newOffice(t)
	o.login("b")
	jobs = o.selected(o.sessions(many("a", 9)...))
	o.during = func(string) error { o.login("c"); return nil }
	if err := o.pass.Run(t.Context(), jobs); err != nil || len(o.asked) != 9 {
		t.Errorf("asked %q, %v", o.asked, err)
	}
}

func TestRunningSessionsAreLeftOut(t *testing.T) {
	for name, more := range map[string]string{"here": "", "container": `,"pidDomain":"linux:other:pid:[1]"`} {
		o := newOffice(t)
		all := o.sessions("a1", "a2")
		o.running("a1", more)
		if jobs := o.selected(all); names(jobs) != "a2" {
			t.Errorf("%s: selected %q", name, names(jobs))
		}
	}
	o := newOffice(t)
	jobs := o.selected(o.sessions("a1", "a2"))
	o.running("a1", "") // resumed since
	if err := o.pass.Run(t.Context(), jobs); err != nil || !slices.Equal(o.asked, []string{"a:a2"}) {
		t.Errorf("asked %q, %v", o.asked, err)
	}
	jobs = o.selected(o.pending())
	o.write(".claude/sessions/10.json", "damaged")
	if err := o.pass.Run(t.Context(), append(jobs, Job{Session: o.pending()[0]})); err == nil || len(o.asked) != 1 {
		t.Errorf("asked %q, %v", o.asked, err)
	}
	if jobs, err := o.pass.Select(t.Context(), o.pending(), false); err == nil {
		t.Errorf("any of them could be running: selected %q", names(jobs))
	}
}

func TestSessionsIdleForLongAreSummarized(t *testing.T) {
	status := func(status string, ago time.Duration) string {
		return fmt.Sprintf(`,"status":%q,"statusUpdatedAt":%d`, status, time.Now().Add(-ago).UnixMilli())
	}
	const long = 4*time.Hour + time.Minute
	for name, tt := range map[string]struct{ more, want string }{
		"idle for long":  {status("idle", long), "a1"},
		"idle lately":    {status("idle", 4*time.Hour-time.Minute), ""},
		"busy for long":  {status("busy", long), ""},
		"waits for long": {status("waiting", long), ""},
		"unknown time":   {`,"status":"idle"`, ""},
		"a script":       {status("idle", long) + `,"entrypoint":"sdk-cli"`, ""},
		"container":      {status("idle", long) + `,"pidDomain":"linux:other:pid:[1]"`, ""},
	} {
		o := newOffice(t)
		all := o.sessions("a1")
		o.running("a1", tt.more)
		if jobs := o.selected(all); names(jobs) != tt.want {
			t.Errorf("%s: selected %q, want %q", name, names(jobs), tt.want)
		}
	}

	o := newOffice(t)
	all := o.sessions("a1")
	o.running("a1", status("idle", long))
	jobs := o.selected(all)
	o.running("a1", status("busy", 0)) // the user is back
	if err := o.pass.Run(t.Context(), jobs); err != nil || len(o.asked) != 0 {
		t.Errorf("asked %q, %v", o.asked, err)
	}
	o.running("a1", status("idle", long))
	if err := o.pass.Run(t.Context(), jobs); err != nil || !slices.Equal(o.asked, []string{"a:a1"}) {
		t.Errorf("asked %q, %v", o.asked, err)
	}
}

func TestAutomaticPassStopsWhenTurnedOff(t *testing.T) {
	o := newOffice(t)
	o.pass.Auto = true
	jobs := o.selected(o.sessions(many("a", 12)...))
	if err := o.pass.Run(t.Context(), jobs); !errors.Is(err, ErrOff) || len(o.asked) != 0 {
		t.Errorf("asked %q, %v", o.asked, err)
	}
	if err := o.pass.Store.Set(t.Context(), store.AutoSince, 1); err != nil {
		t.Fatal(err)
	}
	o.pass.stopped = nil
	o.during = func(string) error { return o.pass.Store.Unset(context.Background(), store.AutoSince) }
	if err := o.pass.Run(t.Context(), jobs); !errors.Is(err, ErrOff) || len(o.asked) == 0 || len(o.asked) > workers {
		t.Errorf("asked %q, %v", o.asked, err)
	}
}

// The account is to blame: its sessions must keep their chances.
func TestFailingAccount(t *testing.T) {
	o := newOffice(t)
	o.pass.Auto = true
	if err := o.pass.Store.Set(t.Context(), store.AutoSince, 1); err != nil {
		t.Fatal(err)
	}
	all := o.sessions(append(many("a", 12), "b1")...)
	o.during = func(id string) error {
		if id[0] == 'a' {
			return errors.New("login expired")
		}
		return nil
	}
	if err := o.pass.Run(t.Context(), o.selected(all)); err != nil {
		t.Fatal(err)
	}
	if n := len(o.asked); n < maxInARow+1 || n > maxInARow+workers || !strings.Contains(strings.Join(o.notices, "\n"), "account 1 left out: it fails repeatedly") {
		t.Errorf("asked %q, notices %q", o.asked, o.notices)
	}
	if o.reports["b1"] != nil {
		t.Errorf("the other account: %v", o.reports["b1"])
	}
	if jobs := o.selected(all[:12]); len(jobs) != 0 {
		t.Errorf("the account must be left alone for a while: selected %q", names(jobs))
	}
	o.pass.Auto = false
	if jobs := o.selected(o.pending()); len(jobs) != 12 {
		t.Errorf("when asked: selected %q", names(jobs))
	}
}

// nextDay lets failures and pauses expire.
func (o *office) nextDay() {
	o.t.Helper()
	db, err := sql.Open("sqlite", o.pass.Files.Index())
	if err != nil {
		o.t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("UPDATE kept SET failed_at = 0; DELETE FROM pauses"); err != nil {
		o.t.Fatal(err)
	}
}

// Hours without a network must not cost the sessions their summary.
func TestOffline(t *testing.T) {
	for name, failure := range map[string]error{"timeout": context.DeadlineExceeded, "refused": errors.New("no network")} {
		o := newOffice(t)
		o.pass.Auto = true
		if err := o.pass.Store.Set(t.Context(), store.AutoSince, 1); err != nil {
			t.Fatal(err)
		}
		o.sessions("a1", "a2")
		o.during = func(string) error { return failure }
		for range 10 {
			if err := o.pass.Run(t.Context(), o.selected(o.pending())); err != nil {
				t.Fatal(err)
			}
			if len(o.pending()) != 0 {
				t.Fatalf("%s: tried again at once", name)
			}
			o.nextDay()
		}
		o.during, o.asked = nil, nil
		if err := o.pass.Run(t.Context(), o.selected(o.pending())); err != nil || len(o.asked) != 2 {
			t.Errorf("%s: asked %q, %v", name, o.asked, err)
		}
	}
}

// A session that is alone to time out is not tried forever.
func TestSessionThatTimesOut(t *testing.T) {
	o := newOffice(t)
	o.pass.Auto = true
	if err := o.pass.Store.Set(t.Context(), store.AutoSince, 1); err != nil {
		t.Fatal(err)
	}
	o.during = func(id string) error {
		if id != "abad" {
			return nil
		}
		for { // until the account is known to work
			o.pass.mu.Lock()
			works := len(o.pass.succeeded) > 0
			o.pass.mu.Unlock()
			if works {
				return context.DeadlineExceeded
			}
			o.turn.Unlock()
			time.Sleep(time.Millisecond)
			o.turn.Lock()
		}
	}
	for i := range 5 {
		o.sessions(fmt.Sprintf("agood%d", i))
		if i == 0 {
			o.sessions("abad")
		}
		if err := o.pass.Run(t.Context(), o.selected(o.pending())); err != nil {
			t.Fatal(err)
		}
		o.nextDay()
	}
	bad := 0
	for _, call := range o.asked {
		if call == "a:abad" {
			bad++
		}
	}
	if bad != 3 {
		t.Errorf("tried %d times, want 3", bad)
	}
}

func TestIsolatedFailuresDoNotGiveUpAnAccount(t *testing.T) {
	o := newOffice(t)
	jobs := o.selected(o.sessions(many("a", 20)...))
	o.during = func(id string) error {
		if id == "a02" || id == "a15" {
			return errors.New("hiccup")
		}
		return nil
	}
	if err := o.pass.Run(t.Context(), jobs); err != nil || len(o.asked) != 20 || len(o.notices) != 0 {
		t.Errorf("asked %q, %v, notices %q", o.asked, err, o.notices)
	}
}

func TestInterruption(t *testing.T) {
	o := newOffice(t)
	jobs := o.selected(o.sessions(many("a", 12)...))
	ctx, cancel := context.WithCancel(t.Context())
	o.during = func(string) error { cancel(); return errors.New("killed") }
	if err := o.pass.Run(ctx, jobs); !errors.Is(err, context.Canceled) || len(o.asked) > workers || len(o.reports) != 0 {
		t.Errorf("asked %q, %v, reports %v", o.asked, err, o.reports)
	}
	o.pass.Auto = true
	if len(o.pending()) != 12 {
		t.Error("an interruption is not a failure")
	}
}

// The sessions are to blame: they must not prevent the others.
func TestFailingSessions(t *testing.T) {
	for name, failure := range map[string]error{"answer": ErrAnswer, "timeout": context.DeadlineExceeded} {
		o := newOffice(t)
		o.during = func(id string) error {
			if strings.HasPrefix(id, "abad") {
				return failure
			}
			return nil
		}
		all := o.sessions(append(many("abad", 4), many("agood", 6)...)...)
		for range 10 { // two timeouts in a row end a pass, but the next one goes further
			if err := o.pass.Run(t.Context(), o.selected(all)); err != nil {
				t.Fatal(err)
			}
			if all = o.pending(); len(all) == 4 {
				break
			}
		}
		if len(all) != 4 {
			t.Errorf("%s: %d sessions remain, want the bad ones", name, len(all))
		}
	}
}

func TestQuotaIsCheckedDuringThePass(t *testing.T) {
	o := newOffice(t)
	usage := map[int]float64{1: 79, 2: 80}
	calls := 0
	o.pass.Usage = func(context.Context) (map[int]float64, error) { calls++; return maps.Clone(usage), nil }
	jobs := o.selected(o.sessions(append(many("a", 12), "b1")...))
	if len(jobs) != 12 || !strings.Contains(o.notices[0], "account 2 left out: it has used 80%") {
		t.Errorf("selected %q, notices %q", names(jobs), o.notices)
	}
	usage[1] = 90
	o.during = func(string) error {
		o.pass.mu.Lock()
		defer o.pass.mu.Unlock()
		o.pass.usedAt = o.pass.usedAt.Add(-2 * usageEvery) // time goes by
		return nil
	}
	if err := o.pass.Run(t.Context(), jobs); err != nil || len(o.asked) == 0 || len(o.asked) > workers {
		t.Errorf("asked %q, %v", o.asked, err)
	}
	before := calls
	if o.selected(o.sessions("x")); calls != before && len(o.pending()) == 0 {
		t.Error("asked for quotas without need")
	}
}

func TestQuotasAreNotReadWithoutNeed(t *testing.T) {
	o := newOffice(t)
	o.pass.Usage = func(context.Context) (map[int]float64, error) { t.Error("not needed"); return nil, nil }
	o.selected(o.sessions("x", "-nobody"))
}

func TestNothingIsAskedWhenTheIndexCannotBeWritten(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can write anywhere")
	}
	o := newOffice(t)
	jobs := o.selected(o.sessions("a1"))
	if err := os.Chmod(o.pass.Files.Index(), 0o400); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(t.Context(), o.pass.Files.Index())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	o.pass.Store = s
	if err := o.pass.Run(t.Context(), jobs); err == nil || len(o.asked) != 0 {
		t.Errorf("asked %q, %v", o.asked, err)
	}
}

func TestStorageFailureStopsThePass(t *testing.T) {
	o := newOffice(t)
	jobs := o.selected(o.sessions(many("a", 12)...))
	o.during = func(string) error { return o.pass.Store.Close() }
	if err := o.pass.Run(t.Context(), jobs); err == nil || len(o.asked) > workers {
		t.Errorf("asked %q, %v", o.asked, err)
	}
}

func TestInputReadsTheTranscript(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t")
	if err := os.WriteFile(path, []byte(`{"type":"assistant","message":{"content":[{"type":"text","text":"All done"}]}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := input(Job{Session: store.Session{State: store.State{Path: path}}}); !strings.Contains(got, "All done") {
		t.Errorf("got %q", got)
	}
}
