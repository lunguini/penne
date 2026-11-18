package app

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
)

// The wheel over the files scrolls them and leaves the selection; a
// trackpad's fractions add up to rows.
func TestTreeWheelScrollsWithoutSelecting(t *testing.T) {
	root := t.TempDir()
	for i := range 120 {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("f%03d.txt", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d := flatest.Start(App(New(root)), 120)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	s.tree.MoveDown()
	selected := s.tree.CursorID()
	r := s.rects[idTreePane]
	wheel := func(b flatte.MouseButton, ev flatte.MouseEvent) {
		ev.Button, ev.Action, ev.Target = b, flatte.MousePress, idTreeBody
		d.Send(ev)
	}
	before := s.tree.Offset()
	wheel(flatte.MouseWheelDown, flatte.MouseEvent{X: r.X + 2, Y: r.Y + 2})
	if s.tree.Offset() == 0 || s.tree.CursorID() != selected {
		t.Fatalf("notch: offset %d (was %d) selection %q (was %q)", s.tree.Offset(), before, s.tree.CursorID(), selected)
	}
	off := s.tree.Offset()
	precise := flatte.MouseEvent{X: r.X + 2, Y: r.Y + 2, HasPrecise: true, Scroll: -0.4}
	wheel(flatte.MouseWheelUp, precise)
	if s.tree.Offset() != off {
		t.Fatal("0.4 of a row scrolled a whole row")
	}
	wheel(flatte.MouseWheelUp, precise)
	wheel(flatte.MouseWheelUp, precise)
	if s.tree.Offset() != off-1 || s.tree.CursorID() != selected {
		t.Fatalf("1.2 rows up: offset %d (want %d) selection %q", s.tree.Offset(), off-1, s.tree.CursorID())
	}
}
