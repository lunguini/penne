package app

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
)

var testedFiles = map[string]string{
	"go.mod":             "module example.com/m\n\ngo 1.26.0\n",
	"cart/cart.go":       "package cart\n\ntype Cart struct{}\n\nfunc (Cart) Total() int { return 0 }\n\nfunc Empty() bool {\n\treturn true\n}\n\nfunc far() {}\n\nfunc lone() {}\n",
	"cart/cart_test.go":  "package cart\n\nimport \"testing\"\n\nfunc TestCart_Total(t *testing.T) {}\n\nfunc TestEmptyTwice(t *testing.T) {}\n",
	"cart/other_test.go": "package cart\n\nimport \"testing\"\n\nfunc TestFar(t *testing.T) {}\n",
	"cart/bare.go":       "package cart\n\nfunc bare() {}\n",
	"src/Button.vue":     "<template><b /></template>\n",
	"src/total.ts":       "export function total() {\n  return 1\n}\n",
	"src/total.spec.ts":  "import { total } from './total'\n\ndescribe('total', () => {})\n",
	"src/package.json":   `{"devDependencies":{"vitest":"3"}}`,
	"src/other/lone.md":  "# x\n",
}

func openTested(t *testing.T, file string, line int) *flatest.Driver[State] {
	t.Helper()
	d := launch(t, restoreRoot(t, testedFiles))
	d.State().settings.cfg.Keymap.Preset = "intellij"
	d.State().resolveKeys()
	openAll(t, d, file)
	waitFor(t, d, "the project's symbols", func(s *State) bool { return s.projectSymbols.ready && s.currentFile().ready() })
	d.State().currentFile().doc.SetCursor(buffer.Pos{Line: line}, false)
	return d
}

// ⇧⌘T goes from a function to the test named after it, wherever that is in
// the package, from a test to what it is of, and from a file to its test and
// back.
func TestGoToTest(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		from string
		line int
		to   string
		at   int
		says string
	}{
		{"cart/cart.go", 4, "cart/cart_test.go", 4, ""},
		{"cart/cart.go", 7, "cart/cart_test.go", 6, ""},
		{"cart/cart.go", 10, "cart/other_test.go", 4, ""},
		{"cart/cart.go", 12, "cart/cart_test.go", 0, "No test is named after lone"},
		{"cart/cart.go", 0, "cart/cart_test.go", 0, ""},
		{"cart/cart_test.go", 4, "cart/cart.go", 4, ""},
		{"cart/cart_test.go", 6, "cart/cart.go", 6, ""},
		{"cart/cart_test.go", 0, "cart/cart.go", 0, ""},
		{"cart/other_test.go", 4, "cart/cart.go", 10, ""},
		{"cart/other_test.go", 0, "cart/other_test.go", 0, "No file found that other_test.go tests"},
		{"src/total.ts", 1, "src/total.spec.ts", 2, ""},
		{"src/total.spec.ts", 0, "src/total.ts", 0, ""},
	} {
		d := openTested(t, c.from, c.line)
		d.Send(cmdKey('t', flatte.ModShift))
		d.Settle()
		s := d.State()
		if f := s.currentFile(); s.currentPath() != c.to || !f.ready() || f.doc.Cursor().Line != c.at || s.notice != c.says {
			t.Errorf("%s:%d leads to %s:%d, %q", c.from, c.line+1, s.currentPath(), f.doc.Cursor().Line+1, s.notice)
		}
		if c.to != c.from {
			d.Send(cmdKey('['))
			d.Settle()
			if s.currentPath() != c.from || s.currentFile().doc.Cursor().Line != c.line {
				t.Errorf("back from %s is %s:%d", c.to, s.currentPath(), s.currentFile().doc.Cursor().Line+1)
			}
		}
	}
}

// A file without a test is offered one: made, it has the caret where the
// test goes; Cancel makes none.
func TestGoToTestMakesOne(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		from, makes, text string
		line              int
		caret             buffer.Pos
	}{
		{"cart/bare.go", "cart/bare_test.go", "package cart\n\nimport \"testing\"\n\nfunc TestBare(t *testing.T) {\n\t\n}\n", 2, buffer.Pos{Line: 5, Col: 1}},
		{"src/Button.vue", "src/Button.spec.ts", "import { describe, expect, it } from 'vitest'\nimport Button from './Button.vue'\n\ndescribe('Button', () => {\n  it('', () => {\n  })\n})\n", 0, buffer.Pos{Line: 4, Col: 6}},
	} {
		d := openTested(t, c.from, c.line)
		s := d.State()
		for _, button := range []int{1, 0} {
			d.Send(cmdKey('t', flatte.ModShift))
			waitFor(t, d, "the question", func(*State) bool { _, ok := d.Dialog(); return ok })
			if q, _ := d.Dialog(); q.Alert.Title != "Create "+baseName(c.makes)+"?" {
				t.Errorf("asked %q", q.Alert.Title)
			}
			d.Answer(flatte.DialogResult{Button: button})
			d.Settle()
			if button == 1 && s.currentPath() != c.from {
				t.Errorf("Cancel shows %s", s.currentPath())
			}
		}
		waitFor(t, d, "the test", func(s *State) bool { return s.currentPath() == c.makes && s.currentFile().ready() })
		if got := fileText(s); got != c.text || s.currentFile().doc.Cursor() != c.caret {
			t.Errorf("made, the caret at %v:\n%s", s.currentFile().doc.Cursor(), got)
		}
	}
	d := openTested(t, "src/other/lone.md", 0)
	d.Send(cmdKey('t', flatte.ModShift))
	d.Settle()
	if _, asked := d.Dialog(); asked || d.State().notice != "Tests of Markdown files are not files of their own" {
		t.Errorf("Markdown: asked %v, %q", asked, d.State().notice)
	}
}

// ⌘N in the editor lists what can be written there; in Files it makes a file.
func TestGenerate(t *testing.T) {
	t.Parallel()
	d, _ := goplsMain(t, "package main\n\ntype item struct {\n\tPr|ice int\n}\n\nfunc main() { _ = item{} }\n")
	s := d.State()
	generate := func(line, col int) []string {
		s.currentFile().doc.SetCursor(buffer.Pos{Line: line, Col: col}, false)
		s.notice = ""
		d.Send(cmdKey('n'))
		waitFor(t, d, "the list", func(s *State) bool { return s.quickFix.open && !s.quickFix.pending || s.notice != "" })
		var out []string
		for _, a := range s.quickFix.actions {
			out = append(out, a.title)
		}
		return out
	}
	if got := generate(3, 2); !slices.Equal(got, []string{"Add struct tags", "Create main_test.go"}) {
		t.Errorf("on a field: %v, %q", got, s.notice)
	}
	if !strings.Contains(strings.ToLower(frameText(d.Frame())), "generate") {
		t.Error("the list has no caption")
	}
	d.Send(key(flatte.KeyEscape))
	generated := generate(6, 23)
	if got := generated; !slices.Contains(got, "Fill item") || slices.Contains(got, "More Actions") || slices.Contains(got, "Browse gopls feature documentation") {
		t.Errorf("on a literal: %v", got)
	}
	clickTarget(t, d, quickFixRowPrefix+strconv.Itoa(slices.Index(generated, "Fill item")))
	waitFor(t, d, "the fields", func(s *State) bool { return strings.Contains(s.currentFile().doc.Text().String(), "Price: 0") })

	s.focus.Select(int(PaneTree))
	d.Send(cmdKey('n'))
	d.Settle()
	if s.treeEdit == nil || s.quickFix.open {
		t.Errorf("in Files: naming %v, list %v", s.treeEdit != nil, s.quickFix.open)
	}
}
