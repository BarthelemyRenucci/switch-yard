package feed

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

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
	recent        = 7 * 24 * time.Hour // how long a session stays among the done ones
	pastLimit     = 50                 // cards per column: beyond, searching is faster than scrolling
	dirSessions   = 2000               // sessions whose directory is proposed for a new one
	excerptLength = 500                // characters, more than a line can show
	excerptBefore = 30
)

// Past updates the index and returns the recent sessions and the archive. live
// holds the IDs of the live sessions whose pull requests are wanted.
func Past(ctx context.Context, files layout.Layout, live []string) board.Past {
	h, err := openHistory(ctx, files)
	if err != nil {
		return board.Past{Err: err}
	}
	defer h.Close()
	found, doneErr := h.Find(ctx, store.Query{Scope: store.NotArchived, Since: time.Now().Add(-recent), Limit: pastLimit + 1})
	archived, archivedErr := h.Find(ctx, store.Query{Scope: store.Archived, Limit: pastLimit + 1})
	_, hideLimits, settingErr := h.Setting(ctx, store.HideLimits)

	past := board.Past{PRs: map[string][]int{}, More: map[session.Column]bool{},
		Err: errors.Join(h.problems, doneErr, archivedErr, settingErr)}
	if settingErr == nil {
		past.ShowLimits = new(!hideLimits)
	}
	for _, sessions := range [][]store.Session{found, archived} {
		for i, v := range sessions {
			c := endedCard(v, h.accounts)
			if i == pastLimit {
				past.More[c.Column] = true
				break
			}
			past.Cards = append(past.Cards, c)
		}
	}
	for _, id := range live {
		if facts, err := h.Facts(ctx, id); err == nil { // a new session is not indexed yet
			past.PRs[id] = numbers(facts.PRs)
		}
	}
	return past
}

// Search updates the index and returns the sessions that match words, however
// old, or the most recent ones without words.
func Search(ctx context.Context, files layout.Layout, words string) board.Found {
	h, err := openHistory(ctx, files)
	if err != nil {
		return board.Found{Err: err}
	}
	defer h.Close()
	sessions, err := h.Find(ctx, store.Query{Words: words, Limit: pastLimit + 1})
	found := board.Found{More: len(sessions) > pastLimit, Err: errors.Join(h.problems, err)}
	for _, v := range sessions[:min(len(sessions), pastLimit)] {
		c := endedCard(v, h.accounts)
		c.Excerpt = excerpt(v.Facts, words)
		for _, k := range v.Keywords {
			c.Keywords = append(c.Keywords, text.Clean(k))
		}
		found.Cards = append(found.Cards, c)
	}
	return found
}

// Dirs updates the index and returns the directories where sessions took place
// and that still exist, the last used first. They are valid even with an error.
func Dirs(ctx context.Context, files layout.Layout) ([]string, error) {
	h, err := openHistory(ctx, files)
	if err != nil {
		return nil, err
	}
	defer h.Close()
	sessions, err := h.Find(ctx, store.Query{Limit: dirSessions})
	var dirs []string
	seen := map[string]bool{"": true} // unknown
	for _, v := range sessions {
		dir := v.Facts.CWD
		if seen[dir] {
			continue
		}
		seen[dir] = true
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			dirs = append(dirs, dir)
		}
	}
	return dirs, errors.Join(h.problems, err)
}

// history is the index, up to date, and what goes with it.
type history struct {
	*store.Store
	accounts account.List
	problems error // the index can be searched all the same
}

func openHistory(ctx context.Context, files layout.Layout) (history, error) {
	s, err := store.Open(ctx, files.Index())
	if err != nil {
		return history{}, err
	}
	_, updateErr := index.Update(ctx, s, files.Projects())
	accounts, accountsErr := account.Load(files.SwapAccounts())
	return history{s, accounts, errors.Join(updateErr, accountsErr)}, nil
}

// excerpt returns the last prompt that contains all the words, from a little
// before the first of them, or else the last prompt. It is empty when it would
// only repeat the title.
func excerpt(facts transcript.Facts, words string) string {
	if len(facts.Prompts) == 0 {
		return ""
	}
	chosen, start := facts.Prompts[len(facts.Prompts)-1], 0
	wanted := strings.Fields(strings.Map(unicode.ToLower, words))
	for _, p := range slices.Backward(facts.Prompts) {
		if at, ok := locateWords(p, wanted); ok {
			chosen, start = p, at
			break
		}
	}
	if chosen == facts.Title() {
		return ""
	}
	runes, before := []rune(chosen), ""
	if start > excerptBefore {
		runes, before = runes[start-excerptBefore:], "…"
	}
	return before + text.Clean(string(runes[:min(len(runes), excerptLength)]))
}

// locateWords returns how many characters come before the first of the words,
// if s contains them all.
func locateWords(s string, wanted []string) (at int, ok bool) {
	lower := strings.Map(unicode.ToLower, s) // character by character, to keep the count
	first := len(lower)
	for _, w := range wanted {
		i := strings.Index(lower, w)
		if i < 0 {
			return 0, false
		}
		first = min(first, i)
	}
	if len(wanted) == 0 {
		first = 0
	}
	return utf8.RuneCountInString(lower[:first]), true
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
