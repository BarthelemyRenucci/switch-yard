// Package transcript reads Claude Code transcripts. It never writes to them.
package transcript

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/BarthelemyRenucci/switch-yard/internal/session"
)

// ErrNotFound means the session has no transcript yet, or no recorded owner.
var ErrNotFound = errors.New("not found")

const chunkSize = 64 << 10

// Owner returns the login a session was opened with. Claude Code does not record
// a later change of login. projects is the directory that holds one directory of
// transcripts per working directory.
func Owner(projects, sessionID string) (session.Identity, error) {
	path, err := find(projects, sessionID)
	if err != nil {
		return session.Identity{}, err
	}
	f, err := os.Open(path)
	if err != nil {
		return session.Identity{}, fmt.Errorf("open transcript: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return session.Identity{}, fmt.Errorf("open transcript: %w", err)
	}
	return lastOwner(f, info.Size())
}

func find(projects, sessionID string) (string, error) {
	if sessionID == "" || filepath.Base(sessionID) != sessionID {
		return "", fmt.Errorf("invalid session ID %q", sessionID)
	}
	dirs, err := os.ReadDir(projects)
	if err != nil {
		return "", fmt.Errorf("list transcripts: %w", err)
	}
	for _, d := range dirs {
		path := filepath.Join(projects, d.Name(), sessionID+".jsonl")
		if _, err := os.Stat(path); err == nil {
			return path, nil
		}
	}
	return "", ErrNotFound
}

// lastOwner scans backwards: transcripts are large, and Claude Code repeats the
// owner as the session goes on.
func lastOwner(r io.ReaderAt, size int64) (session.Identity, error) {
	// Pieces of the line that continues past the current chunk, last piece
	// first. They are joined once, so that a very long line stays cheap.
	var pieces [][]byte
	for end := size; end > 0; {
		start := max(0, end-chunkSize)
		chunk := make([]byte, end-start)
		if _, err := r.ReadAt(chunk, start); err != nil && err != io.EOF {
			return session.Identity{}, fmt.Errorf("read transcript: %w", err)
		}
		for {
			i := bytes.LastIndexByte(chunk, '\n')
			pieces = append(pieces, chunk[i+1:])
			if i < 0 {
				break
			}
			if id, ok := parseOwner(join(pieces)); ok {
				return id, nil
			}
			pieces, chunk = pieces[:0], chunk[:i]
		}
		end = start
	}
	if id, ok := parseOwner(join(pieces)); ok {
		return id, nil
	}
	return session.Identity{}, ErrNotFound
}

func join(reversed [][]byte) []byte {
	if len(reversed) == 1 {
		return reversed[0]
	}
	ordered := slices.Clone(reversed)
	slices.Reverse(ordered)
	return bytes.Join(ordered, nil)
}

func parseOwner(line []byte) (session.Identity, bool) {
	if !bytes.Contains(line, []byte(`session-owner`)) {
		return session.Identity{}, false // skip the cost of decoding large lines
	}
	var e struct {
		Type             string `json:"type"`
		AccountUUID      string `json:"accountUuid"`
		OrganizationUUID string `json:"organizationUuid"`
	}
	if json.Unmarshal(line, &e) != nil || e.Type != "session-owner" || e.AccountUUID == "" {
		return session.Identity{}, false
	}
	return session.Identity{AccountUUID: e.AccountUUID, OrganizationUUID: e.OrganizationUUID}, true
}
