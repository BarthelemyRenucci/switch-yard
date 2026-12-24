package text

import (
	"slices"
	"testing"
)

func TestSpans(t *testing.T) {
	for in, want := range map[string][]Span{
		"":                       nil,
		"plain":                  {{"plain", false, false}},
		"a **b c** d":            {{"a ", false, false}, {"b c", true, false}, {" d", false, false}},
		"`x.go` and `y`":         {{"x.go", false, true}, {" and ", false, false}, {"y", false, true}},
		"**the `x` file**":       {{"the ", true, false}, {"x", true, true}, {" file", true, false}},
		"`a ** b` c ** d":        {{"a ** b", false, true}, {" c ** d", false, false}},
		"**a `**` b**":           {{"a ", true, false}, {"**", true, true}, {" b", true, false}},
		"2 ** 3, `open":          {{"2 ** 3, `open", false, false}},
		"**** and ``":            {{"**** and ``", false, false}},
		"**é** `日本` *one* _two_": {{"é", true, false}, {" ", false, false}, {"日本", false, true}, {" *one* _two_", false, false}},
	} {
		if got := Spans(in); !slices.Equal(got, want) {
			t.Errorf("%q: got %+v, want %+v", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"**** then **bold** and ``` `y`": "**** then bold and ``` y",
		"(**a**), **b**: **c**.":         "(a), b: c.",
		"l'**index** «**é**»":            "l'index «é»",
		"**r**s et **b** x":              "**r**s et b x",
		"**10**€, **b** x":               "10€, b x",
		"**Fix**`a`":                     "Fixa",
		"**`a.go`** x":                   "a.go x",
	} {
		if got := Plain(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
	for _, in := range []string{"Changed src/**/*.go and docs/**/*.md", "**/*.go and **/*.md", "2 ** 3 and 4 ** 5",
		"f(**kwargs) calls g(**kwargs)", "a**b and c**d", "**open", "***x***",
		"**a/** b", "**a**/b", "**a***"} {
		if got := Plain(in); got != in {
			t.Errorf("ordinary stars: got %q, want %q", got, in)
		}
	}
	if got := Plain("a ** b **c** d"); got != "a ** b c d" {
		t.Errorf("got %q", got)
	}
	if got := Plain("**Fixed** `a.go`, 2 ** 3"); got != "Fixed a.go, 2 ** 3" {
		t.Errorf("got %q", got)
	}
}
