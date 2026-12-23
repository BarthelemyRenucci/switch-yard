package account

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/BarthelemyRenucci/switch-yard/internal/session"
)

func load(t *testing.T, content string) (List, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sequence.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return Load(path)
}

func TestLoadAndFind(t *testing.T) {
	// Accounts 2 and 10 share an organization; 1 and 2 share a person.
	list, err := load(t, `{"activeAccountNumber":1,"accounts":{
		"10":{"email":"c@example.com","uuid":"u2","organizationUuid":"o2"},
		"2":{"email":"b@example.com","uuid":"u1","organizationUuid":"o2"},
		"1":{"email":"a@example.com","uuid":"u1","organizationUuid":"o1"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[0].Number != 1 || list[1].Number != 2 || list[2].Number != 10 {
		t.Fatalf("want accounts 1, 2, 10 in order, got %+v", list)
	}
	for id, want := range map[session.Identity]string{
		{AccountUUID: "u1", OrganizationUUID: "o1"}: "a@example.com",
		{AccountUUID: "u1", OrganizationUUID: "o2"}: "b@example.com",
		{AccountUUID: "u2", OrganizationUUID: "o2"}: "c@example.com",
	} {
		if got, ok := list.Find(id); !ok || got.Email != want {
			t.Errorf("Find(%v) = %+v, %v; want %s", id, got, ok, want)
		}
	}
	if got, ok := list.Find(session.Identity{AccountUUID: "u2", OrganizationUUID: "o1"}); ok {
		t.Errorf("unknown identity matched %+v", got)
	}
}

func TestLoadMissingFile(t *testing.T) {
	list, err := Load(filepath.Join(t.TempDir(), "absent.json"))
	if err != nil || len(list) != 0 {
		t.Fatalf("got %v, %v", list, err)
	}
}

func TestLoadRejectsBadFile(t *testing.T) {
	for _, content := range []string{``, `{"accounts":`} {
		if list, err := load(t, content); err == nil {
			t.Errorf("%q: got %v, want an error", content, list)
		}
	}
}

func TestLoadKeepsValidAccounts(t *testing.T) {
	list, err := load(t, `{"accounts":{"one":{"email":"x@example.com"},"2":{"email":"b@example.com"}}}`)
	if err == nil || len(list) != 1 || list[0].Number != 2 {
		t.Errorf("got %+v, %v; want account 2 and an error", list, err)
	}
}
