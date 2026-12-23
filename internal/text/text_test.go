package text

import "testing"

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"plain é 日本":                   "plain é 日本",
		"a\x1b[31m\nb\x07\u009b":       "a [31m b  ",
		"ab\u202ecd\u200b":             "abcd",
		"\u26a0\ufe0f x":               "\u26a0 x",
		"\U0001F469\u200d\U0001F4BB x": "\U0001F469\u200d\U0001F4BB x",
	} {
		if got := Clean(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}
