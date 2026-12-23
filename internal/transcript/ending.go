package transcript

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
)

// Work is what Claude did in a session. It is not in Facts: only summaries need
// it, and decoding the answers of Claude takes most of the time.
type Work struct {
	LastAnswer string
	Files      []string // base names of the files it changed, without duplicates
}

// ReadWork reads a whole transcript.
func ReadWork(r io.Reader) (Work, error) {
	var w Work
	lines := bufio.NewReaderSize(r, chunkSize)
	for {
		line, err := lines.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return w, nil
		}
		if err != nil {
			return w, fmt.Errorf("read transcript: %w", err)
		}
		w.add(line)
	}
}

func (w *Work) add(line []byte) {
	var e struct {
		Type      string `json:"type"`
		Sidechain bool   `json:"isSidechain"`
		Message   struct {
			Content []struct {
				Type  string `json:"type"`
				Text  string `json:"text"`
				Name  string `json:"name"`
				Input struct {
					File string `json:"file_path"`
				} `json:"input"`
			} `json:"content"`
		} `json:"message"`
	}
	// What cannot be decoded is left out: a summary does not need everything.
	if json.Unmarshal(line, &e) != nil || e.Type != "assistant" {
		return
	}
	for _, c := range e.Message.Content {
		switch {
		case c.Type == "text" && c.Text != "" && !e.Sidechain:
			w.LastAnswer = c.Text
		case c.Type == "tool_use" && (c.Name == "Edit" || c.Name == "Write") && c.Input.File != "":
			if name := filepath.Base(c.Input.File); !slices.Contains(w.Files, name) {
				w.Files = append(w.Files, name)
			}
		}
	}
}
