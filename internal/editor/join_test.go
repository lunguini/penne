package editor

import (
	"testing"

	"github.com/lunguini/penne/internal/buffer"
)

var (
	goJoin  = JoinRules{LineComment: "//", BlockStar: true, Quotes: `"` + "`"}
	pyJoin  = JoinRules{LineComment: "#", Quotes: `"'`}
	noRules = JoinRules{}
)

func TestJoinLines(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, text string
		rules      JoinRules
		sels       []Sel
		want       string
		caret      buffer.Pos
	}{
		{"a caret joins its line with the next, one space", "a := 1\n\tb := 2\n", goJoin, []Sel{sl(at(0, 2), at(0, 2))}, "a := 1 b := 2\n", at(0, 6)},
		{"trailing blanks go too", "foo   \n   bar\n", noRules, []Sel{sl(at(0, 0), at(0, 0))}, "foo bar\n", at(0, 3)},
		{"nothing past an opening bracket", "call(\n\targ\n)", noRules, []Sel{sl(at(0, 0), at(0, 0))}, "call(arg\n)", at(0, 5)},
		{"nothing before a closing bracket", "call(arg\n)", noRules, []Sel{sl(at(0, 0), at(0, 0))}, "call(arg)", at(0, 8)},
		{"nothing before a comma", "a\n, b", noRules, []Sel{sl(at(0, 0), at(0, 0))}, "a, b", at(0, 1)},
		{"a comment's prefix goes", "// first\n// second\n", goJoin, []Sel{sl(at(0, 3), at(0, 3))}, "// first second\n", at(0, 8)},
		{"a shell comment's too", "\t# one\n\t# two", pyJoin, []Sel{sl(at(0, 0), at(0, 0))}, "\t# one two", at(0, 6)},
		{"code then a comment keeps the slashes", "x := 1\n// note", goJoin, []Sel{sl(at(0, 0), at(0, 0))}, "x := 1 // note", at(0, 6)},
		{"a block comment's star", "/* a\n * b\n */", goJoin, []Sel{sl(at(0, 0), at(0, 0))}, "/* a b\n */", at(0, 4)},
		{"the end of a block comment stays", "/* a\n */", goJoin, []Sel{sl(at(0, 0), at(0, 0))}, "/* a */", at(0, 4)},
		{"string literals become one", "s := \"ab\" +\n\t\"cd\"", goJoin, []Sel{sl(at(0, 0), at(0, 0))}, "s := \"abcd\"", at(0, 8)},
		{"not when the quotes differ", "s := \"ab\" +\n\t'c'", goJoin, []Sel{sl(at(0, 0), at(0, 0))}, "s := \"ab\" + 'c'", at(0, 11)},
		{"a plus after a name is only a plus", "x := a +\n\tb", goJoin, []Sel{sl(at(0, 0), at(0, 0))}, "x := a + b", at(0, 8)},
		{"a multi-line selection joins every line", "a\nb\nc\nd", noRules, []Sel{sl(at(0, 0), at(2, 1))}, "a b c\nd", at(0, 3)},
		{"a selection ending at a line start leaves that line", "a\nb\nc", noRules, []Sel{sl(at(0, 0), at(2, 0))}, "a b\nc", at(0, 1)},
		{"the last line has nothing to join", "a\nb", noRules, []Sel{sl(at(1, 0), at(1, 0))}, "a\nb", at(1, 0)},
		{"a blank line goes", "a\n\nb", noRules, []Sel{sl(at(0, 0), at(0, 0))}, "a\nb", at(0, 1)},
	} {
		d := doc(c.text)
		d.SetSels(c.sels, 0)
		e := d.JoinLines(c.rules)
		if got := d.Text().String(); got != c.want {
			t.Errorf("%s: text = %q, want %q", c.name, got, c.want)
			continue
		}
		if c.text == c.want && e.Lines != 0 {
			t.Errorf("%s: reported an edit that changed nothing", c.name)
		}
		if got := d.Cursor(); got != c.caret {
			t.Errorf("%s: caret = %v, want %v", c.name, got, c.caret)
		}
		if c.text != c.want {
			if !d.Undo() || d.Text().String() != c.text {
				t.Errorf("%s: undo does not give %q back", c.name, c.text)
			}
		}
	}
}

func TestJoinLinesAtEveryCaret(t *testing.T) {
	t.Parallel()
	d := doc("a\nb\n\nc\nd\ne")
	d.SetSels([]Sel{sl(at(0, 0), at(0, 0)), sl(at(1, 0), at(1, 0)), sl(at(3, 0), at(3, 0))}, 0)
	d.JoinLines(noRules)
	// The first two carets share a line: a, b and the blank join once.
	if got, want := d.Text().String(), "a b\nc d\ne"; got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
	if sels, _ := d.Sels(); len(sels) != 2 {
		t.Fatalf("selections = %v, want two carets", sels)
	}
}
