package semdiff

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/diff"
)

// proofs is what is proven of each change between a and b.
func proofs(t *testing.T, lang, a, b string) []Proof {
	t.Helper()
	as, bs := strings.Split(a, "\n"), strings.Split(b, "\n")
	got := Compare(context.Background(), lang, as, bs, diff.Tidy(as, diff.Lines(as, bs)))
	var out []Proof
	for _, c := range got.Changes {
		out = append(out, c.Proof)
	}
	return out
}

const (
	moveA = "func first() int {\n\ta := 1\n\tb := 2\n\treturn a + b\n}\n"
	moveB = "func second() int {\n\tc := 3\n\td := 4\n\treturn c * d\n}\n"
	moveC = "func third() string {\n\treturn \"three\"\n}\n"
)

func TestMechanicalChanges(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, lang, a, b string
		want             []Proof
	}{
		{"formatting", "go", "package a\n\nfunc f() { g( 1,2 ) }\n", "package a\n\nfunc f() { g(1, 2) }\n", []Proof{Formatted}},
		{"a move", "go", "package a\n\n" + moveC + "\n" + moveA + "\n" + moveB, "package a\n\n" + moveA + "\n" + moveB + "\n" + moveC, []Proof{Relocated, Relocated}},
		{"a rename, declaration and use", "go",
			"package a\n\nfunc helper() int { return 1 }\n\nvar x = 1\n\nfunc g() int { return helper() + 2 }\n",
			"package a\n\nfunc assist() int { return 1 }\n\nvar x = 1\n\nfunc g() int { return assist() + 2 }\n", []Proof{Renaming, Renaming}},
	} {
		if got := proofs(t, tt.lang, tt.a, tt.b); !slices.Equal(got, tt.want) {
			t.Errorf("%s: %v, want %v", tt.name, got, tt.want)
		}
	}
}

// What looks mechanical and is not, or cannot be proven, needs judgement.
func TestMechanicalTraps(t *testing.T) {
	t.Parallel()
	const rest = "\nvar x = 1\n\n"
	fn := func(decl, use string) string { return "package a\n\n" + decl + "\n" + rest + use + "\n" }
	run := "\tone := 1\n\ttwo := 2\n\tprintln(one, two)\n"
	mid := "\ta()\n\tb()\n\tc()\n\td()\n\te()\n"
	for _, tt := range []struct{ name, lang, a, b string }{
		{"a value changed", "go", "package a\n\nvar x = 1\n", "package a\n\nvar x = 2\n"},
		{"a build tag", "go", "//go:build linux\n\npackage a\n", "//go:build darwin\n\npackage a\n"},
		{"a nolint", "go", "package a\n\nvar x = f() //nolint:errcheck\n", "package a\n\nvar x = f()\n"},
		{"an ordinary comment", "go", "package a\n\n// one\nvar x = 1\n", "package a\n\n// two\nvar x = 1\n"},
		{"a nolint laid out otherwise", "go", "package a\n\nfunc f() {\n\tg( 1 ) // nolint\n}\n", "package a\n\nfunc f() {\n\tg(1)\n\t// nolint\n}\n"},
		{"no parser", "", "a b\n", "a  b\n"},
		{"does not parse", "go", "package a\n\nfunc f( {\n", "package a\n\nfunc  f( {\n"},
		{"python indentation", "python", "if x:\n    a()\nb()\n", "if x:\n    a()\n    b()\n"},
		{"an exported name", "go", fn("func Helper() int { return 1 }", "func g() int { return Helper() }"), fn("func Assist() int { return 1 }", "func g() int { return Assist() }")},
		{"a test that no longer runs", "go", "package a\n\nfunc TestIt(t int) {}\n", "package a\n\nfunc SkipIt(t int) {}\n"},
		{"init runs by itself", "go", "package a\n\nfunc setup() { println() }\n", "package a\n\nfunc init() { println() }\n"},
		{"a builtin hidden", "go", fn("func helper(a int) int { return a }", "func g() int { return helper(1) }"), fn("func cap(a int) int { return a }", "func g() int { return cap(1) }")},
		{"a name a directive has", "go", "package a\n\n//go:linkname helper b.helper\n\nfunc helper() int { return 1 }\n", "package a\n\n//go:linkname helper b.helper\n\nfunc assist() int { return 1 }\n"},
		{"statements in another order", "go", "package a\n\nfunc f() {\n" + run + mid + "}\n", "package a\n\nfunc f() {\n" + mid + run + "}\n"},
		{"a script's order", "python", "def a():\n    x = 1\n    return x\n\nprint(1)\nprint(2)\nprint(3)\nprint(4)\nprint(5)\n", "print(1)\nprint(2)\nprint(3)\nprint(4)\nprint(5)\n\ndef a():\n    x = 1\n    return x\n"},
	} {
		for i, p := range proofs(t, tt.lang, tt.a, tt.b) {
			if p != Unproven {
				t.Errorf("%s: change %d proven (%v)", tt.name, i, p)
			}
		}
	}
	// A move with one more line changed beside it, or edited on the way.
	from := "package a\n\n" + moveC + "\n" + moveA + "\n" + moveB
	for name, to := range map[string]string{
		"a line beside a move":     "package a\n\n" + moveA + "\n" + moveB + "\nvar extra = 1\n\n" + moveC,
		"a comment beside a move":  "package a\n\n" + moveA + "\n" + moveB + "\n//go:generate x\n\n" + moveC,
		"a move edited on the way": "package a\n\n" + moveA + "\n" + moveB + "\n" + strings.Replace(moveC, "three", "drei", 1),
		"a move under a directive": "package a\n\n" + moveA + "\n" + moveB + "\n//go:noinline\n" + moveC,
		"a move and a copy left":   "package a\n\n" + moveA + "\n" + moveB + "\n" + moveC + "\n" + strings.Replace(moveC, "third", "fourth", 1),
	} {
		got := proofs(t, "go", from, to)
		if len(got) < 2 || !slices.Contains(got, Unproven) {
			t.Errorf("%s: %v, want its change unproven", name, got)
		}
	}
}

// A Go declaration takes its doc comment along: both moved, unchanged, is a
// move; anything else that happens to the comment is not.
func TestDocumentedMoves(t *testing.T) {
	t.Parallel()
	file := func(parts ...string) string { return "package a\n\n" + strings.Join(parts, "\n") }
	const (
		doc    = "// third says three.\n//\n// It takes nothing.\n"
		method = "// Third says three.\nfunc (t T) Third() string {\n\treturn \"three\"\n}\n"
	)
	for name, move := range map[string]string{"a function": doc + moveC, "a method": method, "a block comment": "/* third says\nthree. */\n" + moveC} {
		if got := proofs(t, "go", file(move, moveA, moveB), file(moveA, moveB, move)); !slices.Equal(got, []Proof{Relocated, Relocated}) {
			t.Errorf("%s: %v", name, got)
		}
	}
	stay := "// second multiplies.\n" + moveB
	if got := proofs(t, "go", file(doc+moveC, moveA, stay), file(moveA, doc+moveC, stay)); len(got) != 2 || slices.Contains(got, Unproven) {
		t.Errorf("above another documented function: %v", got)
	}

	for name, sides := range map[string][2]string{
		"go directive":      {file("//go:noinline\n"+moveC, moveA, moveB), file(moveA, moveB, "//go:noinline\n"+moveC)},
		"directive in doc":  {file(doc+"//go:noinline\n"+moveC, moveA, moveB), file(moveA, moveB, doc+"//go:noinline\n"+moveC)},
		"export":            {file("//export third\n"+moveC, moveA, moveB), file(moveA, moveB, "//export third\n"+moveC)},
		"nolint":            {file("//nolint\n"+moveC, moveA, moveB), file(moveA, moveB, "//nolint\n"+moveC)},
		"line":              {file("//line x.go:1\n"+moveC, moveA, moveB), file(moveA, moveB, "//line x.go:1\n"+moveC)},
		"a tool's own":      {file("//sys third()\n"+moveC, moveA, moveB), file(moveA, moveB, "//sys third()\n"+moveC)},
		"cgo":               {file("// int x;\nimport \"C\"\n", doc+moveC, moveA, moveB), file("// int x;\nimport \"C\"\n", moveA, moveB, doc+moveC)},
		"detached":          {file(doc+"\n"+moveC, moveA, moveB), file(moveA, moveB, doc+"\n"+moveC)},
		"detached there":    {file(doc+moveC, moveA, moveB), file(moveA, moveB, doc+"\n"+moveC)},
		"attached there":    {file(doc+"\n"+moveC, moveA, moveB), file(moveA, moveB, doc+moveC)},
		"changed":           {file(doc+moveC, moveA, moveB), file(moveA, moveB, strings.Replace(doc, "nothing", "all", 1)+moveC)},
		"spaced otherwise":  {file(doc+moveC, moveA, moveB), file(moveA, moveB, strings.Replace(doc, "says three", "says  three", 1)+moveC)},
		"left behind":       {file(doc+moveC, moveA, moveB), file(doc+moveA, moveB, moveC)},
		"dropped":           {file(doc+moveC, moveA, moveB), file(moveA, moveB, moveC)},
		"new there":         {file(moveC, moveA, moveB), file(moveA, moveB, doc+moveC)},
		"under another":     {file(doc+moveC, moveA, moveB), file(moveA, moveB, "// More.\n"+doc+moveC)},
		"from under one":    {file("// Section.\n", doc+moveC, moveA, moveB), file("// Section.\n", moveA, moveB, doc+moveC)},
		"to under one":      {file(doc+moveC, moveA, "// Section.\n", moveB), file(moveA, "// Section.\n", doc+moveC, moveB)},
		"edited on the way": {file(doc+moveC, moveA, moveB), file(moveA, moveB, doc+strings.Replace(moveC, "three", "drei", 1))},
		"after other code":  {file("var v = 1 // third says three.\n"+moveC, moveA, moveB), file(moveA, moveB, "var v = 1 // third says three.\n"+moveC)},
		"init":              {file("// one\nfunc init() {\n\tprintln(1)\n}\n", moveA, moveB, "func init() {\n\tprintln(2)\n}\n"), file("func init() {\n\tprintln(2)\n}\n", "// one\nfunc init() {\n\tprintln(1)\n}\n", moveA, moveB)},
	} {
		if got := proofs(t, "go", sides[0], sides[1]); len(got) == 0 || !slices.Contains(got, Unproven) {
			t.Errorf("%s: %v, want a change unproven", name, got)
		}
	}
}

// A hunk with a rename and an edit is not a rename, though the rename is one.
func TestRenameWithAnEditIsUnproven(t *testing.T) {
	t.Parallel()
	src := func(name, n string) string {
		return "package a\n\nfunc " + name + "() int { return 1 }\n\nvar x = 1\n\nfunc g() int { return " + name + "() + " + n + " }\n"
	}
	if got := proofs(t, "go", src("helper", "2"), src("assist", "3")); !slices.Equal(got, []Proof{Renaming, Unproven}) {
		t.Fatalf("%v", got)
	}
}

// Blank lines a move leaves may not close the gap under a comment that
// means something.
func TestMoveFromUnderACommentIsUnproven(t *testing.T) {
	t.Parallel()
	a := "package a\n\n//go:noinline\n\n" + moveC + "\n" + moveA + "\n" + moveB
	b := "package a\n\n//go:noinline\n" + moveA + "\n" + moveB + "\n" + moveC
	if got := proofs(t, "go", a, b); len(got) == 0 || got[0] != Unproven {
		t.Fatalf("%v", got)
	}
}
