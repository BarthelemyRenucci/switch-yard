package transcript

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BarthelemyRenucci/switch-yard/internal/session"
)

func owner(n string) string {
	return `{"type":"session-owner","accountUuid":"u` + n + `","organizationUuid":"o` + n + `","sessionId":"s"}`
}

func TestOwner(t *testing.T) {
	filler := func(n int) string { return `{"type":"user","text":"` + strings.Repeat("x", n) + `"}` }
	one, two := session.Identity{AccountUUID: "u1", OrganizationUUID: "o1"}, session.Identity{AccountUUID: "u2", OrganizationUUID: "o2"}
	quoted := `{"type":"user","text":"{\"type\":\"session-owner\",\"accountUuid\":\"u9\"}"}`

	tests := map[string]struct {
		content string
		want    session.Identity
		err     error
	}{
		"last one wins":           {owner("1") + "\n" + owner("2") + "\n", two, nil},
		"no final newline":        {owner("1") + "\n" + owner("2"), two, nil},
		"partial last line":       {owner("1") + "\n" + owner("2")[:40], one, nil},
		"quoted in a message":     {owner("1") + "\n" + quoted + "\n", one, nil},
		"other type":              {owner("1") + "\n" + `{"type":"x","note":"session-owner","accountUuid":"u9"}` + "\n", one, nil},
		"owner without account":   {owner("1") + "\n" + `{"type":"session-owner"}` + "\n", one, nil},
		"behind several chunks":   {owner("1") + "\n" + filler(3*chunkSize) + "\n", one, nil},
		"first line, small lines": {owner("1") + "\n" + strings.Repeat(filler(100)+"\n", 2000), one, nil},
		"none":                    {filler(10) + "\n", session.Identity{}, ErrNotFound},
		"empty file":              {"", session.Identity{}, ErrNotFound},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			projects := transcriptFile(t, tt.content)
			got, err := Owner(projects, "s")
			if got != tt.want || !errors.Is(err, tt.err) {
				t.Fatalf("got %+v, %v; want %+v, %v", got, err, tt.want, tt.err)
			}
		})
	}
}

// An owner line must be found wherever a chunk boundary cuts it.
func TestOwnerAcrossChunkBoundary(t *testing.T) {
	want := session.Identity{AccountUUID: "u1", OrganizationUUID: "o1"}
	line := owner("1") + "\n"
	for cut := 0; cut <= len(line); cut++ {
		content := "{}\n" + line + strings.Repeat("y", chunkSize-cut)
		got, err := lastOwner(strings.NewReader(content), int64(len(content)))
		if err != nil || got != want {
			t.Fatalf("cut at %d: got %+v, %v", cut, got, err)
		}
	}
}

type failingReader struct{}

func (failingReader) ReadAt([]byte, int64) (int, error) { return 0, errors.New("disk error") }

func TestOwnerReportsReadError(t *testing.T) {
	if _, err := lastOwner(failingReader{}, 10); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("got %v, want the read error", err)
	}
}

func BenchmarkOwnerLongLine(b *testing.B) {
	content := owner("1") + "\n" + strings.Repeat("x", 32<<20)
	for b.Loop() {
		if _, err := lastOwner(strings.NewReader(content), int64(len(content))); err != nil {
			b.Fatal(err)
		}
	}
}

func TestOwnerUnknownSession(t *testing.T) {
	projects := transcriptFile(t, owner("1"))
	if _, err := Owner(projects, "other"); !errors.Is(err, ErrNotFound) {
		t.Errorf("got %v, want ErrNotFound", err)
	}
	for _, id := range []string{"", "../p/s", "/etc/passwd"} {
		if _, err := Owner(projects, id); err == nil || errors.Is(err, ErrNotFound) {
			t.Errorf("ID %q must be rejected, got %v", id, err)
		}
	}
}

func transcriptFile(t *testing.T, content string) (projects string) {
	t.Helper()
	projects = t.TempDir()
	if err := os.Mkdir(filepath.Join(projects, "p"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projects, "p", "s.jsonl"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return projects
}
