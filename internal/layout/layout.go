// Package layout knows where Claude Code and claude-swap keep their files.
package layout

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Layout resolves paths from a home directory.
//
// It deliberately ignores CLAUDE_CONFIG_DIR: sy may be started from inside a
// session, and must still see every account.
type Layout struct {
	home     string
	data     string
	swapRoot string
}

// New returns the layout for home. As in claude-swap, a leading ~ in xdgDataHome
// is expanded, and a relative path is ignored.
func New(home, xdgDataHome string) Layout {
	data := filepath.Join(home, ".local", "share")
	if rest, ok := strings.CutPrefix(xdgDataHome, "~"); ok && (rest == "" || rest[0] == '/') {
		xdgDataHome = home + rest
	}
	if filepath.IsAbs(xdgDataHome) {
		data = xdgDataHome
	}
	return Layout{home: home, data: data, swapRoot: filepath.Join(data, "claude-swap")}
}

// Index is the index of past sessions.
func (l Layout) Index() string { return filepath.Join(l.data, "switch-yard", "index.db") }

// ResumeLock prevents two sy from resuming a session together. It stands beside
// the index, whose directory exists by then.
func (l Layout) ResumeLock() string { return filepath.Join(l.data, "switch-yard", "resume.lock") }

// SummaryLock prevents two sy from summarizing the same sessions.
func (l Layout) SummaryLock() string { return filepath.Join(l.data, "switch-yard", "summary.lock") }

// ClaudeDir is the configuration directory of the default login.
func (l Layout) ClaudeDir() string { return filepath.Join(l.home, ".claude") }

// Projects holds the transcripts, which claude-swap shares between accounts.
func (l Layout) Projects() string { return filepath.Join(l.ClaudeDir(), "projects") }

// Settings is the user settings file.
func (l Layout) Settings() string { return filepath.Join(l.ClaudeDir(), "settings.json") }

// SwapAccounts is the claude-swap account list. It contains no credentials.
func (l Layout) SwapAccounts() string { return filepath.Join(l.swapRoot, "sequence.json") }

// SwapMappings is the claude-swap file that ties directories to accounts.
func (l Layout) SwapMappings() string { return filepath.Join(l.swapRoot, "mappings.json") }

// LoginConfig is the file that names the login a configuration directory uses.
// Claude Code keeps the default one beside ~/.claude rather than inside.
func (l Layout) LoginConfig(configDir string) string {
	if configDir == l.ClaudeDir() {
		return filepath.Join(l.home, ".claude.json")
	}
	return filepath.Join(configDir, ".claude.json")
}

// ConfigDirs returns the default configuration directory followed by one
// directory per claude-swap profile. Having no profile is not an error.
func (l Layout) ConfigDirs() ([]string, error) {
	dirs := []string{l.ClaudeDir()}
	root := filepath.Join(l.swapRoot, "sessions")
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return dirs, nil
	}
	if err != nil {
		return dirs, fmt.Errorf("list claude-swap profiles: %w", err)
	}
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, filepath.Join(root, e.Name()))
		}
	}
	return dirs, nil
}
