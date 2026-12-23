// Package statusline renders the bar at the bottom of a session.
package statusline

import (
	"fmt"
	"strings"

	"github.com/BarthelemyRenucci/switch-yard/internal/board"
	"github.com/BarthelemyRenucci/switch-yard/internal/text"
	"github.com/BarthelemyRenucci/switch-yard/internal/theme"
)

// Render returns the bar, in tmux format syntax, of the session whose process
// is pid. dead means that the process has exited.
func Render(s board.Snapshot, pid int, dead bool) string {
	var parts []string
	c, found := s.Find(pid)
	switch {
	case dead:
		parts = append(parts, "session ended with an error, C-x k closes it")
	case !found:
		parts = append(parts, "starting")
	default:
		parts = append(parts, "#[bold]"+escape(c.Repo)+"#[nobold]")
		if c.Account != nil {
			parts = append(parts, fmt.Sprintf("#[fg=colour%d]%d %s#[default]",
				theme.Account(c.Account.Number), c.Account.Number, escape(c.Account.Email)))
		} else {
			parts = append(parts, "account ?")
		}
	}
	if waiting := s.Waiting(pid); waiting > 0 {
		parts = append(parts, fmt.Sprintf("#[fg=colour16,bg=colour220] %d waiting for you, C-x b #[default]", waiting))
	}
	if found && !dead && c.Title != "" {
		parts = append(parts, escape(c.Title)) // last, as tmux cuts the end
	}
	// The final space keeps a title ending in "#" apart from what tmux adds.
	return " " + strings.Join(parts, " │ ") + " "
}

// escape keeps text from session content literal: tmux interprets what the bar
// command prints, including #(command).
func escape(s string) string {
	return strings.ReplaceAll(text.Clean(s), "#", "##")
}
