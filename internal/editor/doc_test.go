package editor

import (
	"testing"

	"github.com/lunguini/penne/internal/buffer"
)

func doc(s string) Doc { return New(buffer.FromString(s)) }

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
	d.Left()
	d.Insert("c")
	d.Undo()
	if got := d.Text().String(); got != "ab" {
		t.Fatalf("undo after move+type = %q, want ab", got)
	}
}

func TestPasteIsOneStepAndNormalizesNewlines(t *testing.T) {
	d := doc("x")
	d.SetCursor(at(0, 1))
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
	d.End()
	d.Newline()
	if got := d.Text().String(); got != "\t  if x {\n\t  " || d.Cursor() != at(1, 3) {
		t.Fatalf("%q cursor %v", got, d.Cursor())
	}
	// Splitting inside the indent keeps only the indent before the cursor.
	d = doc("    x")
	d.SetCursor(at(0, 2))
	d.Newline()
	if got := d.Text().String(); got != "  \n    x" {
		t.Fatalf("split in indent: %q", got)
	}
}

func TestBackspaceAndDeleteByGrapheme(t *testing.T) {
	d := doc("ae\u0301👍🏽\nz") // e + combining acute, thumbs-up + skin tone
	d.SetCursor(at(0, len("ae\u0301👍🏽")))
	d.Backspace()
	if got := d.Line(0); got != "ae\u0301" {
		t.Fatalf("backspace split an emoji sequence: %q", got)
	}
	d.Backspace()
	if got := d.Line(0); got != "a" {
		t.Fatalf("backspace split a combining mark: %q", got)
	}
	d.End()
	d.Delete() // joins with the next line
	if got := d.Text().String(); got != "az" {
		t.Fatalf("delete at line end: %q", got)
	}
	d.SetCursor(at(0, 0))
	if _, ok := d.Backspace(); ok {
		t.Fatal("backspace at start of text")
	}
	d.SetCursor(at(0, 2))
	if _, ok := d.Delete(); ok {
		t.Fatal("delete at end of text")
	}
	d.SetCursor(at(0, 0))
	d.Delete()
	d.Delete()
	d.Undo()
	if d.Text().String() != "az" {
		t.Fatal("consecutive deletes are not one undo step")
	}
}

func TestHorizontalMovement(t *testing.T) {
	d := doc("a👍🏽\nb")
	d.Right()
	d.Right()
	if d.Cursor() != at(0, len("a👍🏽")) {
		t.Fatalf("right over emoji: %v", d.Cursor())
	}
	d.Right()
	if d.Cursor() != at(1, 0) {
		t.Fatalf("right across line end: %v", d.Cursor())
	}
	d.Left()
	d.Left()
	if d.Cursor() != at(0, 1) {
		t.Fatalf("left over emoji: %v", d.Cursor())
	}
	d.SetCursor(at(1, 1))
	d.Right()
	if d.Cursor() != at(1, 1) {
		t.Fatal("right past end of text moved")
	}
}

func TestHomeTogglesAndEnd(t *testing.T) {
	d := doc("    code")
	d.End()
	d.Home()
	if d.Cursor() != at(0, 4) {
		t.Fatalf("home → %v, want first non-blank", d.Cursor())
	}
	d.Home()
	if d.Cursor() != at(0, 0) {
		t.Fatalf("second home → %v, want line start", d.Cursor())
	}
	d.Home()
	if d.Cursor() != at(0, 4) {
		t.Fatal("third home does not toggle back")
	}
}

func TestVerticalKeepsDisplayGoal(t *testing.T) {
	// Display columns: "\tx" puts x at 4; "世界abc" has a at 4.
	d := doc("abcdefgh\n\tx\nab\n世界abc")
	d.SetCursor(at(0, 5)) // display col 5
	d.Vertical(1)
	if d.Cursor() != at(1, 2) { // past "x" at col 4..5 → end of line
		t.Fatalf("down onto tab line: %v", d.Cursor())
	}
	d.Vertical(1)
	if d.Cursor() != at(2, 2) { // short line: its end
		t.Fatalf("down onto short line: %v", d.Cursor())
	}
	d.Vertical(1)
	if d.Cursor() != at(3, len("世界a")) { // goal 5 survives the short line
		t.Fatalf("down onto wide line: %v", d.Cursor())
	}
	d.Vertical(5)
	if d.Cursor() != at(3, len("世界abc")) {
		t.Fatalf("down past last line: %v", d.Cursor())
	}
	d.Vertical(-10)
	if d.Cursor() != at(0, 0) {
		t.Fatalf("up past first line: %v", d.Cursor())
	}
}

func TestDisplayColAndColAt(t *testing.T) {
	cases := []struct {
		line   string
		col    int
		dc     int
		atBack int // ColAt(line, dc)
	}{
		{"abc", 2, 2, 2},
		{"\tx", 1, 4, 1},
		{"a\tb", 2, 4, 2},
		{"世x", len("世"), 2, len("世")},
		{"e\u0301x", len("e\u0301"), 1, len("e\u0301")},
	}
	for _, c := range cases {
		if got := DisplayCol(c.line, c.col); got != c.dc {
			t.Errorf("DisplayCol(%q,%d) = %d, want %d", c.line, c.col, got, c.dc)
		}
		if got := ColAt(c.line, c.dc); got != c.atBack {
			t.Errorf("ColAt(%q,%d) = %d, want %d", c.line, c.dc, got, c.atBack)
		}
	}
	if got := ColAt("世x", 1); got != 0 { // inside a wide char: do not split it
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
