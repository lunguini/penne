package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
)

// templating opens name (text) with suggestions as you type and the
// caret at the end of line.
func templating(t *testing.T, name, text string, line int) *flatest.Driver[State] {
	t.Helper()
	d := launch(t, restoreRoot(t, map[string]string{name: text}))
	openAll(t, d, name)
	s := d.State()
	s.settings.cfg.Editor.Suggest = ""
	f := s.currentFile()
	if !f.ready() {
		t.Fatalf("%s did not open", name)
	}
	f.doc.SetCursor(buffer.Pos{Line: line, Col: len(f.doc.Line(line))}, false)
	return d
}

// fileText is the file's text with its final line break.
func fileText(s *State) string { return s.currentFile().doc.Text().String() + "\n" }

// err.nn: the expression and its dot become the template, the caret at
// its $0, and one ⌘Z brings back what was typed.
func TestPostfixTemplateWalk(t *testing.T) {
	t.Parallel()
	d := templating(t, "main.go", "package main\n\nfunc f(err error) {\n\terr\n}\n", 3)
	s := d.State()
	typeText(d, ".n")
	d.Settle()
	if !s.completion.open || !slices.Contains(suggested(s), "nn") || !slices.Contains(suggested(s), "not") {
		t.Fatalf("after .n: open %v, %v", s.completion.open, suggested(s))
	}
	typeText(d, "n")
	d.Settle()
	if got := suggested(s); len(got) == 0 || got[0] != "nn" {
		t.Fatalf("after .nn: %v", got)
	}
	if frame := frameText(d.Frame()); !strings.Contains(frame, "if err != nil {") {
		t.Fatalf("the row's detail is not the expansion:\n%s", frame)
	}
	d.Send(key(flatte.KeyTab))
	d.Settle()
	if got, want := fileText(s), "package main\n\nfunc f(err error) {\n\tif err != nil {\n\t\t\n\t}\n}\n"; got != want {
		t.Fatalf("expanded:\n%q\nwant\n%q", got, want)
	}
	if cur := s.currentFile().doc.Cursor(); cur != (buffer.Pos{Line: 4, Col: 2}) {
		t.Fatalf("caret at %v, want the body", cur)
	}
	d.Send(cmdKey('z'))
	d.Settle()
	if got := fileText(s); got != "package main\n\nfunc f(err error) {\n\terr.nn\n}\n" {
		t.Fatalf("one ⌘Z left:\n%q", got)
	}
}

// A call is wrapped whole, its stops go in turn, and Python's body is
// indented by the file's own spaces.
func TestPostfixTemplateCallAndStops(t *testing.T) {
	t.Parallel()
	d := templating(t, "main.go", "package main\n\nimport \"os\"\n\nfunc f(p string) error {\n\tos.Remove(p)\n}\n", 5)
	s := d.State()
	typeText(d, ".err")
	d.Settle()
	if got := suggested(s); len(got) == 0 || got[0] != "err" {
		t.Fatalf("after .err: %v", got)
	}
	d.Send(key(flatte.KeyTab))
	d.Settle()
	want := "\tif err := os.Remove(p); err != nil {\n\t\treturn err\n\t}"
	if got := fileText(s); !strings.Contains(got, want+"\n}") {
		t.Fatalf("expanded:\n%q", got)
	}
	v := s.currentFile().doc
	if !hasSelection(v) || v.Line(6)[len("\t\treturn "):] != "err" {
		t.Fatalf("stop 1 not selected: line %q", v.Line(6))
	}
	typeText(d, "fmt.Errorf(\"remove: %w\", err)")
	d.Send(key(flatte.KeyTab))
	d.Settle()
	if got := v.Line(6); got != "\t\treturn fmt.Errorf(\"remove: %w\", err)" {
		t.Fatalf("typed into the stop: %q", got)
	}
	if cur := v.Cursor(); cur != (buffer.Pos{Line: 7, Col: 2}) {
		t.Fatalf("Tab to $0: caret at %v", cur)
	}

	d = templating(t, "tool.py", "def f(xs):\n    xs\n", 1)
	s = d.State()
	typeText(d, ".for")
	d.Settle()
	d.Send(key(flatte.KeyTab))
	d.Settle()
	if got, want := fileText(s), "def f(xs):\n    for item in xs:\n        \n"; got != want {
		t.Fatalf("python:\n%q\nwant\n%q", got, want)
	}
}

// No expression before the dot, no language templates: nothing offered.
func TestPostfixTemplateNeedsAnExpression(t *testing.T) {
	t.Parallel()
	d := templating(t, "main.go", "package main\n\nfunc f() {\n\t\n}\n", 3)
	s := d.State()
	typeText(d, ".n")
	d.Settle()
	if slices.Contains(suggested(s), "nn") {
		t.Fatalf("postfix offered after nothing: %v", suggested(s))
	}
}

// A live template is offered by its abbreviation and expands with its
// stops: the loop's variable repeats as it is typed.
func TestLiveTemplateWalk(t *testing.T) {
	t.Parallel()
	d := templating(t, "main.go", "package main\n\nfunc f() {\n\t\n}\n", 3)
	s := d.State()
	typeText(d, "fori")
	d.Settle()
	if got := suggested(s); len(got) == 0 || got[0] != "fori" {
		t.Fatalf("after fori: %v", got)
	}
	d.Send(key(flatte.KeyTab))
	d.Settle()
	if got, want := fileText(s), "package main\n\nfunc f() {\n\tfor i := 0; i < n; i++ {\n\t\t\n\t}\n}\n"; got != want {
		t.Fatalf("expanded:\n%q\nwant\n%q", got, want)
	}
	typeText(d, "k")
	d.Settle()
	if got := s.currentFile().doc.Line(3); got != "\tfor k := 0; k < n; k++ {" {
		t.Fatalf("the repeated stop: %q", got)
	}
	d.Send(cmdKey('z'))
	d.Send(cmdKey('z'))
	d.Settle()
	if got := s.currentFile().doc.Line(3); got != "\tfori" {
		t.Fatalf("two ⌘Z (the letter, the expansion) left %q", got)
	}
}

// The settings' templates join the built-in ones, replace one of the
// same abbreviation, and one written wrong is left out and named.
func TestUserTemplates(t *testing.T) {
	t.Parallel()
	d := templating(t, "main.go", "package main\n\nfunc f() {\n\t\n}\n", 3)
	s := d.State()
	cfg := s.settings.cfg
	cfg.Templates = map[string]map[string]string{
		"go":         {"pp": "fmt.Println($1)$0", "main": "func main() {\n\trun()$0\n}", "1bad": "x", "bad": "${1:x"},
		"javascript": {"log": "console.info($1)"},
	}
	s.applySettings(cfg)
	if s.settings.templateErr != "go 1bad: the abbreviation is not a word" {
		t.Fatalf("templateErr = %q", s.settings.templateErr)
	}
	keys := func(lang string) []string {
		var out []string
		for _, tm := range s.liveTemplatesFor(lang) {
			out = append(out, tm.key)
		}
		slices.Sort(out)
		return out
	}
	if got := keys("go"); !slices.Equal(got, []string{"fori", "forr", "iferr", "main", "pp", "test"}) {
		t.Fatalf("go templates %v", got)
	}
	if got := keys("javascript"); !slices.Equal(got, []string{"fn", "log"}) {
		t.Fatalf("javascript templates %v", got)
	}
	for _, tm := range s.liveTemplatesFor("javascript") {
		if tm.key == "log" && tm.body != "console.info($1)" {
			t.Fatalf("the user's log did not replace the built-in: %q", tm.body)
		}
	}
	typeText(d, "pp")
	d.Settle()
	d.Send(key(flatte.KeyTab))
	d.Settle()
	if got := s.currentFile().doc.Line(3); got != "\tfmt.Println()" {
		t.Fatalf("pp expanded to %q", got)
	}
}

func TestValidTemplate(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		key, body string
		ok        bool
	}{
		{"fori", "for $1 {}", true},
		{"x_1", "${1:a} \\${ ${2:b}", true},
		{"", "x", false},
		{"9x", "x", false},
		{"a-b", "x", false},
		{"ok", "  ", false},
		{"ok", "${1:open", false},
	} {
		if err := validTemplate(c.key, c.body); (err == nil) != c.ok {
			t.Errorf("validTemplate(%q, %q) = %v", c.key, c.body, err)
		}
	}
}

// Bodies take the line's indentation and the file's indent unit; an
// expression stands for itself, snippet characters and all.
func TestExpandTemplate(t *testing.T) {
	t.Parallel()
	text, stops := expandTemplate("if ($EXPR) {\n\t$0\n}", "  ", "  ", "a.b(\"$x}\")")
	if text != "if (a.b(\"$x}\")) {\n    \n  }" {
		t.Fatalf("text %q", text)
	}
	if len(stops) != 1 || stops[0].n != 0 || text[:stops[0].from] != "if (a.b(\"$x}\")) {\n    " {
		t.Fatalf("stops %+v", stops)
	}
	if got := templateLanguage("tsx"); got != "typescript" {
		t.Fatalf("tsx templates are %q's", got)
	}
	if _, ok := postfixTemplates[templateLanguage("javascript")]; !ok {
		t.Fatal("javascript has no postfix templates")
	}
}

// Neither kind of template is offered in a comment or a string.
func TestTemplatesNotInCommentsOrStrings(t *testing.T) {
	t.Parallel()
	for _, typed := range []string{"// fori", "s := \"fori", "// err.nn", "s := \"err.nn"} {
		d := templating(t, "main.go", "package main\n\nfunc f(err error) {\n\t\n}\n", 3)
		s := d.State()
		typeText(d, typed)
		d.Send(ctrlSpace)
		d.Settle()
		for _, it := range s.completion.items {
			if it.template {
				t.Fatalf("after %q: template %q offered", typed, it.label)
			}
		}
	}
}

// A template's row names it once: its key, then what it expands to past
// the key.
func TestTemplateRowNamesItOnce(t *testing.T) {
	t.Parallel()
	it := templateItem(codeTemplate{key: "return", body: "return $EXPR$0"}, "go", buffer.Pos{}, buffer.Pos{}, "", "\t", "os.Remove(p)")
	if it.detail != "os.Remove(p)" {
		t.Fatalf("return's detail %q", it.detail)
	}
	if p := completionPanelOf(t.Context(), it); p.detail != "" || len(p.text.doc.Blocks) == 0 {
		t.Fatalf("the panel repeats the detail: %+v", p)
	}
	if it := templateItem(codeTemplate{key: "nn", body: "if $EXPR != nil {\n\t$0\n}"}, "go", buffer.Pos{}, buffer.Pos{}, "", "\t", "x"); it.detail != "if x != nil {" {
		t.Fatalf("nn's detail %q", it.detail)
	}
}

// iferr and .err return what the function around them does: what is not its
// error at its zero value, one of another file and package among them, and
// nothing where it returns nothing. What they write compiles.
func TestErrTemplatesReturnTheFunctionsResults(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ typed, results, inside, want string }{
		{"iferr", "", "", "if err != nil {\n\t\treturn\n\t}"},
		{"iferr", "error", "nil", "if err != nil {\n\t\treturn err\n\t}"},
		{"iferr", "(string, error)", `"", nil`, "if err != nil {\n\t\treturn \"\", err\n\t}"},
		{"iferr", "(failed error, n int)", "", "if err != nil {\n\t\treturn err, 0\n\t}"},
		{"iferr", "(point, shop.Cart, shop.Item, error)", "point{}, shop.Cart{}, nil, nil", "if err != nil {\n\t\treturn point{}, shop.Cart{}, nil, err\n\t}"},
		{"g().err", "(shop.Level, error)", "0, nil", "if err := g(); err != nil {\n\t\treturn *new(shop.Level), err\n\t}"},
	} {
		name := "err"
		if c.typed != "iferr" {
			name = "failed" // a word err would be offered beside the template
		}
		root := restoreRoot(t, map[string]string{
			"go.mod":       "module example.com/m\n\ngo 1.26.0\n",
			"other.go":     "package main\n\ntype point struct{ x int }\n\nfunc g() error { return nil }\n\nfunc main() {}\n",
			"shop/shop.go": "package shop\n\ntype Cart struct{}\ntype Item interface{ Price() int }\ntype Level int\n",
			"main.go":      "package main\n\nimport \"example.com/m/shop\"\n\nvar _ shop.Cart\n\nfunc f() " + c.results + " {\n\t" + name + " := g()\n\t\n\t_ = " + name + "\n\treturn " + c.inside + "\n}\n",
		})
		d := launch(t, root)
		openAll(t, d, "main.go")
		s := d.State()
		waitFor(t, d, "the project's symbols", func(s *State) bool { return s.projectSymbols.ready })
		s.settings.cfg.Editor.Suggest = ""
		s.currentFile().doc.SetCursor(buffer.Pos{Line: 8, Col: 1}, false)
		typeText(d, c.typed)
		d.Settle()
		d.Send(key(flatte.KeyTab))
		d.Settle()
		if got := fileText(s); !strings.Contains(got, "\t"+c.want+"\n") {
			t.Errorf("%s in f() %s:\n%s", c.typed, c.results, got)
			continue
		}
		d.Send(cmdKey('s'))
		d.Settle()
		goVet(t, root)
	}
}
