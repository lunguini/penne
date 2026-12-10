package editor

import (
	"testing"

	"github.com/lunguini/penne/internal/buffer"
)

func TestTypeEachPairsLeaveCaretsBetween(t *testing.T) {
	t.Parallel()
	d := doc("a\nb")
	d.SetSels([]Sel{sl(at(0, 1), at(0, 1)), sl(at(1, 1), at(1, 1))}, 0)
	d.TypeEach([]Replacement{
		{From: at(0, 1), To: at(0, 1), Text: "()", Back: 1},
		{From: at(1, 1), To: at(1, 1), Text: "(", Back: 0},
	})
	if got, want := d.Text().String(), "a()\nb("; got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
	checkSels(t, d, []Sel{sl(at(0, 2), at(0, 2)), sl(at(1, 2), at(1, 2))}, 0)
	// What is typed inside the pair joins its run: one undo takes both.
	d.Insert("x")
	if !d.Undo() || d.Text().String() != "a\nb" {
		t.Fatalf("one undo should take the pair and what was typed in it, left %q", d.Text().String())
	}
}

func TestReplacementBackCrossesLines(t *testing.T) {
	t.Parallel()
	d := doc("f {}")
	d.SetSels([]Sel{sl(at(0, 3), at(0, 3))}, 0)
	d.ReplaceEach([]Replacement{{From: at(0, 3), To: at(0, 3), Text: "\n\t\n", Back: 1}}, nil)
	if got, want := d.Text().String(), "f {\n\t\n}"; got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
	if got := d.Cursor(); got != (buffer.Pos{Line: 1, Col: 1}) {
		t.Fatalf("caret = %v, want the middle line after its tab", got)
	}
}

func TestBackspaceSpansTakesThePairAtItsCaret(t *testing.T) {
	t.Parallel()
	d := doc("f()\ng(x)")
	d.SetSels([]Sel{sl(at(0, 2), at(0, 2)), sl(at(1, 3), at(1, 3))}, 0)
	span := func(p buffer.Pos) (buffer.Pos, buffer.Pos, bool) {
		line := d.Text().Line(p.Line)
		if p.Col > 0 && p.Col < len(line) && line[p.Col-1] == '(' && line[p.Col] == ')' {
			return at(p.Line, p.Col-1), at(p.Line, p.Col+1), true
		}
		return buffer.Pos{}, buffer.Pos{}, false
	}
	if _, ok := d.BackspaceSpans(span); !ok {
		t.Fatal("nothing deleted")
	}
	if got, want := d.Text().String(), "f\ng()"; got != want {
		t.Fatalf("text = %q, want %q (the empty pair goes whole, the other caret deletes a character)", got, want)
	}
}
