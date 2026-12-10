package editor

import (
	"testing"

	"github.com/lunguini/penne/internal/buffer"
)

// sl is a selection as the operations leave them: no movement goal.
func sl(anchor, cursor buffer.Pos) Sel { return Sel{Anchor: anchor, Cursor: cursor, goal: -1} }

func sameSels(got, want []Sel) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i].Anchor != want[i].Anchor || got[i].Cursor != want[i].Cursor {
			return false
		}
	}
	return true
}

func checkSels(t *testing.T, d *View, want []Sel, primary int) {
	t.Helper()
	got, p := d.Sels()
	if p != primary || !sameSels(got, want) {
		t.Fatalf("selections %v primary %d, want %v primary %d", got, p, want, primary)
	}
}

// lineCase is one line operation: the selections before, and the text and
// selections it leaves. Undo must give the first back, Redo the second.
type lineCase struct {
	name        string
	text        string
	sels        []Sel
	primary     int
	want        string
	carets      []Sel
	wantPrimary int
}

func checkLineOp(t *testing.T, c lineCase, op func(*View) Edit) {
	t.Helper()
	d := doc(c.text)
	d.SetSels(c.sels, c.primary)
	before, primary := d.Sels()
	op(d)
	if got := d.Text().String(); got != c.want {
		t.Fatalf("%s: text = %q, want %q", c.name, got, c.want)
	}
	checkSels(t, d, c.carets, c.wantPrimary)
	if !d.Undo() {
		t.Fatalf("%s: undo failed", c.name)
	}
	if got := d.Text().String(); got != c.text {
		t.Fatalf("%s: undo text = %q, want %q", c.name, got, c.text)
	}
	checkSels(t, d, before, primary)
	if !d.Redo() {
		t.Fatalf("%s: redo failed", c.name)
	}
	if got := d.Text().String(); got != c.want {
		t.Fatalf("%s: redo text = %q, want %q", c.name, got, c.want)
	}
	checkSels(t, d, c.carets, c.wantPrimary)
}

func TestDuplicateLine(t *testing.T) {
	d := doc("a\nb\nc")
	d.SetCursor(at(1, 1), false)
	e := d.Duplicate()
	if got := d.Text().String(); got != "a\nb\nb\nc" {
		t.Fatalf("text = %q, want a\\nb\\nb\\nc", got)
	}
	if e != (Edit{From: 1, To: 1, Lines: 2}) {
		t.Fatalf("edit = %+v", e)
	}
	after := []Sel{sl(at(1, 1), at(1, 1))}
	checkSels(t, d, after, 0)
	if !d.Undo() || d.Text().String() != "a\nb\nc" {
		t.Fatalf("undo: %q", d.Text().String())
	}
	checkSels(t, d, after, 0)
	if !d.Redo() || d.Text().String() != "a\nb\nb\nc" {
		t.Fatalf("redo: %q", d.Text().String())
	}
	checkSels(t, d, after, 0)

	// Repeating adds another copy below the original.
	d.Duplicate()
	if got := d.Text().String(); got != "a\nb\nb\nb\nc" {
		t.Fatalf("repeat = %q", got)
	}
	checkSels(t, d, after, 0)
}

func TestDuplicateSelection(t *testing.T) {
	d := doc("one two")
	d.Select(at(0, 0), at(0, 3))
	e := d.Duplicate()
	if got := d.Text().String(); got != "oneone two" {
		t.Fatalf("text = %q", got)
	}
	if e != (Edit{From: 0, To: 0, Lines: 1}) {
		t.Fatalf("edit = %+v", e)
	}
	after := []Sel{sl(at(0, 0), at(0, 3))}
	checkSels(t, d, after, 0)
	if !d.Undo() || d.Text().String() != "one two" {
		t.Fatalf("undo: %q", d.Text().String())
	}
	checkSels(t, d, after, 0)
	if !d.Redo() || d.Text().String() != "oneone two" {
		t.Fatalf("redo: %q", d.Text().String())
	}
	checkSels(t, d, after, 0)

	// Repeating adds another copy right after the original.
	d.Duplicate()
	if got := d.Text().String(); got != "oneoneone two" {
		t.Fatalf("repeat = %q", got)
	}
	checkSels(t, d, after, 0)
}

func TestDuplicateMultiLineSelection(t *testing.T) {
	d := doc("a\nb\nc")
	d.Select(at(0, 0), at(1, 1))
	d.Duplicate()
	if got := d.Text().String(); got != "a\nba\nb\nc" {
		t.Fatalf("text = %q", got)
	}
	after := []Sel{sl(at(0, 0), at(1, 1))}
	checkSels(t, d, after, 0)
	if !d.Undo() || d.Text().String() != "a\nb\nc" {
		t.Fatalf("undo: %q", d.Text().String())
	}
	checkSels(t, d, after, 0)
	if !d.Redo() || d.Text().String() != "a\nba\nb\nc" {
		t.Fatalf("redo: %q", d.Text().String())
	}
	checkSels(t, d, after, 0)
}

func TestDuplicateMultipleCarets(t *testing.T) {
	d := multi("a\nb", at(0, 0), at(1, 0))
	e := d.Duplicate()
	if got := d.Text().String(); got != "a\na\nb\nb" {
		t.Fatalf("text = %q", got)
	}
	if e != (Edit{From: 0, To: 1, Lines: 4}) {
		t.Fatalf("edit = %+v", e)
	}
	after := []Sel{sl(at(0, 0), at(0, 0)), sl(at(2, 0), at(2, 0))}
	checkSels(t, d, after, 1)
	if !d.Undo() || d.Text().String() != "a\nb" {
		t.Fatalf("undo: %q", d.Text().String())
	}
	checkSels(t, d, []Sel{sl(at(0, 0), at(0, 0)), sl(at(1, 0), at(1, 0))}, 1)
	if !d.Redo() || d.Text().String() != "a\na\nb\nb" {
		t.Fatalf("redo: %q", d.Text().String())
	}
	checkSels(t, d, after, 1)
}

// Two carets on one line copy it once, each staying where it was.
func TestDuplicateTwoCaretsOnALine(t *testing.T) {
	checkLineOp(t, lineCase{
		name: "two carets", text: "ab\nc",
		sels: []Sel{sl(at(0, 0), at(0, 0)), sl(at(0, 1), at(0, 1))}, primary: 1,
		want:   "ab\nab\nc",
		carets: []Sel{sl(at(0, 0), at(0, 0)), sl(at(0, 1), at(0, 1))}, wantPrimary: 1,
	}, (*View).Duplicate)
}

func TestDuplicateEmptyAndLastLine(t *testing.T) {
	d := doc("a\n\nb")
	d.SetCursor(at(1, 0), false)
	d.Duplicate()
	if got := d.Text().String(); got != "a\n\n\nb" {
		t.Fatalf("empty line: %q", got)
	}
	checkSels(t, d, []Sel{sl(at(1, 0), at(1, 0))}, 0)

	d = doc("a\nb")
	d.SetCursor(at(1, 1), false)
	d.Duplicate()
	if got := d.Text().String(); got != "a\nb\nb" {
		t.Fatalf("last line: %q", got)
	}
	checkSels(t, d, []Sel{sl(at(1, 1), at(1, 1))}, 0)
}

func TestDuplicateFirstLineAndOneLineDocument(t *testing.T) {
	d := doc("a\nb")
	d.SetCursor(at(0, 0), false)
	d.Duplicate()
	if got := d.Text().String(); got != "a\na\nb" {
		t.Fatalf("first line: %q", got)
	}
	checkSels(t, d, []Sel{sl(at(0, 0), at(0, 0))}, 0)

	d = doc("abc")
	d.SetCursor(at(0, 1), false)
	d.Duplicate()
	if got := d.Text().String(); got != "abc\nabc" {
		t.Fatalf("one-line document: %q", got)
	}
	after := []Sel{sl(at(0, 1), at(0, 1))}
	checkSels(t, d, after, 0)
	if !d.Undo() || d.Text().String() != "abc" {
		t.Fatalf("undo: %q", d.Text().String())
	}
	checkSels(t, d, after, 0)
	if !d.Redo() || d.Text().String() != "abc\nabc" {
		t.Fatalf("redo: %q", d.Text().String())
	}
	checkSels(t, d, after, 0)
}

func TestDeleteLines(t *testing.T) {
	cases := []lineCase{
		{
			name: "caret", text: "a\nb\nc",
			sels:   []Sel{sl(at(1, 1), at(1, 1))},
			want:   "a\nc",
			carets: []Sel{sl(at(1, 0), at(1, 0))},
		},
		{
			name: "a selection ending at column 0 takes no line below", text: "a\nb\nc",
			sels:   []Sel{sl(at(0, 0), at(1, 0))},
			want:   "b\nc",
			carets: []Sel{sl(at(0, 0), at(0, 0))},
		},
		{
			name: "a selection across two lines", text: "a\nb\nc",
			sels:   []Sel{sl(at(0, 1), at(1, 1))},
			want:   "c",
			carets: []Sel{sl(at(0, 0), at(0, 0))},
		},
		{
			name: "first line", text: "a\nb\nc",
			sels:   []Sel{sl(at(0, 1), at(0, 1))},
			want:   "b\nc",
			carets: []Sel{sl(at(0, 0), at(0, 0))},
		},
		{
			name: "last line", text: "a\nb\nc",
			sels:   []Sel{sl(at(2, 1), at(2, 1))},
			want:   "a\nb",
			carets: []Sel{sl(at(1, 0), at(1, 0))},
		},
		{
			name: "single-line document is left one empty line", text: "abc",
			sels:   []Sel{sl(at(0, 1), at(0, 1))},
			want:   "",
			carets: []Sel{sl(at(0, 0), at(0, 0))},
		},
		{
			name: "empty line", text: "a\n\nb",
			sels:   []Sel{sl(at(1, 0), at(1, 0))},
			want:   "a\nb",
			carets: []Sel{sl(at(1, 0), at(1, 0))},
		},
		{
			name: "empty first line", text: "\nb",
			sels:   []Sel{sl(at(0, 0), at(0, 0))},
			want:   "b",
			carets: []Sel{sl(at(0, 0), at(0, 0))},
		},
		{
			name: "the caret lands on the first non-blank", text: "  a\n  b\n  c",
			sels:   []Sel{sl(at(2, 1), at(2, 1))},
			want:   "  a\n  b",
			carets: []Sel{sl(at(1, 2), at(1, 2))},
		},
		{
			name: "whole document", text: "a\nb",
			sels:   []Sel{sl(at(0, 0), at(1, 1))},
			want:   "",
			carets: []Sel{sl(at(0, 0), at(0, 0))},
		},
		{
			name: "multiple carets", text: "a\nb\nc\nd",
			sels:        []Sel{sl(at(0, 0), at(0, 0)), sl(at(2, 0), at(2, 0))},
			primary:     1,
			want:        "b\nd",
			carets:      []Sel{sl(at(0, 0), at(0, 0)), sl(at(1, 0), at(1, 0))},
			wantPrimary: 1,
		},
		{
			name: "carets that land together merge", text: "a\nbcd\ne",
			sels:        []Sel{sl(at(1, 0), at(1, 0)), sl(at(1, 2), at(1, 2))},
			primary:     1,
			want:        "a\ne",
			carets:      []Sel{sl(at(1, 0), at(1, 0))},
			wantPrimary: 0,
		},
		{
			name: "overlapping selections", text: "a\nb\nc\nd",
			sels:        []Sel{sl(at(1, 0), at(2, 1)), sl(at(2, 0), at(3, 1))},
			primary:     1,
			want:        "a",
			carets:      []Sel{sl(at(0, 0), at(0, 0))},
			wantPrimary: 0,
		},
		{
			name: "two carets take the whole document", text: "a\nb",
			sels:        []Sel{sl(at(0, 0), at(0, 0)), sl(at(1, 0), at(1, 0))},
			primary:     1,
			want:        "",
			carets:      []Sel{sl(at(0, 0), at(0, 0))},
			wantPrimary: 0,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			checkLineOp(t, c, func(d *View) Edit { return d.DeleteLines() })
		})
	}
}

func TestLineOpsReportTheirEdit(t *testing.T) {
	d := doc("a\nb\nc")
	d.SetCursor(at(1, 1), false)
	if e := d.DeleteLines(); e != (Edit{From: 1, To: 2, Lines: 1}) {
		t.Fatalf("DeleteLines edit = %+v", e)
	}
	d = doc("a\nb\nc")
	d.SetCursor(at(2, 1), false)
	if e := d.MoveLines(true); e != (Edit{From: 1, To: 2, Lines: 2}) {
		t.Fatalf("MoveLines up edit = %+v", e)
	}
	d = doc("a\nb\nc")
	d.SetCursor(at(0, 0), false)
	if e := d.MoveLines(false); e != (Edit{From: 0, To: 1, Lines: 2}) {
		t.Fatalf("MoveLines down edit = %+v", e)
	}
}

// A selection that still carries a vertical-move goal must not keep Redo
// from the selection the operation chose: restore resets goals, so the
// snapshot comparison may not count them.
func TestLineOpsUndoRedoWithAMovementGoal(t *testing.T) {
	d := doc("a\nb\nc")
	d.SetCursor(at(2, 1), false)
	d.Vertical(-1, false) // leaves the selection its display-column goal
	d.Duplicate()
	after := []Sel{sl(at(1, 1), at(1, 1))}
	if !d.Undo() || d.Text().String() != "a\nb\nc" {
		t.Fatalf("undo: %q", d.Text().String())
	}
	if !d.Redo() || d.Text().String() != "a\nb\nb\nc" {
		t.Fatalf("redo: %q", d.Text().String())
	}
	checkSels(t, d, after, 0)

	d = doc("a\nb\nc")
	d.SetCursor(at(2, 1), false)
	d.Vertical(-1, false)
	d.MoveLines(true)
	if !d.Undo() || d.Text().String() != "a\nb\nc" {
		t.Fatalf("undo: %q", d.Text().String())
	}
	if !d.Redo() || d.Text().String() != "b\na\nc" {
		t.Fatalf("redo: %q", d.Text().String())
	}
	checkSels(t, d, []Sel{sl(at(0, 1), at(0, 1))}, 0)
}

func TestMoveLinesUp(t *testing.T) {
	cases := []lineCase{
		{
			name: "caret", text: "a\nb\nc",
			sels:   []Sel{sl(at(2, 1), at(2, 1))},
			want:   "a\nc\nb",
			carets: []Sel{sl(at(1, 1), at(1, 1))},
		},
		{
			name: "selection", text: "a\nb\nc\nd",
			sels:   []Sel{sl(at(1, 0), at(2, 1))},
			want:   "b\nc\na\nd",
			carets: []Sel{sl(at(0, 0), at(1, 1))},
		},
		{
			name: "carets span one block", text: "a\nb\nc\nd",
			sels:        []Sel{sl(at(1, 0), at(1, 0)), sl(at(2, 0), at(2, 0))},
			primary:     1,
			want:        "b\nc\na\nd",
			carets:      []Sel{sl(at(0, 0), at(0, 0)), sl(at(1, 0), at(1, 0))},
			wantPrimary: 1,
		},
		{
			name: "empty line", text: "a\n\nb",
			sels:   []Sel{sl(at(1, 0), at(1, 0))},
			want:   "\na\nb",
			carets: []Sel{sl(at(0, 0), at(0, 0))},
		},
		{
			name: "selection ending at the start of the line below", text: "a\nb\nc\nd",
			sels:   []Sel{sl(at(1, 0), at(2, 0))},
			want:   "b\na\nc\nd",
			carets: []Sel{sl(at(0, 0), at(1, 0))},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			checkLineOp(t, c, func(d *View) Edit { return d.MoveLines(true) })
		})
	}
}

func TestMoveLinesDown(t *testing.T) {
	cases := []lineCase{
		{
			name: "caret", text: "a\nb\nc",
			sels:   []Sel{sl(at(0, 0), at(0, 0))},
			want:   "b\na\nc",
			carets: []Sel{sl(at(1, 0), at(1, 0))},
		},
		{
			name: "whole-line selection follows its line", text: "a\nb\nc\nd",
			sels:   []Sel{sl(at(1, 0), at(2, 0))},
			want:   "a\nc\nb\nd",
			carets: []Sel{sl(at(2, 0), at(3, 0))},
		},
		{
			name: "selection to the line end", text: "a\nb\nc\nd",
			sels:   []Sel{sl(at(1, 0), at(1, 1))},
			want:   "a\nc\nb\nd",
			carets: []Sel{sl(at(2, 0), at(2, 1))},
		},
		{
			name: "carets span one block", text: "a\nb\nc\nd",
			sels:        []Sel{sl(at(0, 0), at(0, 0)), sl(at(1, 0), at(1, 0))},
			primary:     0,
			want:        "c\na\nb\nd",
			carets:      []Sel{sl(at(1, 0), at(1, 0)), sl(at(2, 0), at(2, 0))},
			wantPrimary: 0,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			checkLineOp(t, c, func(d *View) Edit { return d.MoveLines(false) })
		})
	}
}

func TestMoveLinesAtTheEdges(t *testing.T) {
	d := doc("a\nb")
	d.SetCursor(at(0, 0), false)
	if e := d.MoveLines(true); e != (Edit{}) || d.Text().String() != "a\nb" || d.CanUndo() {
		t.Fatalf("up at the first line: %+v, %q, undo %v", e, d.Text().String(), d.CanUndo())
	}
	d.SetCursor(at(1, 0), false)
	if e := d.MoveLines(false); e != (Edit{}) || d.Text().String() != "a\nb" || d.CanUndo() {
		t.Fatalf("down at the last line: %+v, %q, undo %v", e, d.Text().String(), d.CanUndo())
	}
	d = doc("abc")
	d.SetCursor(at(0, 1), false)
	if e := d.MoveLines(true); e != (Edit{}) {
		t.Fatalf("up in a one-line document: %+v", e)
	}
	if e := d.MoveLines(false); e != (Edit{}) {
		t.Fatalf("down in a one-line document: %+v", e)
	}
}

func TestSelectAllOccurrences(t *testing.T) {
	// The word at a plain cursor.
	d := doc("foo bar foo")
	d.SetCursor(at(0, 1), false)
	if !d.SelectAllOccurrences() {
		t.Fatal("word at the caret: false")
	}
	checkSels(t, d, []Sel{sl(at(0, 0), at(0, 3)), sl(at(0, 8), at(0, 11))}, 0)

	// A caret inside the second occurrence keeps that one primary.
	d = doc("foo bar foo")
	d.SetCursor(at(0, 9), false)
	if !d.SelectAllOccurrences() {
		t.Fatal("word at the caret: false")
	}
	checkSels(t, d, []Sel{sl(at(0, 0), at(0, 3)), sl(at(0, 8), at(0, 11))}, 1)

	// Already all selected: nothing changes.
	if d.SelectAllOccurrences() {
		t.Fatal("already all selected: true")
	}
	checkSels(t, d, []Sel{sl(at(0, 0), at(0, 3)), sl(at(0, 8), at(0, 11))}, 1)

	// An existing selection's occurrences, over several lines.
	d = doc("ab\nab\nab")
	d.Select(at(1, 0), at(1, 2))
	if !d.SelectAllOccurrences() {
		t.Fatal("existing selection: false")
	}
	checkSels(t, d, []Sel{
		sl(at(0, 0), at(0, 2)), sl(at(1, 0), at(1, 2)), sl(at(2, 0), at(2, 2)),
	}, 1)

	// Some occurrences selected: the rest are added, and the primary keeps
	// its own.
	d = doc("a b a")
	d.Select(at(0, 4), at(0, 5))
	if !d.SelectAllOccurrences() {
		t.Fatal("some selected: false")
	}
	checkSels(t, d, []Sel{sl(at(0, 0), at(0, 1)), sl(at(0, 4), at(0, 5))}, 1)

	// Case-sensitive.
	d = doc("Foo foo")
	d.SetCursor(at(0, 1), false)
	if !d.SelectAllOccurrences() {
		t.Fatal("case-sensitive: false")
	}
	checkSels(t, d, []Sel{sl(at(0, 0), at(0, 3))}, 0)

	// A multi-line selection's text.
	d = doc("a\nb a\nb")
	d.Select(at(0, 0), at(1, 1))
	if !d.SelectAllOccurrences() {
		t.Fatal("multi-line selection: false")
	}
	checkSels(t, d, []Sel{sl(at(0, 0), at(1, 1)), sl(at(1, 2), at(2, 1))}, 0)

	// No word at the caret: punctuation and whitespace.
	for _, p := range []buffer.Pos{at(0, 1), at(0, 2), at(0, 3)} {
		d = doc("a + b")
		d.SetCursor(p, false)
		if d.SelectAllOccurrences() {
			t.Fatalf("no word at %v: true", p)
		}
		checkSels(t, d, []Sel{sl(p, p)}, 0)
	}
	// Nor on an empty line.
	d = doc("a\n\nb")
	d.SetCursor(at(1, 0), false)
	if d.SelectAllOccurrences() {
		t.Fatal("empty line: true")
	}
	checkSels(t, d, []Sel{sl(at(1, 0), at(1, 0))}, 0)
}

func TestSelectColumns(t *testing.T) {
	// A rectangle dragged down and right.
	d := doc("abc\ndef\nghi")
	d.SelectColumns(at(0, 1), at(2, 2))
	checkSels(t, d, []Sel{
		sl(at(0, 1), at(0, 2)),
		sl(at(1, 1), at(1, 2)),
		sl(at(2, 1), at(2, 2)),
	}, 2)

	// Dragged up and left: the same rectangle, the caret where it ended.
	d.SelectColumns(at(2, 2), at(0, 1))
	checkSels(t, d, []Sel{
		sl(at(0, 2), at(0, 1)),
		sl(at(1, 1), at(1, 2)),
		sl(at(2, 1), at(2, 2)),
	}, 0)

	// Lines shorter than the columns clamp to their length.
	d = doc("ab\nabcdef\na")
	d.SelectColumns(at(0, 1), at(2, 5))
	checkSels(t, d, []Sel{
		sl(at(0, 1), at(0, 2)),
		sl(at(1, 1), at(1, 5)),
		sl(at(2, 1), at(2, 1)),
	}, 2)

	// One line.
	d.SelectColumns(at(1, 2), at(1, 4))
	checkSels(t, d, []Sel{sl(at(1, 2), at(1, 4))}, 0)
}

// SwapLines moves a block of lines over a neighbour of several lines, up
// or down, with the selections; off the text it moves nothing.
func TestSwapLines(t *testing.T) {
	t.Parallel()
	// Down: lines 1–2 over lines 3–5; a caret in the block moves down by
	// three, one on the neighbour's lines up by two.
	d := New(buffer.FromString("a0\nb1\nb2\nc3\nc4\nc5\nd6\n"))
	d.AddView(1, 0)
	v := d.View(1)
	v.SetSels([]Sel{sl(at(1, 1), at(2, 1)), sl(at(4, 0), at(4, 0))}, 0)
	e := v.SwapLines(1, 2, 5)
	if e == (Edit{}) {
		t.Fatal("nothing moved")
	}
	if got := v.Text().String(); got != "a0\nc3\nc4\nc5\nb1\nb2\nd6\n" {
		t.Fatalf("down: %q", got)
	}
	sels, _ := v.Sels()
	if len(sels) != 2 || sels[1].Anchor != at(4, 1) || sels[1].Cursor != at(5, 1) || sels[0].Cursor != at(2, 0) {
		t.Fatalf("down selections: %+v", sels)
	}
	v.Undo()
	if got := v.Text().String(); got != "a0\nb1\nb2\nc3\nc4\nc5\nd6\n" {
		t.Fatalf("undo: %q", got)
	}
	sels, _ = v.Sels()
	if len(sels) != 2 || sels[0].Anchor != at(1, 1) || sels[1].Cursor != at(4, 0) {
		t.Fatalf("undo selections: %+v", sels)
	}
	// Up: lines 3–5 over lines 1–2.
	v.SwapLines(3, 5, 1)
	if got := v.Text().String(); got != "a0\nc3\nc4\nc5\nb1\nb2\nd6\n" {
		t.Fatalf("up: %q", got)
	}
	// Off the text.
	if e := v.SwapLines(3, 5, 3); e != (Edit{}) {
		t.Fatal("a range inside itself moved")
	}
	if e := v.SwapLines(3, 5, 9); e != (Edit{}) {
		t.Fatal("a neighbour off the text moved")
	}
}

// A column selection spans the same display columns on every line, so it
// never lands inside a multi-byte or wide character, and tabs count as
// drawn.
func TestSelectColumnsWideText(t *testing.T) {
	t.Parallel()
	d := doc("abcd\né中x\n\tyz")
	d.SelectColumns(at(0, 1), at(2, 2))
	// Columns 1..5: "bcd" (clamped), "中x" after é's one cell, and on the
	// tab line (the tab fills cells 0..3) from the tab's start to "y".
	checkSels(t, d, []Sel{
		sl(at(0, 1), at(0, 4)),
		sl(at(1, 2), at(1, 6)),
		sl(at(2, 0), at(2, 2)),
	}, 2)
}

// Selections on lines that meet delete them as one run, the line breaks
// around it counted once; several carets on one line reaching to the end
// of the document leave valid text (they once cut a character in half).
func TestDeleteLinesMeetingSelections(t *testing.T) {
	t.Parallel()
	d := doc("a\nb\nc")
	d.SetSels([]Sel{caret(at(1, 0)), caret(at(2, 0))}, 0)
	d.DeleteLines()
	if got := d.Text().String(); got != "a" {
		t.Fatalf("text %q, want %q", got, "a")
	}
	checkSels(t, d, []Sel{caret(at(0, 0))}, 0)

	d = doc("é\n\n中\n0")
	d.SetSels([]Sel{caret(at(2, 0)), caret(at(3, 0)), caret(at(3, 1))}, 0)
	d.DeleteLines()
	if got := d.Text().String(); got != "é\n" {
		t.Fatalf("text %q, want %q", got, "é\n")
	}
	if !d.Undo() || d.Text().String() != "é\n\n中\n0" {
		t.Fatalf("undo: %q", d.Text().String())
	}

	// Separate runs still go one by one.
	d = doc("a\nb\nc\nd\ne")
	d.SetSels([]Sel{caret(at(0, 0)), caret(at(1, 0)), caret(at(3, 0))}, 0)
	d.DeleteLines()
	if got := d.Text().String(); got != "c\ne" {
		t.Fatalf("text %q, want %q", got, "c\ne")
	}
}
