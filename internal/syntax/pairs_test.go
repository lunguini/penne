package syntax

import (
	"slices"
	"testing"
)

func openers(ps []Pair) (out []string) {
	for _, p := range ps {
		out = append(out, p.Open)
	}
	return out
}

func TestPairsForLanguages(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		lang       string
		auto, wrap []string
	}{
		{"go", []string{"{", "[", "(", `"`, "'", "`"}, []string{"{", "[", "(", `"`, "`", "'"}},
		{"rust", []string{"{", "[", "(", `"`}, nil},
		{"json", []string{"{", "[", "(", `"`}, nil},
		{"c", []string{"{", "[", "(", `"`, "'"}, nil},
		{"markdown", []string{"{", "[", "(", "`"}, []string{"{", "[", "(", `"`, "'", "`", "*", "_", "~"}},
		{"plain", []string{"{", "[", "("}, nil},
		{"", []string{"{", "[", "("}, nil},
	} {
		p := PairsFor(c.lang)
		if got := openers(p.Auto); !slices.Equal(got, c.auto) {
			t.Errorf("%q auto-closes %v, want %v", c.lang, got, c.auto)
		}
		for _, w := range c.wrap {
			if !slices.Contains(openers(p.Surround), w) {
				t.Errorf("%q does not wrap a selection in %q: %v", c.lang, w, openers(p.Surround))
			}
		}
	}
	quote := func(lang, open string) Pair {
		for _, p := range PairsFor(lang).Auto {
			if p.Open == open {
				return p
			}
		}
		return Pair{}
	}
	if got := quote("go", `"`); !got.IsQuote() || !slices.Equal(got.NotIn, []string{InString}) {
		t.Errorf("a double quote: %+v", got)
	}
	if got := quote("go", "'"); !slices.Equal(got.NotIn, []string{InString, InComment}) {
		t.Errorf("a single quote is not closed in a string or a comment: %+v", got)
	}
	if quote("go", "(").IsQuote() || len(quote("go", "(").NotIn) != 0 {
		t.Error("a bracket closes anywhere")
	}
}

func TestIndentRules(t *testing.T) {
	t.Parallel()
	opens := func(lang string, lines ...string) bool {
		return !slices.ContainsFunc(lines, func(l string) bool { return !IndentFor(lang).Opens(l) })
	}
	if in := IndentFor("go"); !opens("go", "if x {", "f(", "case x:", "\tdefault:") || in.Opens("x:") || in.Opens("") || !in.Dedent('}') {
		t.Errorf("go: %+v", in)
	}
	if in := IndentFor("python"); !opens("python", "if x:", "f(") || !in.Dedent(')') {
		t.Errorf("python: %+v", in)
	}
	if in := IndentFor("yaml"); !opens("yaml", "a:") || in.Opens("a: {") || in.Dedent('}') {
		t.Errorf("yaml: %+v", in)
	}
	for _, lang := range []string{"", "plain", "markdown"} {
		if in := IndentFor(lang); in.Any() || in.Opens("a {") || in.Dedent('}') {
			t.Errorf("%q keeps the indent of its lines as they are: %+v", lang, in)
		}
	}
	if Closing('{') != '}' || Closing('[') != ']' || Closing('(') != ')' || Closing('<') != 0 {
		t.Error("Closing")
	}
}
