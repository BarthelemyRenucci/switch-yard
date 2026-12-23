package feed

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/BarthelemyRenucci/switch-yard/internal/account"
	"github.com/BarthelemyRenucci/switch-yard/internal/board"
	"github.com/BarthelemyRenucci/switch-yard/internal/index"
	"github.com/BarthelemyRenucci/switch-yard/internal/layout"
	"github.com/BarthelemyRenucci/switch-yard/internal/session"
	"github.com/BarthelemyRenucci/switch-yard/internal/store"
	"github.com/BarthelemyRenucci/switch-yard/internal/text"
	"github.com/BarthelemyRenucci/switch-yard/internal/transcript"
)

const (
	recent    = 7 * 24 * time.Hour // how long a session stays among the done ones
	pastLimit = 50                 // cards per column: beyond, searching is faster than scrolling
)

// Past updates the index and returns the sessions that match words. Without
// words, it returns the recent ones and the archive. live holds the IDs of the
// live sessions whose pull requests are wanted.
func Past(ctx context.Context, files layout.Layout, words string, live []string) board.Past {
	s, err := store.Open(ctx, files.Index())
	if err != nil {
		return board.Past{Err: err}
	}
	defer s.Close()
	_, updateErr := index.Update(ctx, s, files.Projects())
	accounts, accountsErr := account.Load(files.SwapAccounts())

	done := store.Query{Words: words, Scope: store.NotArchived, Limit: pastLimit + 1}
	if words == "" {
		done.Since = time.Now().Add(-recent)
	}
	found, doneErr := s.Find(ctx, done)
	archived, archivedErr := s.Find(ctx, store.Query{Words: words, Scope: store.Archived, Limit: pastLimit + 1})

	past := board.Past{PRs: map[string][]int{}, More: map[session.Column]bool{}, Err: errors.Join(updateErr, accountsErr, doneErr, archivedErr)}
	for _, sessions := range [][]store.Session{found, archived} {
		for i, v := range sessions {
			c := endedCard(v, accounts)
			if i == pastLimit {
				past.More[c.Column] = true
				break
			}
			past.Cards = append(past.Cards, c)
		}
	}
	for _, id := range live {
		if facts, err := s.Facts(ctx, id); err == nil { // a new session is not indexed yet
			past.PRs[id] = numbers(facts.PRs)
		}
	}
	return past
}

func endedCard(v store.Session, accounts account.List) board.Card {
	c := board.Card{ID: v.ID, Column: session.EndedColumn(v.Archived), Title: text.Clean(v.Facts.Title()),
		Repo: text.Clean(v.Repo), Branch: text.Clean(v.Facts.Branch), Since: v.Facts.Active, Started: v.Facts.Started, PRs: numbers(v.Facts.PRs), Summary: text.Clean(v.Summary)}
	if a, ok := accounts.Find(v.Facts.Owner); ok {
		c.Account = &a
	}
	if _, err := os.Stat(v.Facts.CWD); err != nil {
		c.Detail = "directory is gone"
	}
	return c
}

func numbers(prs []transcript.PR) []int {
	var all []int
	for _, pr := range prs {
		all = append(all, pr.Number)
	}
	return all
}
