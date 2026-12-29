package registry

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BarthelemyRenucci/switch-yard/internal/session"
)

type fixture struct {
	t    *testing.T
	proc string
	dirs []string
}

func newFixture(t *testing.T, dirs int) *fixture {
	f := &fixture{t: t, proc: t.TempDir()}
	for range dirs {
		f.dirs = append(f.dirs, t.TempDir())
	}
	return f
}

func (f *fixture) write(path, content string) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) process(pid int, state, start string) {
	f.t.Helper()
	// The command name holds spaces and a ")" on purpose.
	f.write(filepath.Join(f.proc, strconv.Itoa(pid), "stat"),
		fmt.Sprintf("%d (a) b (c)) %s 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 %s 20 21\n", pid, state, start))
}

func (f *fixture) entry(dir int, name, content string) {
	f.t.Helper()
	f.write(filepath.Join(f.dirs[dir], "sessions", name), content)
}

func (f *fixture) read() ([]session.Live, error) {
	r := Reader{ConfigDirs: f.dirs, ProcRoot: f.proc}.Read()
	return r.Live, r.Err
}

func valid(pid int, start string) string {
	return fmt.Sprintf(`{"pid":%d,"procStart":%q,"sessionId":"s-%d","cwd":"/w","status":"busy"}`, pid, start, pid)
}

func TestReadAllFields(t *testing.T) {
	f := newFixture(t, 1)
	f.process(10, "S", "555")
	f.entry(0, "10.json", `{"pid":10,"procStart":"555","sessionId":"abc","cwd":"/work/démo app",
		"name":"Fix login","status":"waiting","waitingFor":"permission prompt","startedAt":1700000000123,"statusUpdatedAt":1700000005000,
		"kind":"interactive","entrypoint":"cli","jobId":"j","parkedJobId":"p","spare":true,
		"futureField":{"nested":[1]}}`)

	got, err := f.read()
	if err != nil {
		t.Fatal(err)
	}
	want := session.Live{PID: 10, ID: "abc", CWD: "/work/démo app", Name: "Fix login",
		Status: session.StatusWaiting, WaitingFor: "permission prompt",
		Kind: "interactive", Job: "j", Parked: "p", Spare: true, Entrypoint: "cli", StartedAt: time.UnixMilli(1700000000123),
		StatusSince: time.UnixMilli(1700000005000), ConfigDir: f.dirs[0]}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestReadMergesConfigDirs(t *testing.T) {
	f := newFixture(t, 3) // the third directory has no registry
	f.process(10, "S", "1")
	f.process(11, "R", "2")
	f.entry(0, "10.json", valid(10, "1"))
	f.entry(1, "11.json", valid(11, "2"))

	got, err := f.read()
	if err != nil || len(got) != 2 || got[0].PID != 10 || got[1].PID != 11 ||
		got[0].ConfigDir != f.dirs[0] || got[1].ConfigDir != f.dirs[1] {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestReadSkipsSilently(t *testing.T) {
	tests := map[string]func(f *fixture){
		"dead process":           func(f *fixture) { f.entry(0, "10.json", valid(10, "1")) },
		"recycled pid":           func(f *fixture) { f.process(10, "S", "999"); f.entry(0, "10.json", valid(10, "1")) },
		"zombie process":         func(f *fixture) { f.process(10, "Z", "1"); f.entry(0, "10.json", valid(10, "1")) },
		"dead process, bad JSON": func(f *fixture) { f.entry(0, "10.json", `{"pid":`) },
		"file that is not an entry": func(f *fixture) {
			f.process(10, "S", "1")
			f.entry(0, "10.0a1b.key", "secret")
			f.entry(0, "010.json", valid(10, "1"))
			f.entry(0, "notes.json", "{}")
		},
	}
	for name, setup := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, 1)
			setup(f)
			if got, err := f.read(); err != nil || len(got) != 0 {
				t.Fatalf("got %+v, %v; want nothing", got, err)
			}
		})
	}
}

func TestReadReportsBadEntryAndKeepsOthers(t *testing.T) {
	for name, content := range map[string]string{
		"truncated":         `{"pid":10,"procStart":"1","sess`,
		"empty":             ``,
		"wrong type":        `{"pid":"10","procStart":"1","sessionId":"x"}`,
		"other pid":         `{"pid":12,"procStart":"1","sessionId":"x"}`,
		"missing sessionId": `{"pid":10,"procStart":"1"}`,
		"missing procStart": `{"pid":10,"sessionId":"x"}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, 1)
			f.process(10, "S", "1")
			f.process(11, "S", "2")
			f.entry(0, "10.json", content)
			f.entry(0, "11.json", valid(11, "2"))

			r := Reader{ConfigDirs: f.dirs, ProcRoot: f.proc}.Read()
			got, err := r.Live, r.Err
			if len(got) != 1 || got[0].PID != 11 {
				t.Errorf("the valid session is lost: %+v", got)
			}
			if len(r.Unreadable) != 1 || r.Unreadable[0] != 10 {
				t.Errorf("unreadable: got %v, want 10", r.Unreadable)
			}
			if err == nil || !strings.Contains(err.Error(), "10.json") {
				t.Errorf("error must name the bad file, got %v", err)
			}
		})
	}
}

func TestReadRetriesHalfWrittenEntry(t *testing.T) {
	f := newFixture(t, 1)
	f.process(10, "S", "1")
	f.entry(0, "10.json", valid(10, "1"))
	for name, partial := range map[string]string{"empty": "", "cut": valid(10, "1")[:25]} {
		reads := 0
		r := Reader{ConfigDirs: f.dirs, ProcRoot: f.proc, readFile: func(path string) ([]byte, error) {
			if reads++; reads == 1 {
				return []byte(partial), nil
			}
			return os.ReadFile(path)
		}}
		if got := r.Read(); got.Err != nil || len(got.Live) != 1 {
			t.Errorf("%s: got %+v; want the session", name, got)
		}
	}
}

func TestReadSessionEndingMeanwhile(t *testing.T) {
	f := newFixture(t, 1)
	f.process(10, "S", "1")
	f.entry(0, "10.json", valid(10, "1"))
	r := Reader{ConfigDirs: f.dirs, ProcRoot: f.proc, readFile: func(string) ([]byte, error) {
		return nil, os.ErrNotExist
	}}
	if got := r.Read(); got.Err != nil || len(got.Live)+len(got.Unreadable) != 0 {
		t.Errorf("got %+v; want nothing", got)
	}
}

func TestReadToleratesOptionalFieldChangingType(t *testing.T) {
	f := newFixture(t, 1)
	f.process(10, "S", "1")
	f.entry(0, "10.json", `{"waitingFor":{"kind":"x"},"startedAt":"now","pid":10,"procStart":"1","sessionId":"x","status":"waiting"}`)
	got, err := f.read()
	if err != nil || len(got) != 1 || got[0].Status != session.StatusWaiting || !got[0].StatusSince.IsZero() {
		t.Errorf("got %+v, %v; want the session", got, err)
	}
}

func TestReadReportsUnexpectedLayouts(t *testing.T) {
	t.Run("sessions is a file", func(t *testing.T) {
		f := newFixture(t, 2)
		f.write(filepath.Join(f.dirs[0], "sessions"), "")
		f.process(11, "S", "2")
		f.entry(1, "11.json", valid(11, "2"))
		if got, err := f.read(); err == nil || len(got) != 1 {
			t.Errorf("got %+v, %v; want the other session and an error", got, err)
		}
	})
	t.Run("short stat file", func(t *testing.T) {
		f := newFixture(t, 1)
		f.write(filepath.Join(f.proc, "10", "stat"), "10 (a) S 1 2")
		f.entry(0, "10.json", valid(10, "1"))
		if got, err := f.read(); err == nil || len(got) != 0 {
			t.Errorf("got %+v, %v; want an error", got, err)
		}
	})
}

// The format of /proc is not ours: check it against the kernel.
func TestReadRealProcess(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	f := newFixture(t, 1)
	f.proc = "/proc"
	start, err := Reader{ProcRoot: "/proc"}.processStart(pid)
	if err != nil || start == "" {
		t.Fatalf("running process: got %q, %v", start, err)
	}
	f.entry(0, strconv.Itoa(pid)+".json", valid(pid, start))
	if got, err := f.read(); err != nil || len(got) != 1 {
		t.Errorf("running: got %+v, %v", got, err)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	if got, err := f.read(); err != nil || len(got) != 0 {
		t.Errorf("killed: got %+v, %v", got, err)
	}
}

// A container that shares the directory has its own PIDs: they mean nothing here.
func TestReadOtherDomain(t *testing.T) {
	f := newFixture(t, 1)
	const here, there = "linux:m:pid:[1]", "linux:m:pid:[2]"
	entry := func(pid int, domain string) {
		f.process(pid, "S", "100")
		f.entry(0, fmt.Sprintf("%d.json", pid), fmt.Sprintf(`{"pid":%d,"procStart":"100","sessionId":"s%d","pidDomain":%q}`, pid, pid, domain))
	}
	entry(1, here)
	entry(2, there)
	entry(3, "")
	f.entry(0, "4.json", `{"pid":4,"procStart":"1","sessionId":"s4","pidDomain":"`+there+`"}`) // no such process here
	r := Reader{ConfigDirs: f.dirs, ProcRoot: f.proc, Domain: here}.Read()
	if r.Err != nil || len(r.Live) != 2 || len(r.Foreign) != 2 || r.Foreign["s2"] == "" || filepath.Base(r.Foreign["s4"]) != "4.json" {
		t.Errorf("got %+v", r)
	}
	if r = (Reader{ConfigDirs: f.dirs, ProcRoot: f.proc}).Read(); len(r.Live) != 3 || len(r.Foreign) != 1 || r.Foreign["s4"] == "" {
		t.Errorf("without a known domain: got %+v", r)
	}
}

// Half written, an entry must not pass for the one of a session that has ended.
func TestReadUnknownEntry(t *testing.T) {
	f := newFixture(t, 1)
	const other = `{"pid":4,"procStart":"1","sessionId":"s4","pidDomain":"linux:m:pid:[2]"}`
	f.entry(0, "4.json", other[:40])
	r := Reader{ConfigDirs: f.dirs, ProcRoot: f.proc, Domain: "linux:m:pid:[1]"}
	if got := r.Read(); got.Err != nil || len(got.Unknown) != 1 || filepath.Base(got.Unknown[0]) != "4.json" {
		t.Errorf("got %+v", got)
	}
	// Nobody has been writing it for a while: it is a leftover.
	old := time.Now().Add(-2 * writeTime)
	if err := os.Chtimes(filepath.Join(f.dirs[0], "sessions", "4.json"), old, old); err != nil {
		t.Fatal(err)
	}
	if got := r.Read(); got.Err != nil || len(got.Unknown)+len(got.Foreign) != 0 {
		t.Errorf("got %+v", got)
	}
	// One that names its session only concerns that session.
	f.entry(0, "5.json", `{"sessionId":"s5"}`)
	if got := r.Read(); got.Err != nil || len(got.Unknown) != 0 || got.Foreign["s5"] == "" {
		t.Errorf("got %+v", got)
	}
	reads := 0
	r.readFile = func(string) ([]byte, error) {
		if reads++; reads < 3 {
			return []byte(other[:40]), nil
		}
		return []byte(other), nil
	}
	if got := r.Read(); len(got.Unknown) != 0 || got.Foreign["s4"] == "" {
		t.Errorf("got %+v", got)
	}
}

func TestLocalDomain(t *testing.T) {
	if got := LocalDomain(); got != "" && !regexp.MustCompile(`^linux:[0-9a-f]+:pid:\[\d+\]$`).MatchString(got) {
		t.Errorf("got %q", got)
	}
}
