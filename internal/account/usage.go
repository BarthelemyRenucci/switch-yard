package account

import (
	"encoding/json"
	"fmt"
	"time"
)

// maxAge is how old a usage may be. Quotas are reset after a few hours.
const maxAge = time.Hour

type limits struct {
	FiveHour, SevenDay *struct{ Pct *float64 }
}

// highest returns the usage that will block the account first.
func (l *limits) highest() (pct float64, known bool) {
	if l == nil {
		return 0, false
	}
	if l.FiveHour != nil && l.FiveHour.Pct != nil {
		pct, known = *l.FiveHour.Pct, true
	}
	if l.SevenDay != nil && l.SevenDay.Pct != nil {
		pct, known = max(pct, *l.SevenDay.Pct), true
	}
	return pct, known
}

// Usage returns the share of its quota that each account has used, in percent,
// from the output of `cswap list --json`. Accounts whose usage is unknown are
// left out.
func Usage(list string) (map[int]float64, error) {
	var file struct {
		Accounts []struct {
			Number             int
			Usage              *limits
			LastGoodUsage      *limits
			LastGoodAgeSeconds float64
		}
	}
	if err := json.Unmarshal([]byte(list), &file); err != nil {
		return nil, fmt.Errorf("parse the output of cswap: %w", err)
	}
	all := map[int]float64{}
	for _, a := range file.Accounts {
		pct, known := a.Usage.highest()
		if !known && a.LastGoodAgeSeconds < maxAge.Seconds() {
			pct, known = a.LastGoodUsage.highest()
		}
		if known {
			all[a.Number] = pct
		}
	}
	return all, nil
}
