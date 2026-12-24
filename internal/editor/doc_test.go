package editor

import (
	"testing"

	"github.com/rivo/uniseg"

	"github.com/lunguini/penne/internal/buffer"
)

func doc(s string) *View {
	d := New(buffer.FromString(s))
	return d.View(UnshownView)
}

func at(line, col int) buffer.Pos { return buffer.Pos{Line: line, Col: col} }

func TestTypingAndUndoCoalescing(t *testing.T) {
	d := doc("")
	for _, r := range "hi 世" {
		d.Insert(string(r))
	}
	if got := d.Text().String(); got != "hi 世" || d.Cursor() != at(0, len("hi 世")) {
		t.Fatalf("text %q cursor %v", got, d.Cursor())
	}
	if !d.Dirty() {
		t.Fatal("typing did not dirty the doc")
	}
	d.Newline()
	d.Insert("x")
	// Steps: "hi 世" (one typing run), newline, "x".
	for _, want := range []string{"hi 世\n", "hi 世", ""} {
		if !d.Undo() {
			t.Fatal("undo failed")
		}
		if got := d.Text().String(); got != want {
			t.Fatalf("after undo: %q, want %q", got, want)
		}
	}
	if d.Undo() || d.Dirty() {
		t.Fatalf("undo past start or dirty after full undo (dirty=%v)", d.Dirty())
	}
	d.Redo()
	d.Redo()
	if got := d.Text().String(); got != "hi 世\n" || !d.CanRedo() {
		t.Fatalf("after redo: %q", got)
	}
	d.Insert("z") // a new edit clears redo
	if d.CanRedo() {
		t.Fatal("edit did not clear redo")
	}
}

func TestMovementBreaksTypingGroup(t *testing.T) {
	d := doc("")
	d.Insert("a")
	d.Insert("b")
	d.Left(false)
	d.Insert("c")
	d.Undo()
	if got := d.Text().String(); got != "ab" {
		t.Fatalf("undo after move+type = %q, want ab", got)
	}
}

func TestPasteIsOneStepAndNormalizesNewlines(t *testing.T) {
	d := doc("x")
	d.SetCursor(at(0, 1), false)
	e := d.Insert("a\r\nb\rc")
	if got := d.Text().String(); got != "xa\nb\nc" || d.Cursor() != at(2, 1) {
		t.Fatalf("paste: %q cursor %v", got, d.Cursor())
	}
	if e != (Edit{From: 0, To: 0, Lines: 3}) {
		t.Fatalf("edit = %+v", e)
	}
	d.Undo()
	if d.Text().String() != "x" {
		t.Fatal("paste not one undo step")
	}
}

func TestSavedStateTracksUndo(t *testing.T) {
	d := doc("a")
	d.Insert("b")
	d.MarkSaved(d.Version())
	if d.Dirty() {
		t.Fatal("dirty after save")
	}
	d.Newline()
	if !d.Dirty() {
		t.Fatal("clean after edit")
	}
	d.Undo()
	if d.Dirty() {
		t.Fatal("undo back to the saved state is still dirty")
	}
	d.Undo()
	if !d.Dirty() {
		t.Fatal("undo past the saved state is clean")
	}
}

func TestNewlineKeepsIndent(t *testing.T) {
	d := doc("\t  if x {")
	d.End(false)
	d.Newline()
	if got := d.Text().String(); got != "\t  if x {\n\t  " || d.Cursor() != at(1, 3) {
		t.Fatalf("%q cursor %v", got, d.Cursor())
	}
	// Splitting inside the indent keeps only the indent before the cursor.
	d = doc("    x")
	d.SetCursor(at(0, 2), false)
	d.Newline()
	if got := d.Text().String(); got != "  \n    x" {
		t.Fatalf("split in indent: %q", got)
	}
}

func TestBackspaceAndDeleteByGrapheme(t *testing.T) {
	d := doc("ae\u0301👍🏽\nz") // e + combining acute, thumbs-up + skin tone
	d.SetCursor(at(0, len("ae\u0301👍🏽")), false)
	d.Backspace()
	if got := d.Line(0); got != "ae\u0301" {
		t.Fatalf("backspace split an emoji sequence: %q", got)
	}
	d.Backspace()
	if got := d.Line(0); got != "a" {
		t.Fatalf("backspace split a combining mark: %q", got)
	}
	d.End(false)
	d.Delete() // joins with the next line
	if got := d.Text().String(); got != "az" {
		t.Fatalf("delete at line end: %q", got)
	}
	d.SetCursor(at(0, 0), false)
	if _, ok := d.Backspace(); ok {
		t.Fatal("backspace at start of text")
	}
	d.SetCursor(at(0, 2), false)
	if _, ok := d.Delete(); ok {
		t.Fatal("delete at end of text")
	}
	d.SetCursor(at(0, 0), false)
	d.Delete()
	d.Delete()
	d.Undo()
	if d.Text().String() != "az" {
		t.Fatal("consecutive deletes are not one undo step")
	}
}

func TestHorizontalMovement(t *testing.T) {
	d := doc("a👍🏽\nb")
	d.Right(false)
	d.Right(false)
	if d.Cursor() != at(0, len("a👍🏽")) {
		t.Fatalf("right over emoji: %v", d.Cursor())
	}
	d.Right(false)
	if d.Cursor() != at(1, 0) {
		t.Fatalf("right across line end: %v", d.Cursor())
	}
	d.Left(false)
	d.Left(false)
	if d.Cursor() != at(0, 1) {
		t.Fatalf("left over emoji: %v", d.Cursor())
	}
	d.SetCursor(at(1, 1), false)
	d.Right(false)
	if d.Cursor() != at(1, 1) {
		t.Fatal("right past end of text moved")
	}
}

func TestHomeTogglesAndEnd(t *testing.T) {
	d := doc("    code")
	d.End(false)
	d.Home(false)
	if d.Cursor() != at(0, 4) {
		t.Fatalf("home → %v, want first non-blank", d.Cursor())
	}
	d.Home(false)
	if d.Cursor() != at(0, 0) {
		t.Fatalf("second home → %v, want line start", d.Cursor())
	}
	d.Home(false)
	if d.Cursor() != at(0, 4) {
		t.Fatal("third home does not toggle back")
	}
}

func TestVerticalKeepsDisplayGoal(t *testing.T) {
	// Display columns: "\tx" puts x at 4; "世界abc" has a at 4.
	d := doc("abcdefgh\n\tx\nab\n世界abc")
	d.SetCursor(at(0, 5), false) // display col 5
	d.Vertical(1, false)
	if d.Cursor() != at(1, 2) { // past "x" at col 4..5 → end of line
		t.Fatalf("down onto tab line: %v", d.Cursor())
	}
	d.Vertical(1, false)
	if d.Cursor() != at(2, 2) { // short line: its end
		t.Fatalf("down onto short line: %v", d.Cursor())
	}
	d.Vertical(1, false)
	if d.Cursor() != at(3, len("世界a")) { // goal 5 survives the short line
		t.Fatalf("down onto wide line: %v", d.Cursor())
	}
	d.Vertical(5, false)
	if d.Cursor() != at(3, len("世界abc")) {
		t.Fatalf("down past last line: %v", d.Cursor())
	}
	d.Vertical(-10, false)
	if d.Cursor() != at(0, 0) {
		t.Fatalf("up past first line: %v", d.Cursor())
	}
}

func TestDisplayColAndColAt(t *testing.T) {
	cases := []struct {
		line   string
		col    int
		dc     int
		atBack int // DefaultTabs.ColAt(line, dc)
	}{
		{"abc", 2, 2, 2},
		{"\tx", 1, 4, 1},
		{"a\tb", 2, 4, 2},
		{"世x", len("世"), 2, len("世")},
		{"e\u0301x", len("e\u0301"), 1, len("e\u0301")},
	}
	for _, c := range cases {
		if got := DefaultTabs.DisplayCol(c.line, c.col); got != c.dc {
			t.Errorf("DefaultTabs.DisplayCol(%q,%d) = %d, want %d", c.line, c.col, got, c.dc)
		}
		if got := DefaultTabs.ColAt(c.line, c.dc); got != c.atBack {
			t.Errorf("DefaultTabs.ColAt(%q,%d) = %d, want %d", c.line, c.dc, got, c.atBack)
		}
	}
	if got := DefaultTabs.ColAt("世x", 1); got != 0 { // inside a wide char: do not split it
		t.Errorf("ColAt inside wide char = %d, want 0", got)
	}
}

func TestEditDuringSaveStaysDirty(t *testing.T) {
	d := doc("a")
	d.Insert("b")
	v := d.Version() // the save starts
	d.Checkpoint()
	d.Insert("c")  // typed while saving
	d.MarkSaved(v) // the save of v completes
	if !d.Dirty() {
		t.Fatal("edit made during the save was lost from the dirty state")
	}
	d.Undo() // back to the saved version
	if d.Dirty() {
		t.Fatal("the saved version is not clean")
	}
}

func TestShiftMovementSelectsAndPlainMovementCollapses(t *testing.T) {
	d := doc("hello world\nsecond")
	d.SetCursor(at(0, 6), false)
	d.Right(true)
	d.Right(true)
	if from, to, ok := d.Selection(); !ok || from != at(0, 6) || to != at(0, 8) || d.SelectedText() != "wo" {
		t.Fatalf("shift-right: %v %v %v %q", from, to, ok, d.SelectedText())
	}
	d.Left(false) // collapses to the start
	if _, _, ok := d.Selection(); ok || d.Cursor() != at(0, 6) {
		t.Fatalf("left collapse → %v", d.Cursor())
	}
	d.End(true)
	d.Vertical(1, true)
	if got := d.SelectedText(); got != "world\nsecond" {
		t.Fatalf("shift-end, shift-down: %q", got)
	}
	d.Right(false) // collapses to the end
	if _, _, ok := d.Selection(); ok || d.Cursor() != at(1, 6) {
		t.Fatalf("right collapse → %v", d.Cursor())
	}
	// Backwards selections are ordered.
	d.Home(true)
	if from, to, _ := d.Selection(); from != at(1, 0) || to != at(1, 6) || d.Cursor() != at(1, 0) {
		t.Fatalf("backward: %v %v cursor %v", from, to, d.Cursor())
	}
}

func TestEditsReplaceTheSelection(t *testing.T) {
	cases := []struct {
		name string
		do   func(d *View)
		want string
	}{
		{"type", func(d *View) { d.Insert("X") }, "aXccc"},
		{"paste", func(d *View) { d.Insert("1\n2") }, "a1\n2ccc"},
		{"newline", func(d *View) { d.Newline() }, "a\nccc"},
		{"backspace", func(d *View) { d.Backspace() }, "accc"},
		{"delete", func(d *View) { d.Delete() }, "accc"},
	}
	for _, c := range cases {
		d := doc("abb\nbbccc")
		d.Select(at(0, 1), at(1, 2)) // "bb\nbb"
		c.do(d)
		if got := d.Text().String(); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		if _, _, ok := d.Selection(); ok {
			t.Errorf("%s: selection survived the edit", c.name)
		}
		d.Undo()
		if got := d.Text().String(); got != "abb\nbbccc" {
			t.Errorf("%s: undo → %q", c.name, got)
		}
		if got := d.SelectedText(); got != "bb\nbb" {
			t.Errorf("%s: undo did not restore the selection: %q", c.name, got)
		}
	}
}

func TestTypingOverSelectionIsOneUndoStepWithWhatFollows(t *testing.T) {
	d := doc("abc")
	d.End(false)
	d.Insert("d")
	d.Home(true)
	d.Insert("Z") // replaces "abcd" and starts a new run
	d.Insert("Y")
	d.Undo()
	if got := d.Text().String(); got != "abcd" || d.SelectedText() != "abcd" {
		t.Fatalf("undo after typing over a selection: %q (selected %q)", got, d.SelectedText())
	}
	d.Undo()
	if got := d.Text().String(); got != "abc" {
		t.Fatalf("second undo: %q", got)
	}
}

func TestCut(t *testing.T) {
	d := doc("one two")
	if _, _, ok := d.Cut(); ok {
		t.Fatal("cut with no selection")
	}
	d.SelectWord(at(0, 5))
	text, e, ok := d.Cut()
	if !ok || text != "two" || d.Text().String() != "one " || e != (Edit{From: 0, To: 0, Lines: 1}) {
		t.Fatalf("cut: %q %v %+v → %q", text, ok, e, d.Text().String())
	}
	d.Undo()
	if d.Text().String() != "one two" {
		t.Fatal("cut not undoable")
	}
}

func TestSelectAllWordAndLine(t *testing.T) {
	d := doc("foo_bar(x, 世界)  end\nnext")
	d.SelectAll()
	if d.SelectedText() != "foo_bar(x, 世界)  end\nnext" || d.Cursor() != at(1, 4) {
		t.Fatalf("select all: %q", d.SelectedText())
	}
	for col, want := range map[int]string{0: "foo_bar", 4: "foo_bar", 7: "(", 11: "世界", len("foo_bar(x, 世界)"): "  ", len("foo_bar(x, 世界)  end"): "end"} {
		d.SelectWord(at(0, col))
		if got := d.SelectedText(); got != want {
			t.Errorf("word at %d = %q, want %q", col, got, want)
		}
	}
	d.SelectLine(0)
	if d.SelectedText() != "foo_bar(x, 世界)  end\n" {
		t.Fatalf("line 0: %q", d.SelectedText())
	}
	d.SelectLine(1) // the last line has no break to include
	if d.SelectedText() != "next" {
		t.Fatalf("last line: %q", d.SelectedText())
	}
	if f, t2 := WordAt("", 0); f != 0 || t2 != 0 {
		t.Fatal("word in empty line")
	}
}

func TestWordMovement(t *testing.T) {
	d := doc("foo.bar(baz,  qux)\n  next_line")
	right := []buffer.Pos{at(0, 3), at(0, 7), at(0, 11), at(0, 17), at(0, 18), at(1, 0), at(1, 11), at(1, 11)}
	for i, want := range right {
		d.WordRight(false)
		if d.Cursor() != want {
			t.Fatalf("WordRight #%d → %v, want %v", i, d.Cursor(), want)
		}
	}
	left := []buffer.Pos{at(1, 2), at(1, 0), at(0, 18), at(0, 14), at(0, 8), at(0, 4), at(0, 0), at(0, 0)}
	for i, want := range left {
		d.WordLeft(false)
		if d.Cursor() != want {
			t.Fatalf("WordLeft #%d → %v, want %v", i, d.Cursor(), want)
		}
	}
	d.SetCursor(at(0, 4), false)
	d.WordRight(true)
	d.WordRight(true)
	if got := d.SelectedText(); got != "bar(baz" {
		t.Fatalf("shift-⌥→ ×2 selected %q", got)
	}
	// Words are Unicode-aware.
	d = doc("héllo 世界")
	d.WordRight(false)
	if d.Cursor() != at(0, len("héllo")) {
		t.Fatalf("unicode word → %v", d.Cursor())
	}
}

func TestWordAndLineDeletion(t *testing.T) {
	d := doc("let value = compute(x)")
	d.End(false)
	d.DeleteWordBackward() // ")"+"x" → back over ")" then "x"
	if got := d.Line(0); got != "let value = compute(" {
		t.Fatalf("⌥⌫ → %q", got)
	}
	d.SetCursor(at(0, 4), false)
	d.DeleteWordForward()
	if got := d.Line(0); got != "let  = compute(" {
		t.Fatalf("⌥⌦ → %q", got)
	}
	d.SetCursor(at(0, 6), false)
	d.DeleteToLineStart()
	if got := d.Line(0); got != " compute(" || d.Cursor() != at(0, 0) {
		t.Fatalf("⌘⌫ → %q %v", got, d.Cursor())
	}
	d = doc("a\nb")
	d.SetCursor(at(1, 0), false)
	d.DeleteToLineStart() // at a line start: joins lines
	if d.Text().String() != "ab" {
		t.Fatalf("⌘⌫ at line start → %q", d.Text().String())
	}
	d = doc("alpha\nbeta\ngamma")
	d.SetSels([]Sel{{Anchor: at(0, 2), Cursor: at(0, 2)}, {Anchor: at(1, 1), Cursor: at(1, 1)}}, 0)
	if _, ok := d.DeleteToLineEnd(); !ok || d.Text().String() != "al\nb\ngamma" {
		t.Fatalf("⌘⌦ at multiple cursors → %q", d.Text().String())
	}
	if !d.Undo() || d.Text().String() != "alpha\nbeta\ngamma" {
		t.Fatalf("undo ⌘⌦ → %q", d.Text().String())
	}
	d = doc("one\ntwo")
	d.SetCursor(at(0, 3), false)
	d.DeleteToLineEnd() // at a line end: joins lines
	if d.Text().String() != "onetwo" {
		t.Fatalf("⌘⌦ at line end → %q", d.Text().String())
	}
	empty := doc("")
	if _, ok := empty.DeleteWordBackward(); ok {
		t.Fatal("⌥⌫ on empty text")
	}
}

func TestSetSelsClampsAndCopies(t *testing.T) {
	d := doc("one\ntwo\nthree")
	d.SetCursor(buffer.Pos{Line: 2, Col: 3}, false)
	saved, primary := d.Sels()
	d.Select(buffer.Pos{}, buffer.Pos{Line: 0, Col: 3})
	// Restoring past the text's end clamps.
	d.SetSels([]Sel{{Anchor: buffer.Pos{Line: 9}, Cursor: buffer.Pos{Line: 9, Col: 9}, goal: -1}}, 0)
	if c := d.Cursor(); c != (buffer.Pos{Line: 2, Col: 5}) {
		t.Fatalf("clamped cursor %v", c)
	}
	d.SetSels(saved, primary)
	if c := d.Cursor(); c != (buffer.Pos{Line: 2, Col: 3}) {
		t.Fatalf("restored cursor %v", c)
	}
	docCore := New(buffer.FromString("one\ntwo\nthree"))
	docCore.AddView(1, UnshownView)
	base, cp := docCore.View(UnshownView), docCore.View(1)
	base.SetCursor(buffer.Pos{Line: 2, Col: 3}, false)
	cp.SetSels([]Sel{{Cursor: buffer.Pos{Line: 1}, Anchor: buffer.Pos{Line: 1}, goal: -1}}, 0)
	if base.Cursor() != (buffer.Pos{Line: 2, Col: 3}) || cp.Cursor() != (buffer.Pos{Line: 1}) {
		t.Fatalf("views shared selections: %v %v", base.Cursor(), cp.Cursor())
	}
	d.SetSels(nil, 0)
	if d.Cursor() != (buffer.Pos{Line: 2, Col: 3}) {
		t.Fatal("no selections changed the current ones")
	}
}

func TestInsertSpacesToTabLinesUpEachCursor(t *testing.T) {
	d := doc("ab\nabcde")
	d.SetCursor(buffer.Pos{Line: 0, Col: 2}, false)
	d.AddCursor(buffer.Pos{Line: 1, Col: 5})
	d.InsertSpacesToTab()
	if d.Line(0) != "ab  " || d.Line(1) != "abcde   " {
		t.Fatalf("lines %q %q", d.Line(0), d.Line(1))
	}
	d.Undo()
	if d.Line(0) != "ab" {
		t.Fatal("not one undo step")
	}
}

func TestDisplayColOfASCII(t *testing.T) {
	for _, s := range []string{"", "abc", "\tx", "ab\tc\t", "a\u0301b", "x世", "a\x01b"} {
		slow := 0
		for state, rest := -1, s; rest != ""; {
			var g string
			g, rest, _, state = uniseg.FirstGraphemeClusterInString(rest, state)
			slow = DefaultTabs.Advance(slow, g)
		}
		if got := DefaultTabs.DisplayCol(s, len(s)); got != slow {
			t.Errorf("%q: %d, want %d", s, got, slow)
		}
	}
}

// A document opened after its file was changed takes the change back as if
// it had been made in it, and makes it again.
func TestSeedHistory(t *testing.T) {
	d := New(buffer.FromString("one\nSum"))
	d.MarkSaved(d.Version())
	v := d.View(UnshownView)
	v.SetCursor(buffer.Pos{Line: 1, Col: 3}, false)
	if !d.SeedHistory(buffer.FromString("one\nTotal"), false) || d.Dirty() || !d.CanUndo() {
		t.Fatalf("seeding: dirty %v, undo %v", d.Dirty(), d.CanUndo())
	}
	if !v.Undo() || d.Text().String() != "one\nTotal" || !d.Dirty() {
		t.Fatalf("undo: %q", d.Text().String())
	}
	if !v.Redo() || d.Text().String() != "one\nSum" || d.Dirty() {
		t.Fatalf("redo: %q", d.Text().String())
	}
	if d.SeedHistory(buffer.FromString("x"), false) {
		t.Fatal("seeded under a step of its own")
	}
	if !d.SeedHistory(buffer.FromString("next"), true) || !v.Redo() || d.Text().String() != "next" {
		t.Fatalf("redo seeded: %q", d.Text().String())
	}
}
