package transcript

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/BarthelemyRenucci/switch-yard/internal/session"
)

// Version must change whenever Scan would read the same transcript differently,
// or when the fields of Facts change: transcripts are then read again.
const Version = 2

// PR is a pull request that a session worked on.
type PR struct {
	URL        string
	Number     int
	Repository string
}

// Facts is what a transcript, or a part of one, says about its session. Empty
// fields are not mentioned in that part.
type Facts struct {
	CWD         string // where the session was opened, even if it moved later
	Branch      string // the last one
	CustomTitle string // given by the user
	AITitle     string
	Owner       session.Identity
	Entrypoint  string
	Prompts     []string // typed by the user, oldest first
	PRs         []PR     // without duplicates
	Started     time.Time
	Active      time.Time // last dated entry
	Unreadable  int       // lines that are not valid entries
}

// Scan reads the complete lines of r. It returns the number of bytes they take:
// a last line without its end is still being written, and is left for later.
func Scan(r io.Reader) (Facts, int64, error) {
	var f Facts
	var consumed int64
	lines := bufio.NewReaderSize(r, chunkSize)
	for {
		line, err := lines.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return f, consumed, nil
		}
		if err != nil {
			return f, consumed, fmt.Errorf("read transcript: %w", err)
		}
		consumed += int64(len(line))
		f.add(bytes.TrimSpace(line))
	}
}

// entry holds the fields used from the lines of a transcript. Those whose type
// may change with the version of Claude Code are decoded separately.
type entry struct {
	Type         string          `json:"type"`
	Timestamp    json.RawMessage `json:"timestamp"`
	CWD          string          `json:"cwd"`
	Branch       string          `json:"gitBranch"`
	Entrypoint   string          `json:"entrypoint"`
	CustomTitle  string          `json:"customTitle"`
	AITitle      string          `json:"aiTitle"`
	Account      string          `json:"accountUuid"`
	Organization string          `json:"organizationUuid"`
	PRURL        string          `json:"prUrl"`
	PRNumber     int             `json:"prNumber"`
	PRRepository string          `json:"prRepository"`
	Sidechain    bool            `json:"isSidechain"`
	Meta         bool            `json:"isMeta"`
	Compact      bool            `json:"isCompactSummary"`
	Origin       json.RawMessage `json:"origin"`
	Message      json.RawMessage `json:"message"`
	Attachment   struct {
		Type        string          `json:"type"`
		CommandMode string          `json:"commandMode"`
		Origin      json.RawMessage `json:"origin"`
		Prompt      json.RawMessage `json:"prompt"`
	} `json:"attachment"`
}

func (f *Facts) add(line []byte) {
	if len(line) == 0 {
		return
	}
	var e entry
	if err := json.Unmarshal(line, &e); err != nil {
		// A field of an unexpected type leaves the others usable.
		var mismatch *json.UnmarshalTypeError
		if !errors.As(err, &mismatch) {
			f.Unreadable++
			return
		}
	}
	var at time.Time
	if json.Unmarshal(e.Timestamp, &at) == nil && !at.IsZero() {
		if f.Started.IsZero() {
			f.Started = at
		}
		f.Active = at
	}
	switch e.Type {
	case "custom-title":
		set(&f.CustomTitle, e.CustomTitle)
	case "ai-title":
		set(&f.AITitle, e.AITitle)
	case "session-owner":
		if e.Account != "" {
			f.Owner = session.Identity{AccountUUID: e.Account, OrganizationUUID: e.Organization}
		}
	case "pr-link":
		f.addPR(PR{URL: e.PRURL, Number: e.PRNumber, Repository: e.PRRepository})
	case "user":
		if e.Sidechain {
			return
		}
		if f.CWD == "" {
			f.CWD = e.CWD
		}
		if e.Branch != "HEAD" { // what Claude Code notes when there is no branch
			set(&f.Branch, e.Branch)
		}
		set(&f.Entrypoint, e.Entrypoint)
		f.addPrompt(e.prompt())
	case "attachment":
		// What the user types while Claude works is recorded only here.
		a := e.Attachment
		if !e.Sidechain && a.Type == "queued_command" && a.CommandMode == "prompt" && origin(a.Origin) == "human" {
			f.addPrompt(typed(a.Prompt))
		}
	}
}

func (f *Facts) addPrompt(p string) {
	if p != "" {
		f.Prompts = append(f.Prompts, p)
	}
}

func set(field *string, value string) {
	if value != "" {
		*field = value
	}
}

func (f *Facts) addPR(pr PR) {
	if pr.URL == "" {
		return
	}
	for _, known := range f.PRs {
		if known.URL == pr.URL {
			return
		}
	}
	f.PRs = append(f.PRs, pr)
}

// prompt returns what the user typed, or "" for the many user entries that
// Claude Code writes itself: tool results, notifications, command output.
func (e entry) prompt() string {
	if e.Meta || e.Compact {
		return ""
	}
	// Older versions of Claude Code did not record the origin.
	if o := origin(e.Origin); o != "" && o != "human" {
		return ""
	}
	var message struct{ Content json.RawMessage }
	if json.Unmarshal(e.Message, &message) != nil {
		return ""
	}
	return typed(message.Content)
}

func origin(raw json.RawMessage) string {
	var o struct{ Kind string }
	_ = json.Unmarshal(raw, &o) // may be absent
	return o.Kind
}

// typed extracts the text of the user from the content of a message.
func typed(raw json.RawMessage) string {
	var content string
	if json.Unmarshal(raw, &content) != nil {
		// With an image or a file, the content is a list of blocks.
		var blocks []struct{ Type, Text string }
		if json.Unmarshal(raw, &blocks) != nil {
			return ""
		}
		var texts []string
		for _, b := range blocks {
			if b.Type == "tool_result" {
				return ""
			}
			if b.Type == "text" {
				texts = append(texts, b.Text)
			}
		}
		content = strings.Join(texts, "\n")
	}
	content = strings.TrimSpace(content)
	if strings.HasPrefix(content, "<command-") {
		// A slash command: the user typed its name and arguments.
		arguments := element(content, "command-args")
		if arguments == "" {
			return ""
		}
		return strings.TrimSpace(element(content, "command-name") + " " + arguments)
	}
	for _, tag := range []string{"<local-command-", "<bash-", "<task-notification", "<system-reminder", "[Request interrupted"} {
		if strings.HasPrefix(content, tag) {
			return ""
		}
	}
	return content
}

func element(s, tag string) string {
	_, s, _ = strings.Cut(s, "<"+tag+">")
	s, _, closed := strings.Cut(s, "</"+tag+">")
	if !closed {
		return ""
	}
	return strings.TrimSpace(s)
}

// Merge adds what a later part of the same transcript says.
func (f *Facts) Merge(later Facts) {
	if f.CWD == "" {
		f.CWD = later.CWD
	}
	set(&f.Branch, later.Branch)
	set(&f.CustomTitle, later.CustomTitle)
	set(&f.AITitle, later.AITitle)
	set(&f.Entrypoint, later.Entrypoint)
	if later.Owner.AccountUUID != "" {
		f.Owner = later.Owner
	}
	f.Prompts = append(f.Prompts, later.Prompts...)
	for _, pr := range later.PRs {
		f.addPR(pr)
	}
	if f.Started.IsZero() {
		f.Started = later.Started
	}
	if !later.Active.IsZero() {
		f.Active = later.Active
	}
	f.Unreadable += later.Unreadable
}

// Title returns the best title: the one from the user, then the one from Claude
// Code, then the start of the first prompt.
func (f Facts) Title() string {
	switch {
	case f.CustomTitle != "":
		return f.CustomTitle
	case f.AITitle != "":
		return f.AITitle
	case len(f.Prompts) > 0:
		first, _, _ := strings.Cut(f.Prompts[0], "\n")
		if r := []rune(first); len(r) > 80 {
			first = string(r[:80]) + "…"
		}
		return first
	}
	return ""
}
