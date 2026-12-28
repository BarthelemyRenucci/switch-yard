package main

import (
	"context"
	"os"
	"path/filepath"

	tea "charm.land/bubbletea/v2"

	"github.com/BarthelemyRenucci/switch-yard/internal/feed"
	"github.com/BarthelemyRenucci/switch-yard/internal/layout"
	"github.com/BarthelemyRenucci/switch-yard/internal/tui"
)

// pickDir asks for a directory, and proposes current first. It returns "" when
// the user gives up.
func pickDir(ctx context.Context, files layout.Layout, current string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(current); err != nil || !info.IsDir() {
		current = "" // deleted under the session
	}
	reading, stop := context.WithCancel(ctx) // the choice may come before the index
	defer stop()
	do := tui.Folders{
		Known: func() ([]string, error) { return feed.Dirs(reading, files) },
		List:  subdirectories,
	}
	last, err := tea.NewProgram(tui.NewPicker(do, current, home), tea.WithContext(ctx), tea.WithoutSignalHandler()).Run()
	if ctx.Err() != nil {
		return "", nil // interrupted by the user, or the terminal is gone
	}
	if err != nil {
		return "", err
	}
	return last.(tui.Picker).Chosen(), nil
}

// subdirectories returns the names of the directories in dir, and of the links
// to directories.
func subdirectories(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		isDir := e.IsDir()
		if e.Type()&os.ModeSymlink != 0 {
			info, err := os.Stat(filepath.Join(dir, e.Name()))
			isDir = err == nil && info.IsDir()
		}
		if isDir {
			names = append(names, e.Name())
		}
	}
	return names, nil
}
