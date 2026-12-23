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

// Choice is the answer of the user.
type Choice struct {
	Account  account.Account
	Remember bool
}

// Choose asks which account to use in dir and, with offerToRemember, whether to
// use it there from now on.
func Choose(ctx context.Context, in io.Reader, out io.Writer, accounts account.List, dir string, offerToRemember bool) (c Choice, err error) {
	lines := readLines(in)
	fmt.Fprintf(out, "Which account for %q? (C-c cancels)\n", dir)
	for _, a := range accounts {
		fmt.Fprintf(out, "  %d  %s\n", a.Number, a.Email)
	}
	for {
		fmt.Fprint(out, "Account number: ")
		answer, err := next(ctx, lines)
		if err != nil {
			return Choice{}, err
		}
		n, err := strconv.Atoi(answer)
		found := false
		for _, candidate := range accounts {
			if err == nil && candidate.Number == n {
				c.Account, found = candidate, true
			}
		}
		if found {
			break
		}
	}
	if !offerToRemember {
		return c, nil
	}
	fmt.Fprint(out, "Always use it here? [Y/n] ")
	answer, err := next(ctx, lines)
	if err != nil {
		return Choice{}, err
	}
	answer = strings.ToLower(answer)
	c.Remember = answer == "" || answer == "y" || answer == "yes"
	return c, nil
}

// Confirm reads a yes or a no, which is the default.
func Confirm(ctx context.Context, in io.Reader) (bool, error) {
	answer, err := next(ctx, readLines(in))
	answer = strings.ToLower(answer)
	return answer == "y" || answer == "yes", err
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
