package syntax

import (
	"os"
	"strings"
	"testing"
)

// kindAt is the kind of the text at byte range [start, end) of line i:
// KindNone unless one span covers exactly that range.
func kindAt(r Result, i, start, end int) Kind {
	for _, s := range r.Lines[i] {
		if s.Start == start && s.End == end {
			return s.Kind
		}
	}
	return KindNone
}

func fixture(t *testing.T, name string) []string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

// TestGoKinds pins what each Go token is in testdata/kinds.go, after the
// distinctions GoLand draws.
func TestGoKinds(t *testing.T) {
	t.Parallel()
	lines := fixture(t, "kinds.go")
	r, ok := Highlight("kinds.go", lines)
	if !ok {
		t.Fatal("not highlighted")
	}
	cases := []struct {
		line int    // 1-based, as an editor shows it
		text string // the token
		nth  int    // which occurrence on the line
		want Kind
	}{
		{1, "// Package shapes is a highlighting fixture: one of each Go construct a", 0, KindDocComment},
		{2, "// reader tells apart.", 0, KindDocComment},
		{3, "package", 0, KindKeyword},
		{3, "shapes", 0, KindNamespace},
		{5, "import", 0, KindKeyword},
		{6, `"fmt"`, 0, KindString},
		{7, "str", 0, KindNamespace},
		{10, "// Size is how big a shape is.", 0, KindDocComment},
		{11, "Size", 0, KindType},
		{11, "int", 0, KindBuiltin},
		{14, "Small", 0, KindConstant},
		{14, "iota", 0, KindBuiltin},
		{16, "limit", 0, KindConstant},
		{19, "registry", 0, KindVariable},
		{19, "string", 0, KindBuiltin},
		{19, "Shape", 0, KindType},
		{23, "Area", 0, KindFunction},
		{23, "float64", 0, KindBuiltin},
		{24, "fmt", 0, KindNamespace},
		{24, "Stringer", 0, KindType},
		{29, "Width", 0, KindProperty},
		{29, "`json:\"width\"`", 0, KindStructTag},
		{34, "b", 0, KindParameter},
		{34, "Box", 0, KindType},
		{34, "Area", 0, KindFunction},
		{35, "return", 0, KindControl},
		{35, "b", 0, KindVariable},
		{35, "Width", 0, KindProperty},
		{38, "String", 0, KindFunction},
		{41, "Map", 0, KindFunction},
		{41, "T", 0, KindTypeParameter},
		{41, "U", 0, KindTypeParameter},
		{41, "any", 0, KindBuiltin},
		{41, "comparable", 0, KindBuiltin},
		{41, "xs", 0, KindParameter},
		{41, "f", 0, KindParameter},
		{42, "make", 0, KindBuiltin},
		{42, "len", 0, KindBuiltin},
		{43, "for", 0, KindControl},
		{43, "range", 0, KindControl},
		{44, "append", 0, KindBuiltin},
		{44, "f", 0, KindMethod},
		{49, "describe", 0, KindFunction},
		{49, "error", 0, KindBuiltin},
		{50, "Box", 0, KindType},
		{50, "Width", 0, KindProperty},
		{50, "Label", 0, KindProperty},
		{51, "if", 0, KindControl},
		{51, "nil", 0, KindBuiltin},
		{52, "fmt", 0, KindNamespace},
		{52, "Errorf", 0, KindMethod},
		{52, "%q", 0, KindFormatVerb},
		{52, "%v", 0, KindFormatVerb},
		{52, `\n`, 0, KindEscape},
		{52, "box", 0, KindVariable},
		{52, "Label", 0, KindProperty},
		{55, "true", 0, KindBuiltin},
		{56, "outer", 0, KindLabel},
		{59, "continue", 0, KindControl},
		{59, "outer", 0, KindLabel},
		{62, "'x'", 0, KindString},
		{63, "`raw\\n %d`", 0, KindString},
		{64, "// ", 0, KindComment},
		{64, "TODO: handle large shapes", 0, KindTodo},
		{65, "Println", 0, KindMethod},
		{65, "box", 0, KindVariable},
		{65, "Area", 0, KindMethod},
		{65, "str", 0, KindNamespace},
		{65, "ToUpper", 0, KindMethod},
		{65, "s", 0, KindVariable},
		{65, "any", 0, KindBuiltin},
		{66, `%5.2f`, 0, KindFormatVerb},
		{66, `%%`, 0, KindFormatVerb},
		{69, "FIXME: add a triangle fixture.", 0, KindTodo},
	}
	for _, c := range cases {
		i := c.line - 1
		start := tokenIndex(lines[i], c.text, c.nth)
		if start < 0 {
			t.Errorf("line %d: no %q (occurrence %d) in %q", c.line, c.text, c.nth, lines[i])
			continue
		}
		if got := kindAt(r, i, start, start+len(c.text)); got != c.want {
			t.Errorf("line %d %q: kind %d, want %d (spans %v)", c.line, c.text, got, c.want, kinds(r, lines, i))
		}
	}
}

// tokenIndex is the byte offset of the nth occurrence of tok in line that
// is not part of a longer identifier, or -1.
func tokenIndex(line, tok string, nth int) int {
	isWord := func(b byte) bool {
		return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
	}
	from := 0
	for {
		j := strings.Index(line[from:], tok)
		if j < 0 {
			return -1
		}
		j += from
		end := j + len(tok)
		before := j > 0 && isWord(line[j-1]) && isWord(tok[0])
		after := end < len(line) && isWord(line[end]) && isWord(tok[len(tok)-1])
		if !before && !after {
			if nth == 0 {
				return j
			}
			nth--
		}
		from = j + 1
	}
}

func TestGoDocCommentNeedsNoBlankLine(t *testing.T) {
	t.Parallel()
	lines := []string{
		"package p",
		"",
		"// A loose remark.",
		"",
		"// F does it.",
		"func F() {}",
		"",
		"const (",
		"\tA = 1 // after A",
		"\tB = 2",
		")",
	}
	r, _ := Highlight("p.go", lines)
	for _, c := range []struct {
		line int
		want Kind
	}{{3, KindComment}, {5, KindDocComment}, {9, KindComment}} {
		i := c.line - 1
		var got Kind
		for _, s := range r.Lines[i] {
			if s.Kind == KindComment || s.Kind == KindDocComment {
				got = s.Kind
			}
		}
		if got != c.want {
			t.Errorf("line %d %q: kind %d, want %d", c.line, lines[i], got, c.want)
		}
	}
}

func TestGoImportNames(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		`"fmt"`:                        "fmt",
		`"net/http"`:                   "http",
		"`os/exec`":                    "exec",
		`"github.com/mattn/go-isatty"`: "isatty",
		`"gopkg.in/yaml.v3"`:           "yaml",
		`"charm.land/lipgloss/v2"`:     "lipgloss",
		`"example.com/x/foo-go"`:       "foo",
		`"example.com/x/bad-name"`:     "",
		`""`:                           "",
	}
	for path, want := range cases {
		if got := goImportName([]byte(path)); got != want {
			t.Errorf("goImportName(%s) = %q, want %q", path, got, want)
		}
	}
}

func TestGoFormatVerbs(t *testing.T) {
	t.Parallel()
	cases := map[string][]string{
		`"a %d b"`:              {"%d"},
		`"%+v|%#x|%-8s|%08.3f"`: {"%+v", "%#x", "%-8s", "%08.3f"},
		`"%[2]d %*d %.*f"`:      {"%[2]d", "%*d", "%.*f"},
		`"100%% sure"`:          {"%%"},
		`"trailing %"`:          nil,
		`"%"`:                   nil,
		`"% d"`:                 {"% d"},
	}
	for s, want := range cases {
		var got []string
		for _, v := range formatVerbs([]byte(s)) {
			got = append(got, s[v[0]:v[1]])
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("formatVerbs(%s) = %q, want %q", s, got, want)
		}
	}
}

// A format verb is only one in a printf-style call's format argument.
func TestGoFormatVerbsOnlyInFormatStrings(t *testing.T) {
	t.Parallel()
	lines := []string{
		"package p",
		"func f() {",
		`	fmt.Println("50%d")`,
		`	fmt.Fprintf(w, "%d", "%s")`,
		"}",
	}
	r, _ := Highlight("p.go", lines)
	if k := kindAt(r, 2, strings.Index(lines[2], "%d"), strings.Index(lines[2], "%d")+2); k == KindFormatVerb {
		t.Errorf("Println's argument has a format verb: %v", kinds(r, lines, 2))
	}
	if k := kindAt(r, 3, strings.Index(lines[3], "%d"), strings.Index(lines[3], "%d")+2); k != KindFormatVerb {
		t.Errorf("Fprintf's format has no verb: %v", kinds(r, lines, 3))
	}
	if k := kindAt(r, 3, strings.Index(lines[3], "%s"), strings.Index(lines[3], "%s")+2); k == KindFormatVerb {
		t.Errorf("Fprintf's later argument has a format verb: %v", kinds(r, lines, 3))
	}
}

// TODO markers stand out in every language's comments, from the marker to
// the end of the line, as GoLand shows them.
func TestTodoInComments(t *testing.T) {
	t.Parallel()
	cases := []struct {
		path, line, todo string
	}{
		{"a.go", "x := 1 // todo: later", "todo: later"},
		{"a.py", "# FIXME broken", "FIXME broken"},
		{"a.rs", "/* TODO one */", "TODO one */"},
	}
	for _, c := range cases {
		r, ok := Highlight(c.path, []string{c.line})
		if !ok {
			t.Fatalf("%s not highlighted", c.path)
		}
		j := strings.Index(c.line, c.todo)
		if k := kindAt(r, 0, j, j+len(c.todo)); k != KindTodo {
			t.Errorf("%s: %q kind %d, want KindTodo (%v)", c.path, c.todo, k, kinds(r, []string{c.line}, 0))
		}
	}
	for _, line := range []string{"// mastodon todos", "// tod o", `s := "TODO"`} {
		r, _ := Highlight("a.go", []string{line})
		for _, s := range r.Lines[0] {
			if s.Kind == KindTodo {
				t.Errorf("%q: unexpected TODO span %q", line, line[s.Start:s.End])
			}
		}
	}
}
