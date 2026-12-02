package editor

import (
	"slices"
	"testing"
)

// Marks move with the view's edits: a growing mark takes what is typed at
// its edges (the tab stop being filled), the others move past it; undo
// moves them back.
func TestMarksMoveWithEdits(t *testing.T) {
	t.Parallel()
	d := doc("f(a, b)")
	d.SetMarks([]Mark{
		{From: at(0, 2), To: at(0, 3), Grow: true}, // a
		{From: at(0, 5), To: at(0, 6)},             // b
		{From: at(0, 7), To: at(0, 7)},             // the end
	})
	d.Select(at(0, 2), at(0, 3))
	d.Insert("x")
	d.Insert("y")
	want := []Mark{{From: at(0, 2), To: at(0, 4), Grow: true}, {From: at(0, 6), To: at(0, 7)}, {From: at(0, 8), To: at(0, 8)}}
	if got := d.Marks(); !slices.Equal(got, want) {
		t.Fatalf("after typing over the first: %v, want %v", got, want)
	}
	d.Backspace()
	d.Backspace()
	want = []Mark{{From: at(0, 2), To: at(0, 2), Grow: true}, {From: at(0, 4), To: at(0, 5)}, {From: at(0, 6), To: at(0, 6)}}
	if got := d.Marks(); !slices.Equal(got, want) {
		t.Fatalf("after deleting it: %v, want %v", got, want)
	}
	// An empty growing mark takes text typed at it; an empty other one
	// there moves on.
	d.SetMarks([]Mark{{From: at(0, 2), To: at(0, 2), Grow: true}, {From: at(0, 2), To: at(0, 2)}})
	d.Insert("z")
	want = []Mark{{From: at(0, 2), To: at(0, 3), Grow: true}, {From: at(0, 3), To: at(0, 3)}}
	if got := d.Marks(); !slices.Equal(got, want) {
		t.Fatalf("typed at an empty mark: %v, want %v", got, want)
	}
	d.Undo()
	want = []Mark{{From: at(0, 2), To: at(0, 2), Grow: true}, {From: at(0, 2), To: at(0, 2)}}
	if got := d.Marks(); !slices.Equal(got, want) {
		t.Fatalf("after undo: %v, want %v", got, want)
	}
	d.SetMarks(nil)
	if got := d.Marks(); len(got) != 0 {
		t.Fatalf("cleared: %v", got)
	}
}

// SelectMarks selects the marks given, linked: typing replaces each.
func TestSelectMarksLinksThem(t *testing.T) {
	t.Parallel()
	d := doc("for i := 0; i < n; i++")
	d.SetMarks([]Mark{{From: at(0, 4), To: at(0, 5)}, {From: at(0, 12), To: at(0, 13)}, {From: at(0, 16), To: at(0, 17)}, {From: at(0, 19), To: at(0, 20)}})
	d.SelectMarks([]int{0, 1, 3})
	if got := d.SelectedTexts(); !slices.Equal(got, []string{"i", "i", "i"}) || d.Cursor() != at(0, 5) {
		t.Fatalf("selected %q, cursor %v", got, d.Cursor())
	}
	d.Insert("j")
	d.Insert("k")
	if got := d.Line(0); got != "for jk := 0; jk < n; jk++" {
		t.Fatalf("typed: %q", got)
	}
	want := []Mark{{From: at(0, 4), To: at(0, 6), Grow: true}, {From: at(0, 13), To: at(0, 15), Grow: true}, {From: at(0, 18), To: at(0, 19)}, {From: at(0, 21), To: at(0, 23), Grow: true}}
	if got := d.Marks(); !slices.Equal(got, want) {
		t.Fatalf("marks %v, want %v", got, want)
	}
	d.SelectMarks([]int{2})
	if got := d.SelectedText(); got != "n" || d.Multi() {
		t.Fatalf("second stop: %q, multi %v", got, d.Multi())
	}
	d.SelectMarks([]int{9})
	if got := d.SelectedText(); got != "n" {
		t.Fatalf("an index out of range changed the selection: %q", got)
	}
}
