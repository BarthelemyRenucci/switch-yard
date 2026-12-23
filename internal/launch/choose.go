package launch

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/BarthelemyRenucci/switch-yard/internal/account"
)

// ErrCancelled means the user left the prompt without choosing.
var ErrCancelled = errors.New("cancelled")

// Choose asks which account to use for the project in dir, and whether to
// remember it.
func Choose(ctx context.Context, in io.Reader, out io.Writer, accounts account.List, dir string) (a account.Account, remember bool, err error) {
	lines := readLines(in)
	fmt.Fprintf(out, "Which account for %q?\n", dir)
	for _, a := range accounts {
		fmt.Fprintf(out, "  %d  %s\n", a.Number, a.Email)
	}
	for {
		fmt.Fprint(out, "Account number: ")
		answer, err := next(ctx, lines)
		if err != nil {
			return a, false, err
		}
		n, err := strconv.Atoi(answer)
		found := false
		for _, candidate := range accounts {
			if err == nil && candidate.Number == n {
				a, found = candidate, true
			}
		}
		if found {
			break
		}
	}
	fmt.Fprint(out, "Always use it here? [Y/n] ")
	answer, err := next(ctx, lines)
	if err != nil {
		return a, false, err
	}
	answer = strings.ToLower(answer)
	return a, answer == "" || answer == "y" || answer == "yes", nil
}

// readLines reads in the background, so that an interrupt ends the prompt.
func readLines(in io.Reader) <-chan string {
	lines := make(chan string)
	go func() {
		defer close(lines)
		for scanner := bufio.NewScanner(in); scanner.Scan(); {
			lines <- strings.TrimSpace(scanner.Text())
		}
	}()
	return lines
}

func next(ctx context.Context, lines <-chan string) (string, error) {
	select {
	case line, ok := <-lines:
		if !ok {
			return "", ErrCancelled
		}
		return line, nil
	case <-ctx.Done():
		return "", ErrCancelled
	}
}
