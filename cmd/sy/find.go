package main

import (
	"context"
	"fmt"
	"io"
	"strconv"

	"github.com/charmbracelet/x/ansi"

	"github.com/BarthelemyRenucci/switch-yard/internal/account"
	"github.com/BarthelemyRenucci/switch-yard/internal/index"
	"github.com/BarthelemyRenucci/switch-yard/internal/layout"
	"github.com/BarthelemyRenucci/switch-yard/internal/store"
	"github.com/BarthelemyRenucci/switch-yard/internal/text"
)

const findLimit = 50

func updateIndex(ctx context.Context, files layout.Layout, stdout io.Writer) error {
	s, err := store.Open(ctx, files.Index())
	if err != nil {
		return err
	}
	defer s.Close()
	result, err := index.Update(ctx, s, files.Projects())
	fmt.Fprintf(stdout, "%d transcripts, %d updated\n", result.Total, result.Updated)
	if result.Lines > 0 {
		fmt.Fprintf(stdout, "%d lines could not be read\n", result.Lines)
	}
	return err
}

// find prints the past sessions that match, after updating the index.
func find(ctx context.Context, files layout.Layout, query string, stdout, stderr io.Writer) error {
	s, err := store.Open(ctx, files.Index())
	if err != nil {
		return err
	}
	defer s.Close()
	if _, err := index.Update(ctx, s, files.Projects()); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		fmt.Fprintln(stderr, "sy: warning:", printable(err)) // search what could be read
	}
	accounts, err := account.Load(files.SwapAccounts())
	if err != nil {
		fmt.Fprintln(stderr, "sy: warning:", printable(err))
	}
	found, err := s.Find(ctx, store.Query{Words: query, Limit: findLimit + 1})
	if err != nil {
		return err
	}
	if len(found) == 0 {
		fmt.Fprintln(stdout, "no session found")
		return nil
	}
	more := len(found) > findLimit
	for _, v := range found[:min(len(found), findLimit)] {
		number := "?"
		if a, ok := accounts.Find(v.Facts.Owner); ok {
			number = strconv.Itoa(a.Number)
		}
		day := "unknown   "
		if !v.Facts.Active.IsZero() {
			day = v.Facts.Active.Local().Format("2006-01-02")
		}
		fmt.Fprintf(stdout, "%s  %2s  %s  %s  %s\n", day, number, text.Clean(v.ID), cell(v.Repo, 20), text.Clean(v.Facts.Title()))
		if v.Summary != "" {
			fmt.Fprintf(stdout, "                %s\n", text.Plain(text.Clean(v.Summary)))
		}
	}
	if more {
		fmt.Fprintf(stdout, "more than %d sessions, add words to narrow the search\n", findLimit)
	}
	return nil
}

// cell cuts or pads text to a column of the given width.
func cell(s string, width int) string {
	s = ansi.Truncate(text.Clean(s), width, "…")
	return fmt.Sprintf("%s%*s", s, width-ansi.StringWidth(s), "")
}
