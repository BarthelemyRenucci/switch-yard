package account

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

// maxAge is how old a usage may be. Quotas are reset after a few hours.
const maxAge = time.Hour

type window struct {
	Pct      *float64
	ResetsAt string
}

// used returns what the window reports, unless it has started again since.
func (w *window) used() (pct float64, known bool) {
	if w == nil || w.Pct == nil {
		return 0, false
	}
	if reset, err := time.Parse(time.RFC3339, w.ResetsAt); err == nil && !time.Now().Before(reset) {
		return 0, false
	}
	return *w.Pct, true
}

type limits struct{ FiveHour, SevenDay *window }

func (l *limits) fiveHour() (pct float64, known bool) {
	if l == nil {
		return 0, false
	}
	return l.FiveHour.used()
}

// highest returns the usage that will block the account first.
func (l *limits) highest() (pct float64, known bool) {
	pct, known = l.fiveHour()
	if l != nil {
		if week, ok := l.SevenDay.used(); ok {
			pct, known = max(pct, week), true
		}
	}
	return pct, known
}

type reported struct {
	Number             int
	Usage              *limits
	LastGoodUsage      *limits
	LastGoodAgeSeconds float64
}

// read returns what get finds in the current usage, or else in the last known
// one if it is recent.
func (r reported) read(get func(*limits) (float64, bool)) (pct float64, known bool) {
	pct, known = get(r.Usage)
	if !known && r.LastGoodAgeSeconds < maxAge.Seconds() {
		pct, known = get(r.LastGoodUsage)
	}
	return pct, known
}

func parseList(list string) ([]reported, error) {
	var file struct{ Accounts []reported }
	if err := json.Unmarshal([]byte(list), &file); err != nil {
		return nil, fmt.Errorf("parse the output of cswap: %w", err)
	}
	return file.Accounts, nil
}

// Usage returns the share of its quota that each account has used, in percent,
// from the output of `cswap list --json`. Accounts whose usage is unknown are
// left out.
func Usage(list string) (map[int]float64, error) {
	accounts, err := parseList(list)
	if err != nil {
		return nil, err
	}
	all := map[int]float64{}
	for _, a := range accounts {
		if pct, known := a.read((*limits).highest); known {
			all[a.Number] = pct
		}
	}
	return all, nil
}

// FiveHour is what an account has used of its five hour limit.
type FiveHour struct {
	Number int
	Used   float64 // in percent
	Known  bool
}

// FiveHours returns the share of its five hour limit that each account has used,
// from the same output, by account number.
func FiveHours(list string) ([]FiveHour, error) {
	accounts, err := parseList(list)
	if err != nil {
		return nil, err
	}
	var all []FiveHour
	for _, a := range accounts {
		pct, known := a.read((*limits).fiveHour)
		all = append(all, FiveHour{Number: a.Number, Used: pct, Known: known})
	}
	slices.SortFunc(all, func(a, b FiveHour) int { return a.Number - b.Number })
	return all, nil
}
