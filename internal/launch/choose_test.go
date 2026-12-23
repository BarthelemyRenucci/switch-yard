package launch

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/BarthelemyRenucci/switch-yard/internal/account"
)

func TestChoose(t *testing.T) {
	accounts := account.List{{Number: 1, Email: "a@example.com"}, {Number: 3, Email: "c@example.com"}}
	tests := map[string]struct {
		input    string
		number   int
		remember bool
		err      error
	}{
		"default remembers": {"3\n\n", 3, true, nil},
		"decline":           {"1\nn\n", 1, false, nil},
		"unclear is no":     {"1\nwhat\n", 1, false, nil},
		"asks again":        {"x\n2\n\n 3 \nYes\n", 3, true, nil},
		"end of input":      {"", 0, false, ErrCancelled},
		"end after number":  {"1\n", 0, false, ErrCancelled},
	}
	for name, tt := range tests {
		var out strings.Builder
		c, err := Choose(context.Background(), strings.NewReader(tt.input), &out, accounts, "/work", true)
		if c.Account.Number != tt.number || c.Remember != tt.remember || !errors.Is(err, tt.err) {
			t.Errorf("%s: got %+v, %v", name, c, err)
		}
		if !strings.Contains(out.String(), "/work") || !strings.Contains(out.String(), "3  c@example.com") {
			t.Errorf("%s: incomplete question:\n%s", name, out.String())
		}
	}
}

func TestChooseWithoutRemembering(t *testing.T) {
	var out strings.Builder
	c, err := Choose(context.Background(), strings.NewReader("1\n"), &out, account.List{{Number: 1}}, "/work", false)
	if err != nil || c.Account.Number != 1 || c.Remember || strings.Contains(out.String(), "Always") {
		t.Errorf("got %+v, %v:\n%s", c, err, out.String())
	}
}

func TestChooseStopsOnInterrupt(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	in, w := io.Pipe() // never delivers a line
	defer w.Close()
	if _, err := Choose(ctx, in, io.Discard, nil, "/", true); !errors.Is(err, ErrCancelled) {
		t.Errorf("got %v", err)
	}
}
