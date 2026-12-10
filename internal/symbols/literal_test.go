package symbols

import (
	"testing"

	"github.com/lunguini/penne/internal/buffer"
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
