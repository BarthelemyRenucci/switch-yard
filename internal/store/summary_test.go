package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func pending(t *testing.T, s *Store, after, before int, again bool) string {
	t.Helper()
	at := func(day int) time.Time {
		if day == 0 {
			return time.Time{}
		}
		return sample("", day, "").Facts.Active
	}
	all, err := s.ToSummarize(context.Background(), at(after), at(before), again)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, v := range all {
		names = append(names, v.ID)
	}
	return strings.Join(names, " ")
}

func TestSummary(t *testing.T) {
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "i"))
	a := sample("a", 3, "alpha", "one")
	store(t, s, 2, a, sample("b", 5, "beta", "two"))
	if got := pending(t, s, 0, 9, false); got != "b a" {
		t.Errorf("got %q", got)
	}
	if got := pending(t, s, 4, 9, false) + "|" + pending(t, s, 0, 5, false); got != "b|a" {
		t.Errorf("got %q", got)
	}
	if err := s.SetSummary(ctx, "a", a.Facts.Active, "Repaired the œuvre", []string{"authentification", "single sign-on"}); err != nil {
		t.Fatal(err)
	}
	if got := pending(t, s, 0, 9, false); got != "b" {
		t.Errorf("got %q", got)
	}
	found := func(when string) {
		t.Helper()
		for _, q := range []string{"oeuvre", "authent", "sign alpha one"} {
			if got := ids(t, s, q); len(got) != 1 || got[0] != "a" {
				t.Errorf("%s: %q finds %q", when, q, got)
			}
		}
		if v, err := s.Get(ctx, "a"); err != nil || v.Summary != "Repaired the œuvre" || len(v.Keywords) != 2 || v.Keywords[1] != "single sign-on" {
			t.Errorf("%s: got %+v, %v", when, v, err)
		}
	}
	found("at first")
	a.Facts.Active, a.Revision = a.Facts.Active.AddDate(0, 0, 1), 1 // it goes on
	store(t, s, 1, a)
	found("indexed again")
	if got := pending(t, s, 0, 9, false); got != "b a" {
		t.Errorf("an old summary must be made again: got %q", got)
	}
	if err := s.Archive(ctx, "a", true); err != nil {
		t.Fatal(err)
	}
	found("archived")
}

func TestFailuresAreNotRepeatedForever(t *testing.T) {
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "i"))
	a := sample("a", 3, "alpha")
	store(t, s, 1, a)
	fail := func() {
		t.Helper()
		if err := s.SummaryFailed(ctx, "a", a.Facts.Active, true); err != nil {
			t.Fatal(err)
		}
	}
	later := func() {
		t.Helper()
		if _, err := s.db.Exec("UPDATE kept SET failed_at = failed_at - 4000"); err != nil {
			t.Fatal(err)
		}
	}
	for range maxFailures/3 - 1 { // seldom the fault of the session: they count little
		if err := s.SummaryFailed(ctx, "a", a.Facts.Active, false); err != nil {
			t.Fatal(err)
		}
	}
	later()
	if got := pending(t, s, 0, 9, false); got != "a" {
		t.Errorf("got %q", got)
	}
	for i := range 3 {
		fail()
		if got := pending(t, s, 0, 9, false); got != "" {
			t.Errorf("tried again at once: %q", got)
		}
		later()
		if got := pending(t, s, 0, 9, false); (got == "a") != (i < 2) {
			t.Errorf("after %d failures: got %q", i+1, got)
		}
	}
	store(t, s, 2, sample("older", 2, "older"), scripted("script", 4))
	if got := pending(t, s, 0, 9, true); got != "older a" { // those that failed come last
		t.Errorf("when asked: got %q", got)
	}
	a.Facts.Active, a.Revision = a.Facts.Active.AddDate(0, 0, 1), 1
	store(t, s, 1, a)
	if got := pending(t, s, 0, 9, false); got != "a older" {
		t.Errorf("after new activity: got %q", got)
	}
}

// scripted is a session that no one took part in.
func scripted(id string, day int) Session {
	v := sample(id, day, id)
	v.Facts.Entrypoint = "sdk-cli"
	return v
}

func TestPause(t *testing.T) {
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "i"))
	for _, tt := range []struct {
		in   time.Duration
		want bool
	}{{time.Hour, true}, {-time.Hour, false}} {
		if err := s.Pause(ctx, "a", time.Now().Add(tt.in)); err != nil {
			t.Fatal(err)
		}
		got, err := s.Paused(ctx, "a")
		if other, _ := s.Paused(ctx, "b"); err != nil || got != tt.want || other {
			t.Errorf("%v: got %v, %v", tt.in, got, err)
		}
	}
}

func TestSettings(t *testing.T) {
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "i"))
	if _, ok, err := s.Setting(ctx, MaxUsage); ok || err != nil {
		t.Errorf("got %v, %v", ok, err)
	}
	for _, v := range []int64{5, 0} {
		if err := s.Set(ctx, MaxUsage, v); err != nil {
			t.Fatal(err)
		}
		if got, ok, err := s.Setting(ctx, MaxUsage); got != v || !ok || err != nil {
			t.Errorf("got %d, %v, %v", got, ok, err)
		}
	}
	if err := s.Unset(ctx, MaxUsage); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Setting(ctx, MaxUsage); ok {
		t.Error("still set")
	}
}

// An index of the first released version keeps its content.
func TestFirstVersionIsMigrated(t *testing.T) {
	ctx, path := context.Background(), filepath.Join(t.TempDir(), "i")
	saved := migrations
	defer func() { migrations = saved }()
	migrations = saved[:1]
	s := open(t, path)
	for _, q := range []string{
		`INSERT INTO sessions VALUES (5, 'a', '/gone', 1, 1, 1, 1, 100, 1, 'app', '{"CustomTitle":"alpha"}')`,
		`INSERT INTO search (rowid, title, prompts, repo, branch, prs) VALUES (5, 'alpha', 'one', 'app', 'main', '')`,
		`INSERT INTO kept VALUES ('a', 100)`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	migrations = saved
	s = open(t, path)
	if err := s.SetSummary(ctx, "a", time.Unix(100, 0), "text", []string{"word"}); err != nil {
		t.Fatal(err)
	}
	if all, err := s.Find(ctx, Query{Words: "alpha one word", Scope: Archived, Limit: 9}); err != nil || len(all) != 1 || all[0].Summary != "text" {
		t.Errorf("got %+v, %v", all, err)
	}
}
