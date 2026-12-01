package app

import (
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"
)

// tabRect is tab i's rect in the last frame.
func tabRect(t *testing.T, d *flatest.Driver[State], i int) layout.Rect {
	t.Helper()
	rs := tabRects(d.State())
	if i >= len(rs) {
		t.Fatalf("no tab %d in the frame", i)
	}
	return rs[i]
}

// Dragging a tab along the strip reorders the tabs as it passes the
// middle of its neighbours; a press without moving only opens it.
func TestDraggingATabReordersTheTabs(t *testing.T) {
	t.Parallel()
	d := flatest.Start(App(testState(t, copyFixture(t))), 120)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	for _, p := range []string{"long.txt", "README.md", ".gitignore"} {
		s.focus.Select(int(PaneTree))
		selectPath(t, d, p)
		d.Send(key(flatte.KeyEnter))
		d.Settle()
	}
	first, last := tabRect(t, d, 0), tabRect(t, d, 2)
	y := first.Y
	press := func(x int, a flatte.MouseAction) {
		d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: a})
		d.Settle()
	}
	press(first.X+1, flatte.MousePress)
	if got := tabPaths(s); got != "long.txt README.md .gitignore" || s.currentFile().path != "long.txt" {
		t.Fatalf("a press moved tabs: %q showing %q", got, s.currentFile().path)
	}
	press(last.X+last.W-1, flatte.MouseMotion) // past .gitignore's middle
	press(last.X+last.W-1, flatte.MouseRelease)
	if got := tabPaths(s); got != "README.md .gitignore long.txt" {
		t.Fatalf("dragged to the end: %q", got)
	}
	if s.currentFile().path != "long.txt" || s.tabIndex("long.txt") != 2 {
		t.Errorf("the dragged tab is not the shown one at its new place: %q", s.currentFile().path)
	}
	// Back to the front, then a motion after release moves nothing.
	end := tabRect(t, d, 2)
	d.Send(flatte.MouseEvent{X: end.X + 1, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Settle()
	d.Send(flatte.MouseEvent{X: tabRect(t, d, 0).X, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Settle()
	d.Send(flatte.MouseEvent{X: 0, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	d.Settle()
	if got := tabPaths(s); got != "long.txt README.md .gitignore" {
		t.Fatalf("dragged back to the front: %q", got)
	}
	d.Send(flatte.MouseEvent{X: last.X + last.W - 1, Y: y, Action: flatte.MouseMotion})
	d.Settle()
	if got := tabPaths(s); got != "long.txt README.md .gitignore" {
		t.Errorf("a motion with no button held moved a tab: %q", got)
	}
}
