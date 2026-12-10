package syntax

import "testing"

func TestLiteralOnLine(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		lang    string
		earlier []string
		line    string
		col     int
		kind    string
		ok      bool
	}{
		{"code", "go", nil, "x := f(a)", 6, "", true},
		{"after a comment mark", "go", nil, "x := 1 // note", 11, InComment, true},
		{"between the marks", "go", nil, "x := 1 // note", 8, InComment, true},
		{"before the comment", "go", nil, "x := 1 // note", 7, "", true},
		{"inside a string", "go", nil, `s := "a // b"`, 9, InString, true},
		{"after a string", "go", nil, `s := "a // b" + x`, 14, "", true},
		{"at its closing quote", "go", nil, `s := "ab"`, 9, InString, true},
		{"an escaped quote", "go", nil, `s := "a\"b"`, 8, InString, true},
		{"a rune holding a quote", "go", nil, `r := '"' + x`, 10, "", true},
		{"a comment mark in a rune", "go", nil, `r := '/'`, 8, InString, true},
		{"a raw string on its line", "go", nil, "t := `a // b` + x", 12, InString, true},
		{"a raw string closed", "go", nil, "t := `a` + x", 10, "", true},
		{"a raw string left open", "go", nil, "t := `a", 8, "", false},
		{"an odd backtick before", "go", []string{"x := `"}, "y", 1, "", false},
		{"a block comment before", "go", []string{"/* a"}, "b", 1, "", false},
		{"a block comment on the line", "go", nil, "x /* a */ + y", 12, "", false},
		{"a string left open", "go", nil, `s := "abc`, 8, "", false},
		{"a line continued", "c", []string{`#define A \`}, "b", 1, "", false},
		{"python comment", "python", nil, "x = 1  # note", 12, InComment, true},
		{"python string", "python", nil, "x = 'a # b'", 8, InString, true},
		{"python docstring before", "python", []string{`"""`}, "b", 1, "", false},
		{"python docstring on the line", "python", nil, `x = """a"""`, 9, "", false},
		{"c char", "c", nil, `c = '"';`, 8, "", true},
		{"a preprocessor line", "c", nil, "#include <stdio.h>", 12, "", false},
		{"c++ digit separator", "cpp", nil, "int n = 1'000;", 12, "", false},
		{"javascript comment", "javascript", nil, "f(x) // note", 10, InComment, true},
		{"javascript template", "javascript", nil, "f(`a`)", 4, "", false},
		{"javascript slash", "typescript", nil, "a / b", 5, "", false},
		{"rust has strings over lines", "rust", nil, "x := 1", 3, "", false},
		{"unknown language", "klingon", nil, "x := 1", 3, "", false},
		{"the line's start", "go", nil, "// x", 0, "", false},
		{"beyond the line", "go", nil, "x := 1", 40, "", true},
	} {
		kind, ok := LiteralOnLine(c.lang, c.earlier, c.line, c.col)
		if kind != c.kind || ok != c.ok {
			t.Errorf("%s: LiteralOnLine(%q, %q, %d) = %q, %v; want %q, %v", c.name, c.lang, c.line, c.col, kind, ok, c.kind, c.ok)
		}
	}
}
