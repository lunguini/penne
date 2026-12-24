package symbols

import (
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/buffer"
)

// at is where the "|" of marked is, and the text without it.
func caretIn(t *testing.T, marked string) (string, buffer.Pos) {
	t.Helper()
	i := strings.IndexByte(marked, '|')
	if i < 0 {
		t.Fatal("no caret")
	}
	before := marked[:i]
	return before + marked[i+1:], buffer.Pos{Line: strings.Count(before, "\n"), Col: i - strings.LastIndexByte(before, '\n') - 1}
}

func texts(source string, spans []Span) []string {
	out := []string{}
	t := buffer.FromString(source)
	for _, s := range spans {
		out = append(out, t.Slice(s.From, s.To))
	}
	return out
}

func TestExpressionsAt(t *testing.T) {
	const goBody = "package p\n\nfunc f(it T) int {\n\t%\n}\n"
	for _, c := range []struct {
		lang, source string
		want         []string
	}{
		{"go", strings.Replace(goBody, "%", "sum += it.Pr|ice * it.Count", 1), []string{"it.Price", "it.Price * it.Count"}},
		{"go", strings.Replace(goBody, "%", "return g(it.To|tal(2), 3)", 1), []string{"it.Total(2)", "g(it.Total(2), 3)"}},
		{"go", strings.Replace(goBody, "%", "x := it.Total(2)|", 1), []string{"it.Total(2)"}},
		{"go", strings.Replace(goBody, "%", "it.Pr|ice = 3", 1), nil},
		{"go", strings.Replace(goBody, "%", "x := []T{{A: |1}}", 1), []string{"1", "[]T{{A: 1}}"}},
		{"go", strings.Replace(goBody, "%", "s|um := 3", 1), nil},
		{"typescript", "function f(a) {\n  return a.b(1) + a.|c;\n}\n", []string{"a.c", "a.b(1) + a.c"}},
		{"python", "def f(a):\n    return a.b(1) + a.|c\n", []string{"a.c", "a.b(1) + a.c"}},
		{"rust", "fn f(a: T) -> i32 {\n    a.b(1) + a.|c\n}\n", []string{"a.c", "a.b(1) + a.c"}},
	} {
		source, at := caretIn(t, c.source)
		if got := texts(source, ExpressionsAt(c.lang, source, at)); !slices.Equal(got, c.want) {
			t.Errorf("%s %q: %q, want %q", c.lang, c.source, got, c.want)
		}
	}
}

func TestStatementsAt(t *testing.T) {
	source, at := caretIn(t, "package p\n\nfunc f(n int) {\n\tif n > 0 {\n\t|\tprint(n)\n\t}\n}\n")
	if got := texts(source, StatementsAt("go", source, at)); !slices.Equal(got, []string{"print(n)", "if n > 0 {\n\t\tprint(n)\n\t}"}) {
		t.Fatalf("%q", got)
	}
	source, at = caretIn(t, "package p\n\nvar x| = 1\n")
	if got := StatementsAt("go", source, at); len(got) != 0 {
		t.Fatalf("outside a function: %q", texts(source, got))
	}
}

func TestSoleDeclaration(t *testing.T) {
	for _, c := range []struct{ lang, source, want string }{
		{"go", "package p\n\nfunc f() {\n\t|x := g(\n\t\t1)\n\t_ = x\n}\n", "\tx := g(\n\t\t1)\n"},
		{"go", "package p\n\nfunc f() {\n\tvar |x int = 1\n\t_ = x\n}\n", "\tvar x int = 1\n"},
		{"go", "package p\n\nfunc f() {\n\t|x, y := 1, 2\n}\n", ""},
		{"go", "package p\n\nfunc f() {\n\tvar |x, y = 1, 2\n}\n", ""},
		{"go", "package p\n\nfunc f() {\n\tif |x := 1; x > 0 {\n\t}\n}\n", ""},
		{"go", "package p\n\nfunc f(|x int) {}\n", ""},
		{"typescript", "function f() {\n  const |x = 1;\n  g(x);\n}\n", "  const x = 1;\n"},
	} {
		source, at := caretIn(t, c.source)
		got := ""
		if span, ok := SoleDeclaration(c.lang, source, at); ok {
			got = texts(source, []Span{span})[0]
		}
		if got != c.want {
			t.Errorf("%q: %q, want %q", c.source, got, c.want)
		}
	}
}
