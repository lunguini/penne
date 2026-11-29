package app

import (
	"testing"

	"github.com/lunguini/flatte"
)

// The scroll bar sits right of the code: a press scrolls the view there,
// holding it follows the pointer (even off the bar), and the cursor stays.
func TestEditorScrollBar(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt") // 60 lines, more than the view shows
	s := d.State()
	r, ok := s.rects[idEditorBar]
	if !ok || r.H <= 0 || r.X <= s.editorBody.X {
		t.Fatalf("no scroll bar right of the code: bar %+v body %+v", r, s.editorBody)
	}
	maxScroll := s.currentFile().doc.Lines() - s.editorRows
	if maxScroll <= 0 {
		t.Fatalf("fixture fits the view (%d rows)", s.editorRows)
	}
	cursor := s.currentFile().doc.Cursor()

	d.Send(flatte.MouseEvent{X: r.X, Y: r.Y + r.H - 1, Button: flatte.MouseLeft, Action: flatte.MousePress})
	if s.activePane().scroll != maxScroll {
		t.Fatalf("press at the bottom: scroll %d, want %d", s.activePane().scroll, maxScroll)
	}
	d.Send(flatte.MouseEvent{X: r.X - 30, Y: r.Y - 5, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	if s.activePane().scroll != 0 {
		t.Fatalf("drag above the bar: scroll %d, want 0", s.activePane().scroll)
	}
	d.Send(flatte.MouseEvent{X: r.X, Y: r.Y + r.H/2, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	if mid := s.activePane().scroll; mid <= 0 || mid >= maxScroll {
		t.Fatalf("drag to the middle: scroll %d of %d", mid, maxScroll)
	}
	d.Send(flatte.MouseEvent{X: r.X, Y: r.Y + r.H/2, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	before := s.activePane().scroll
	d.Send(flatte.MouseEvent{X: r.X, Y: r.Y, Action: flatte.MouseMotion})
	if s.activePane().scroll != before {
		t.Fatal("the bar still followed the pointer after release")
	}
	if s.currentFile().doc.Cursor() != cursor || s.codeDrag.held {
		t.Fatalf("the bar moved the cursor (%v → %v) or started a selection", cursor, s.currentFile().doc.Cursor())
	}

	d.Send(flatte.MouseEvent{X: r.X, Y: r.Y, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
	if s.activePane().scroll != min(before+wheelLines, maxScroll) {
		t.Fatalf("wheel over the bar: scroll %d", s.activePane().scroll)
	}
}

// A file the view holds has a bar with no thumb, and pressing it does
// nothing.
func TestEditorScrollBarWhenTheFileFits(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	s := d.State()
	if s.currentFile().doc.Lines() >= s.editorRows {
		t.Skip("fixture longer than the view")
	}
	if _, _, ok := s.editorBar().Thumb(s.rects[idEditorBar].H); ok {
		t.Fatal("thumb shown for a file that fits")
	}
	r := s.rects[idEditorBar]
	d.Send(flatte.MouseEvent{X: r.X, Y: r.Y + r.H - 1, Button: flatte.MouseLeft, Action: flatte.MousePress})
	if s.activePane().scroll != 0 {
		t.Fatalf("scroll %d for a file that fits", s.activePane().scroll)
	}
}
