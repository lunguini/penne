package symbols

import (
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/syntax"
)

func TestLiteralAt(t *testing.T) {
	t.Parallel()
	const src = "package p\n\n// a comment\nvar s = \"text\"\nvar r = `raw\nmore`\nvar x = 1\n"
	for _, c := range []struct {
		name string
		pos  buffer.Pos
		want string
	}{
		{"in a comment", buffer.Pos{Line: 2, Col: 6}, LiteralComment},
		{"at the end of a comment", buffer.Pos{Line: 2, Col: 12}, LiteralComment},
		{"in a string", buffer.Pos{Line: 3, Col: 12}, LiteralString},
		{"in a raw string on its second line", buffer.Pos{Line: 5, Col: 2}, LiteralString},
		{"in code", buffer.Pos{Line: 6, Col: 9}, ""},
		{"before a string", buffer.Pos{Line: 3, Col: 8}, ""},
	} {
		if got := LiteralAt("go", src, c.pos); got != c.want {
			t.Errorf("%s: LiteralAt = %q, want %q", c.name, got, c.want)
		}
	}
	if got := LiteralAt("plain", "// x", buffer.Pos{Col: 3}); got != "" {
		t.Errorf("plain text: LiteralAt = %q, want code", got)
	}
}

func TestOpenerOf(t *testing.T) {
	t.Parallel()
	const goSrc = "package p\n\nfunc f() {\n\tif x {\n\t\ts := \"{\"\n\t}\n}\n"
	for _, c := range []struct {
		name, lang, src string
		closer, want    buffer.Pos
	}{
		{"an inner brace", "go", goSrc, buffer.Pos{Line: 5, Col: 1}, buffer.Pos{Line: 3, Col: 6}},
		{"the outer brace past a string's", "go", goSrc, buffer.Pos{Line: 6, Col: 0}, buffer.Pos{Line: 2, Col: 9}},
		{"no grammar: counted back", "plain", "a (b\n  c)", buffer.Pos{Line: 1, Col: 3}, buffer.Pos{Line: 0, Col: 2}},
	} {
		got, ok := OpenerOf(c.lang, c.src, c.closer)
		if !ok || got != c.want {
			t.Errorf("%s: OpenerOf = %v, %v; want %v", c.name, got, ok, c.want)
		}
	}
	if _, ok := OpenerOf("go", "package p\n}\n", buffer.Pos{Line: 1}); ok {
		t.Error("a closer nothing opens has an opener")
	}
}

// TestLiteralOnLineAgreesWithTheParse holds the line-bound answer
// (syntax.LiteralOnLine, what Enter and typing a bracket ask for) to the
// syntax tree's: wherever the line can say, it says what the parse does, at
// every caret of every line.
func TestLiteralOnLineAgreesWithTheParse(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ lang, src string }{
		{"go", "package p\n\nimport \"fmt\"\n\n// A doc comment, \"quoted\".\nfunc f(x int) (string, error) { // trailing\n\ts := \"a // not a comment\"\n\tr := '\"'\n\tq := '/'\n\tt := \"esc \\\" // still\"\n\tif x > 1 { // open\n\t\treturn fmt.Sprint(s, r, q, t), nil\n\t}\n\treturn `raw // text`, nil //nospace\n}\n"},
		{"python", "import os\n\n# a comment\ndef f(x):  # trailing\n    s = 'a # not'\n    t = \"it's\"\n    if x:  # open\n        return s + t\n    return os.sep\n"},
		{"c", "#include <stdio.h>\n\n// a comment\nint main(void) { // trailing\n\tchar c = '\"';\n\tchar *s = \"a // b\";\n\tif (c) { // open\n\t\treturn 0;\n\t}\n\treturn 1;\n}\n"},
		{"java", "class A {\n\t// a comment\n\tvoid f() { // trailing\n\t\tString s = \"a // b\";\n\t\tchar c = '\\'';\n\t\tif (s != null) { // open\n\t\t}\n\t}\n}\n"},
		{"javascript", "// a comment\nfunction f(x) { // trailing\n\tconst s = \"a // b\";\n\tconst t = 'it\\'s';\n\tif (x) { // open\n\t\treturn s + t;\n\t}\n}\n"},
	} {
		lines := strings.Split(c.src, "\n")
		decided := 0
		for ln, line := range lines {
			for col := 1; col <= len(line); col++ {
				kind, ok := syntax.LiteralOnLine(c.lang, lines[:ln], line, col)
				if !ok {
					continue
				}
				decided++
				if want := LiteralAt(c.lang, c.src, buffer.Pos{Line: ln, Col: col}); kind != want {
					t.Errorf("%s line %d col %d (%q|%q): line says %q, the parse %q", c.lang, ln+1, col, line[:col], line[col:], kind, want)
				}
			}
		}
		if decided < len(c.src)/2 {
			t.Errorf("%s: the line decided only %d carets of %d bytes", c.lang, decided, len(c.src))
		}
	}
}
