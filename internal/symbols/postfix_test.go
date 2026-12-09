package symbols

import (
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/buffer"
)

// The expression a postfix template wraps is the syntax tree's, not the
// text's: a call with its arguments, a selector, an index; never past the
// statement it is in. "|" marks where the template's dot was.
func TestPostfixExpression(t *testing.T) {
	t.Parallel()
	cases := []struct {
		lang, source, want string
	}{
		{"go", "package p\n\nfunc f() {\n\terr|\n}\n", "err"},
		{"go", "package p\n\nfunc f() {\n\tos.Remove(p)|\n}\n", "os.Remove(p)"},
		{"go", "package p\n\nfunc f() {\n\tx := a.b[i]|\n}\n", "a.b[i]"},
		{"go", "package p\n\nfunc f() {\n\treturn n > 0|\n}\n", "n > 0"},
		{"go", "package p\n\nfunc f() {\n\tg(a, b)|\n}\n", "g(a, b)"},
		{"typescript", "function f() {\n  items.filter(x => x.ok)|\n}\n", "items.filter(x => x.ok)"},
		{"javascript", "const a = 1;\nuser.name|\n", "user.name"},
		{"python", "def f():\n    self.items|\n", "self.items"},
		{"python", "def f():\n    len(xs) > 2|\n", "len(xs) > 2"},
		{"rust", "fn f() {\n    v.iter().count()|\n}\n", "v.iter().count()"},
	}
	for _, c := range cases {
		at := strings.Index(c.source, "|")
		source := c.source[:at] + c.source[at+1:]
		line := strings.Count(c.source[:at], "\n")
		col := at - strings.LastIndex(c.source[:at], "\n") - 1
		span, ok := PostfixExpression(c.lang, source, buffer.Pos{Line: line, Col: col})
		if !ok {
			t.Errorf("%s %q: no expression", c.lang, c.want)
			continue
		}
		if got := buffer.FromString(source).Slice(span.From, span.To); got != c.want {
			t.Errorf("%s: expression %q, want %q", c.lang, got, c.want)
		}
	}
}

func TestPostfixExpressionNone(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		lang, source string
		at           buffer.Pos
	}{
		{"go", "package p\n", buffer.Pos{Line: 0, Col: 0}},                       // the line's start
		{"plain", "x", buffer.Pos{Line: 0, Col: 1}},                              // no grammar
		{"go", "package p\n", buffer.Pos{Line: 5, Col: 1}},                       // past the text
		{"go", "package p\n\n{\n", buffer.Pos{Line: 2, Col: 1}},                  // a brace alone
		{"go", "package p\n\n// see err\n", buffer.Pos{Line: 2, Col: 10}},        // a comment
		{"go", "package p\n\nvar s = \"a err\"\n", buffer.Pos{Line: 2, Col: 14}}, // a string
		{"python", "x = 'a b'\n", buffer.Pos{Line: 0, Col: 7}},
	} {
		if span, ok := PostfixExpression(c.lang, c.source, c.at); ok {
			t.Errorf("%s %q at %v: %v", c.lang, c.source, c.at, span)
		}
	}
}

func TestInCode(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		lang, source string
		at           buffer.Pos
		want         bool
	}{
		{"go", "package p\n\nfunc f() {\n\tfori\n}\n", buffer.Pos{Line: 3, Col: 5}, true},
		{"go", "package p\n\n// fori\n", buffer.Pos{Line: 2, Col: 7}, false},
		{"go", "package p\n\nvar s = \"fori\"\n", buffer.Pos{Line: 2, Col: 13}, false},
		{"go", "package p\n\nvar s = `a\nfori`\n", buffer.Pos{Line: 3, Col: 4}, false},
		{"python", "# main\n", buffer.Pos{Line: 0, Col: 6}, false},
		{"python", "def f():\n    main\n", buffer.Pos{Line: 1, Col: 8}, true},
		{"typescript", "const a = `log ${x}`;\n", buffer.Pos{Line: 0, Col: 14}, false},
		{"plain", "anything", buffer.Pos{Line: 0, Col: 3}, true},
	} {
		if got := InCode(c.lang, c.source, c.at); got != c.want {
			t.Errorf("%s %q at %v: InCode = %v", c.lang, c.source, c.at, got)
		}
	}
}
