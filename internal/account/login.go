package account

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/BarthelemyRenucci/switch-yard/internal/session"
)

// Login returns the identity named by a Claude Code configuration file, or the
// zero Identity when it names none. The file holds no credentials.
func Login(path string) (session.Identity, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return session.Identity{}, nil
	}
	if err != nil {
		return session.Identity{}, fmt.Errorf("read login: %w", err)
	}
	var file struct {
		OAuthAccount struct {
			AccountUUID      string `json:"accountUuid"`
			OrganizationUUID string `json:"organizationUuid"`
		} `json:"oauthAccount"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return session.Identity{}, fmt.Errorf("parse %s: %w", path, err)
	}
	return session.Identity(file.OAuthAccount), nil
}

// Mapped returns the account claude-swap ties to dir or to its nearest mapped
// ancestor. ok is false when there is none, or when it is no longer managed.
func (l List) Mapped(mappingsPath, dir string) (a Account, ok bool, err error) {
	data, err := os.ReadFile(mappingsPath)
	if errors.Is(err, fs.ErrNotExist) {
		return a, false, nil
	}
	if err != nil {
		return a, false, fmt.Errorf("read claude-swap mappings: %w", err)
	}
	var file struct {
		Mappings map[string]struct {
			Email            string `json:"email"`
			OrganizationUUID string `json:"organizationUuid"`
		} `json:"mappings"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return a, false, fmt.Errorf("parse %s: %w", mappingsPath, err)
	}
	// claude-swap stores resolved paths.
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return a, false, fmt.Errorf("resolve directory: %w", err)
	}
	for {
		if m, found := file.Mappings[dir]; found {
			for _, a := range l {
				if a.Email == m.Email && a.Identity.OrganizationUUID == m.OrganizationUUID {
					return a, true, nil
				}
			}
			return Account{}, false, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return a, false, nil
		}
		dir = parent
	}
}
