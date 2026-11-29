package app

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"
)

// The wheel over the files scrolls them and leaves the selection; a
// trackpad's fractions add up to rows.
func TestTreeWheelScrollsWithoutSelecting(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for i := range 120 {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("f%03d.txt", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d := flatest.Start(App(testState(t, root)), 120)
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

// findScroll is the layout.Scroll with id in n's tree.
func findScroll(n layout.Node, id string) *layout.Scroll {
	if sc, ok := n.(layout.Scroll); ok && sc.ID == id {
		return &sc
	}
	if p, ok := n.(interface{ GetChildren() []layout.Node }); ok {
		for _, c := range p.GetChildren() {
			if sc := findScroll(c, id); sc != nil {
				return sc
			}
		}
	}
	return nil
}

// In a window a trackpad glides the tree's rows by points; at the end
// they stop flush.
func TestTreeGlidesInAWindow(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for i := range 40 {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("f%03d.txt", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s := testScannedState(t, root, "")
	s.line, s.treeRows, s.treeRowPts = 17, 10, 24
	s.tree.SetHeight(10)
	pad := func(lines float64) {
		s.scrollTree(flatte.MouseEvent{Button: flatte.MouseWheelDown, HasPrecise: true, Scroll: lines})
	}
	pad(0.5)
	pad(0.75)
	if s.tree.Offset() != 1 || s.treeFrac != 0.25 {
		t.Fatalf("offset %d + %v, want 1 + 0.25", s.tree.Offset(), s.treeFrac)
	}
	sc := findScroll(View(s, flatte.RenderContext{Width: 120, Height: 40, Graphical: true}).Root, idTreeRows)
	if sc == nil || sc.OffsetPoints != 6 {
		t.Fatalf("rows drawn %+v, want 6pt (a quarter row) up", sc)
	}
	pad(1000)
	if s.treeFrac != 0 || !s.treeAtEnd() {
		t.Fatalf("end: offset %d + %v", s.tree.Offset(), s.treeFrac)
	}
	pad(-0.5)
	if s.treeFrac != 0.5 {
		t.Fatalf("back from the end: + %v", s.treeFrac)
	}
	pad(-1000)
	if s.tree.Offset() != 0 || s.treeFrac != 0 {
		t.Fatalf("top: offset %d + %v", s.tree.Offset(), s.treeFrac)
	}
}
