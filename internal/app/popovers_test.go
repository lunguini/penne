package app

import (
	"testing"

	"github.com/lunguini/flatte"
)

// A popover closes on a press on the button that opened it, and on one
// outside it.
func TestPopoversCloseFromTheirButtonOrOutside(t *testing.T) {
	realBranches(t)
	root := branchWorkspace(t)
	d := openWorkspace(t, root, 140)
	s := d.State()
	press := func(x, y int) {
		d.Send(click(x, y))
		d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
		d.Settle()
	}
	outside := func() (int, int) {
		b := s.editorBody
		return b.X + b.W - 2, b.Y + b.H - 1
	}
	bx, by := textAt(t, d, "main ▾")
	press(bx, by)
	if !s.branches.open {
		t.Fatal("the branch button did not open its picker")
	}
	press(bx, by)
	if s.branches.open {
		t.Fatal("the branch button did not close its picker")
	}
	press(bx, by)
	press(outside())
	if s.branches.open {
		t.Fatal("a press outside did not close the branch picker")
	}

	d.Send(cmdChord('p'))
	d.Settle()
	if !s.quick.open {
		t.Fatal("quick open did not open")
	}
	press(outside())
	if s.quick.open {
		t.Fatal("a press outside did not close quick open")
	}
}
