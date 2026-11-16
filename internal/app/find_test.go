package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
)

func TestFindIncrementalStepAndStatus(t *testing.T) {
	d, _ := editing(t, "long.txt") // "line 1" … "line 60"
	s := d.State()
	d.Send(cmdKey('f'))
	if !s.find.open || !s.find.focused {
		t.Fatal("⌘F did not open a focused bar")
	}
	typeText(d, "line 2")
	// "line 2", "line 20".."line 29": 11 matches; the first is selected.
	if got := s.findStatus(); got != "1 of 11" {
		t.Fatalf("status = %q", got)
	}
	if got := s.file.doc.SelectedText(); got != "line 2" || s.file.doc.Cursor().Line != 1 {
		t.Fatalf("selected %q at %v", got, s.file.doc.Cursor())
	}
	d.Send(key(flatte.KeyEnter))
	if s.file.doc.Cursor().Line != 19 || s.findStatus() != "2 of 11" {
		t.Fatalf("enter → line %d, %q", s.file.doc.Cursor().Line, s.findStatus())
	}
	d.Send(shift(flatte.KeyEnter))
	d.Send(shift(flatte.KeyEnter)) // wraps to the last
	if s.file.doc.Cursor().Line != 28 || s.findStatus() != "11 of 11" {
		t.Fatalf("shift-enter wrap → line %d, %q", s.file.doc.Cursor().Line, s.findStatus())
	}
	if !strings.Contains(frameText(d.Frame()), "11 of 11") {
		t.Fatalf("bar not drawn:\n%s", frameText(d.Frame()))
	}
	// Esc closes the bar and keeps the match selected; ⌘G still steps.
	d.Send(key(flatte.KeyEscape))
	if s.find.open || s.file.doc.SelectedText() != "line 2" || s.file.doc.Cursor().Line != 28 || s.focused() != PaneEditor {
		t.Fatalf("esc: open=%v selected=%q at %v", s.find.open, s.file.doc.SelectedText(), s.file.doc.Cursor())
	}
	d.Send(cmdKey('g')) // wraps to the first match
	if s.file.doc.SelectedText() != "line 2" || s.file.doc.Cursor().Line != 1 {
		t.Fatalf("⌘G after close → %q at %v", s.file.doc.SelectedText(), s.file.doc.Cursor())
	}
}

func TestFindSeedsTogglesAndErrors(t *testing.T) {
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	d.Send(cmdKey('d')) // selects "package"
	d.Send(cmdKey('f'))
	if s.find.query.Value != "package" {
		t.Fatalf("seed = %q", s.find.query.Value)
	}
	typeText(d, "MAIN") // replaces the seeded (selected) query
	if s.find.query.Value != "MAIN" || s.findStatus() != "1 of 2" {
		t.Fatalf("case-insensitive: %q %q", s.find.query.Value, s.findStatus())
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'c', Mod: flatte.ModAlt | flatte.ModSuper})
	if !s.find.opts.Case || s.findStatus() != "No results" {
		t.Fatalf("⌥⌘C: case=%v %q", s.find.opts.Case, s.findStatus())
	}
	s.findMouse(flatte.MouseEvent{Target: idFindCase, Button: flatte.MouseLeft, Action: flatte.MousePress}, flatte.Effects[State]{})
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'r', Mod: flatte.ModAlt | flatte.ModSuper})
	d.Send(cmdKey('a'))
	typeText(d, "(")
	if s.findStatus() != "Invalid pattern" {
		t.Fatalf("bad regex status = %q", s.findStatus())
	}
	if !strings.Contains(frameText(d.Frame()), "Invalid pattern") {
		t.Fatal("error not shown")
	}
}

func TestReplaceOneAndAll(t *testing.T) {
	d, _ := editing(t, "long.txt")
	s := d.State()
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'f', Mod: flatte.ModAlt | flatte.ModSuper})
	if !s.find.replacing {
		t.Fatal("⌥⌘F did not show replace")
	}
	typeText(d, "line 1")
	d.Send(key(flatte.KeyTab))
	typeText(d, "row 1")
	d.Send(key(flatte.KeyEnter)) // replaces the selected first match, selects the next
	if s.file.doc.Line(0) != "row 1" || s.file.doc.SelectedText() != "line 1" || s.file.doc.Cursor().Line != 9 {
		t.Fatalf("replace one: line0=%q selected=%q at %v", s.file.doc.Line(0), s.file.doc.SelectedText(), s.file.doc.Cursor())
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModSuper}) // replace all
	for _, i := range []int{9, 10, 18} {
		if got := s.file.doc.Line(i); !strings.HasPrefix(got, "row 1") {
			t.Fatalf("line %d = %q after replace all", i, got)
		}
	}
	if s.findStatus() != "No results" || !strings.Contains(frameText(d.Frame()), "Replaced 10") {
		t.Fatalf("after replace all: %q\n%s", s.findStatus(), frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyEscape))
	d.Send(cmdKey('z')) // replace all is one undo step
	if got := s.file.doc.Line(9); got != "line 10" {
		t.Fatalf("undo replace all: line 9 = %q", got)
	}
}

func TestFindTracksEditsAndHighlights(t *testing.T) {
	d, _ := editing(t, "long.txt")
	s := d.State()
	d.Send(cmdKey('f'))
	typeText(d, "line 5")
	if s.findStatus() != "1 of 11" {
		t.Fatalf("status = %q", s.findStatus())
	}
	// Edit the code with the bar open: matches follow the new text.
	s.find.focused = false
	s.file.doc.SetCursor(buffer.Pos{Line: 4}, false)
	d.Send(key(flatte.KeyDelete))
	if got := s.findStatus(); !strings.HasSuffix(got, "10 results") && !strings.HasSuffix(got, "of 10") {
		t.Fatalf("after deleting a match's first letter: %q", got)
	}
	// Visible matches are marked on their lines.
	ls := s.lineSelections(0, 60, false)
	if len(ls[49].marks) != 1 || ls[49].marks[0] != [2]int{0, 6} {
		t.Fatalf("line 50 marks = %v", ls[49].marks)
	}
	if len(ls[4].marks) != 0 {
		t.Fatalf("edited line still marked: %v", ls[4].marks)
	}
}
