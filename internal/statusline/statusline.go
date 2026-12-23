// Package statusline renders the bar at the bottom of a session.
package statusline

import (
	"fmt"
	"slices"
	"strings"

	"github.com/BarthelemyRenucci/switch-yard/internal/overview"
	"github.com/BarthelemyRenucci/switch-yard/internal/repo"
	"github.com/BarthelemyRenucci/switch-yard/internal/session"
	"github.com/BarthelemyRenucci/switch-yard/internal/text"
)

// accountColors are readable on the dark bar, and told apart by most people
// with color blindness. The account is always written out as well.
var accountColors = []int{39, 214, 170, 78, 222, 147}

// Render returns the bar, in tmux format syntax, of the session whose process
// is pid. dead means that the process has exited.
func Render(o overview.Overview, pid int, dead bool) string {
	var parts []string
	i := slices.IndexFunc(o.Sessions, func(s overview.Session) bool { return s.PID == pid })
	switch {
	case dead:
		parts = append(parts, "session ended with an error, C-x k closes it")
	case i < 0:
		// Claude Code registers a session once its folder is trusted.
		parts = append(parts, "starting")
	default:
		s := o.Sessions[i]
		parts = append(parts, "#[bold]"+escape(repo.Name(s.CWD))+"#[nobold]", accountLabel(s))
	}
	waiting := 0
	for _, s := range o.Sessions {
		if column, _ := s.Column(); column == session.ColumnWaiting && s.PID != pid {
			waiting++
		}
	}
	if waiting > 0 {
		parts = append(parts, fmt.Sprintf("#[fg=colour16,bg=colour220] %d waiting for you #[default]", waiting))
	}
	if i >= 0 && !dead && o.Sessions[i].Name != "" {
		parts = append(parts, escape(o.Sessions[i].Name)) // last, as tmux cuts the end
	}
	// The final space keeps a title ending in "#" apart from what tmux adds.
	return " " + strings.Join(parts, " │ ") + " "
}

func accountLabel(s overview.Session) string {
	if s.Account == nil {
		return "account ?"
	}
	n := len(accountColors)
	color := accountColors[((s.Account.Number-1)%n+n)%n]
	return fmt.Sprintf("#[fg=colour%d]%d %s#[default]", color, s.Account.Number, escape(s.Account.Email))
}

// escape keeps text from session content literal: tmux interprets what the bar
// command prints, including #(command).
func escape(s string) string {
	return strings.ReplaceAll(text.Clean(s), "#", "##")
}
