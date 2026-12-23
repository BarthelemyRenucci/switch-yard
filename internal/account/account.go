// Package account maps Claude identities to claude-swap accounts.
package account

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"

	"github.com/BarthelemyRenucci/switch-yard/internal/session"
)

// Account is an account managed by claude-swap.
type Account struct {
	Number   int
	Email    string
	Identity session.Identity
}

// List is the set of managed accounts, ordered by number.
type List []Account

// Find returns the account with this identity.
func (l List) Find(id session.Identity) (Account, bool) {
	i := slices.IndexFunc(l, func(a Account) bool { return a.Identity == id })
	if i < 0 {
		return Account{}, false
	}
	return l[i], true
}

// Load reads the claude-swap account list. A missing file means no account.
// The error joins every unusable entry; the accounts returned with it are valid.
//
// It reads the file rather than `cswap list --json`, whose output lacks the
// account UUID.
func Load(path string) (List, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read claude-swap accounts: %w", err)
	}
	var file struct {
		Accounts map[string]struct {
			Email            string `json:"email"`
			UUID             string `json:"uuid"`
			OrganizationUUID string `json:"organizationUuid"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	var list List
	var problems []error
	for key, a := range file.Accounts {
		n, err := strconv.Atoi(key)
		if err != nil {
			problems = append(problems, fmt.Errorf("parse %s: account number %q is not a number", path, key))
			continue
		}
		list = append(list, Account{Number: n, Email: a.Email,
			Identity: session.Identity{AccountUUID: a.UUID, OrganizationUUID: a.OrganizationUUID}})
	}
	slices.SortFunc(list, func(a, b Account) int { return a.Number - b.Number })
	return list, errors.Join(problems...)
}
