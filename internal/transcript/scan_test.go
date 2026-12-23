package transcript

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/BarthelemyRenucci/switch-yard/internal/session"
)

const sample = `{"type":"user","timestamp":"2026-01-02T10:00:00Z","cwd":"/a","gitBranch":"main","entrypoint":"cli","origin":{"kind":"human"},"message":{"content":"fix the login"}}
{"type":"ai-title","aiTitle":"Login fix"}
{"type":"user","message":{"content":[{"type":"tool_result","content":"noise"},{"type":"text","text":"noise"}]}}
{"type":"user","origin":{"kind":"task-notification"},"message":{"content":"noise"}}
{"type":"user","isMeta":true,"message":{"content":"noise"}}
{"type":"user","isCompactSummary":true,"message":{"content":"noise"}}
{"type":"user","isSidechain":true,"cwd":"/noise","message":{"content":"noise"}}
{"type":"user","message":{"content":"<command-name>/noise</command-name>"}}
{"type":"user","message":{"content":"[Request interrupted by user]"}}
{"type":"user","message":{"content":"<local-command-stdout>noise</local-command-stdout>"}}
{"type":"user","message":{"content":"<bash-stdout>noise</bash-stdout>"}}
{"type":"user","message":{"content":"<system-reminder>noise</system-reminder>"}}
{"type":"user","message":{"content":"<command-message>plan</command-message> <command-name>/plan</command-name>\n <command-args>migrate billing</command-args>"}}
{"type":"user","message":{"content":"<command-name>/noise</command-name> <command-args></command-args>"}}
{"type":"attachment","attachment":{"type":"queued_command","commandMode":"prompt","origin":{"kind":"human"},"prompt":"also this"}}
{"type":"attachment","attachment":{"type":"queued_command","commandMode":"prompt","origin":{"kind":"human"},"prompt":[{"type":"text","text":"and that"}]}}
{"type":"attachment","attachment":{"type":"queued_command","commandMode":"prompt","origin":{"kind":"peer"},"prompt":"noise"}}
{"type":"attachment","attachment":{"type":"queued_command","commandMode":"bash","origin":{"kind":"human"},"prompt":"noise"}}
{"type":"attachment","isSidechain":true,"attachment":{"type":"queued_command","commandMode":"prompt","origin":{"kind":"human"},"prompt":"noise"}}
{"type":"attachment","attachment":{"type":"file","prompt":"noise"}}
{"type":"attachment","attachment":"odd"}
{"type":"user","message":{"content":"an old entry has no origin"}}
{"type":"user","origin":{"kind":"human"},"message":{"content":[{"type":"image"},{"type":"text","text":"see this"},{"type":"text","text":"picture"}]}}
not json
{"type":"future","anything":[1]}
{"type":"pr-link","prUrl":"https://x/pull/1","prNumber":1,"prRepository":"o/r"}
{"type":"pr-link","prUrl":"https://x/pull/1","prNumber":1,"prRepository":"o/r"}

{"type":"session-owner","accountUuid":"u1","organizationUuid":"o1"}
{"type":"assistant","timestamp":"2026-01-02T11:00:00Z","cwd":"/noise"}
{"type":"user","timestamp":12,"cwd":"/b","gitBranch":["odd"],"message":7}
{"type":"user","gitBranch":"HEAD"}
{"type":"custom-title","customTitle":"Mine"}
`

var sampleFacts = Facts{
	CWD: "/a", Branch: "main", CustomTitle: "Mine", AITitle: "Login fix", Entrypoint: "cli",
	Owner:   session.Identity{AccountUUID: "u1", OrganizationUUID: "o1"},
	Prompts: []string{"fix the login", "/plan migrate billing", "also this", "and that", "an old entry has no origin", "see this\npicture"},
	PRs:     []PR{{"https://x/pull/1", 1, "o/r"}},
	Started: time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC), Active: time.Date(2026, 1, 2, 11, 0, 0, 0, time.UTC),
	Unreadable: 1,
}

func TestScan(t *testing.T) {
	got, n, err := Scan(strings.NewReader(sample))
	if err != nil || n != int64(len(sample)) {
		t.Fatalf("read %d of %d bytes, %v", n, len(sample), err)
	}
	if !reflect.DeepEqual(got, sampleFacts) {
		t.Errorf("got  %+v\nwant %+v", got, sampleFacts)
	}
}

// Wherever a first reading stops, reading the rest later gives the same facts.
func TestScanInTwoParts(t *testing.T) {
	for cut := 0; cut <= len(sample); cut += 7 {
		facts, n, err := Scan(strings.NewReader(sample[:cut]))
		if err != nil {
			t.Fatal(err)
		}
		rest, m, err := Scan(strings.NewReader(sample[n:]))
		if err != nil || n+m != int64(len(sample)) {
			t.Fatalf("cut at %d: read %d+%d bytes, %v", cut, n, m, err)
		}
		if facts.Merge(rest); !reflect.DeepEqual(facts, sampleFacts) {
			t.Fatalf("cut at %d: got %+v", cut, facts)
		}
	}
}

func TestTitle(t *testing.T) {
	long := strings.Repeat("é", 100)
	for _, tt := range []struct {
		facts Facts
		want  string
	}{
		{sampleFacts, "Mine"},
		{Facts{AITitle: "AI", Prompts: []string{"p"}}, "AI"},
		{Facts{Prompts: []string{"first\nline", "p"}}, "first"},
		{Facts{Prompts: []string{long}}, long[:160] + "…"},
		{Facts{}, ""},
	} {
		if got := tt.facts.Title(); got != tt.want {
			t.Errorf("got %q, want %q", got, tt.want)
		}
	}
}
