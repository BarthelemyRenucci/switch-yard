package account

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/BarthelemyRenucci/switch-yard/internal/session"
)

func writeFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "file.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLogin(t *testing.T) {
	got, err := Login(writeFile(t, `{"other":1,"oauthAccount":{"accountUuid":"u","organizationUuid":"o","x":2}}`))
	if want := (session.Identity{AccountUUID: "u", OrganizationUUID: "o"}); err != nil || got != want {
		t.Errorf("got %+v, %v", got, err)
	}
	for _, path := range []string{writeFile(t, `{}`), filepath.Join(t.TempDir(), "absent")} {
		if got, err := Login(path); err != nil || got != (session.Identity{}) {
			t.Errorf("no login: got %+v, %v", got, err)
		}
	}
	if _, err := Login(writeFile(t, `{`)); err == nil {
		t.Error("invalid file: want an error")
	}
}

func TestMapped(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"work/app/sub", "work-other", "gone"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(root, "work/app"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	mappings := writeFile(t, fmt.Sprintf(`{"schemaVersion":1,"mappings":{
		%q:{"email":"a@example.com","organizationUuid":"o1"},
		%q:{"email":"a@example.com","organizationUuid":"o2"},
		%q:{"email":"removed@example.com","organizationUuid":"o1"}}}`,
		filepath.Join(root, "work"), filepath.Join(root, "work/app"), filepath.Join(root, "gone")))
	list := List{
		{Number: 1, Email: "a@example.com", Identity: session.Identity{OrganizationUUID: "o1"}},
		{Number: 2, Email: "a@example.com", Identity: session.Identity{OrganizationUUID: "o2"}},
	}
	for dir, want := range map[string]int{
		"work": 1, "work/app": 2, "work/app/sub": 2, "link": 2, "work-other": 0, "gone": 0, ".": 0,
	} {
		got, ok, err := list.Mapped(mappings, filepath.Join(root, dir))
		if err != nil || ok != (want != 0) || got.Number != want {
			t.Errorf("%s: got %+v, %v, %v; want account %d", dir, got, ok, err, want)
		}
	}
	if _, ok, err := list.Mapped(filepath.Join(root, "absent"), root); ok || err != nil {
		t.Errorf("no mappings file: got %v, %v", ok, err)
	}
	if _, _, err := list.Mapped(writeFile(t, `{`), root); err == nil {
		t.Error("invalid mappings: want an error")
	}
}
