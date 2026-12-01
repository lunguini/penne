package app

import (
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"
)

// dragTo presses a tab and moves to x, y without releasing.
func dragTo(t *testing.T, d *flatest.Driver[State], tab layout.Rect, x, y int) {
	t.Helper()
	d.Send(flatte.MouseEvent{X: tab.X + 1, Y: tab.Y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Settle()
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Settle()
}

// A drop zone does not flicker at its threshold: once the pointer is in a
// pane's right edge, a cell or two back and forth across the 25% line keeps
// the right split; only clearly inside the pane becomes a drop into it.
func TestTabDropZoneDoesNotFlickerAtTheEdge(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n", "c.txt": "c\n"})
	d := launch(t, root)
	d.Resize(160, 50)
	openAll(t, d, "a.txt", "b.txt", "c.txt")
	s := d.State()
	d.Send(cmdChord('\\')) // pane 0: a b c; pane 1: a clone
	d.Send(cmdChord('1'))
	d.Settle()
	tab := tabRects(s)[1]
	right := s.splitRects[splitBoxPrefix+"r.1"]
	y := right.Y + right.H/2
	dragTo(t, d, tab, right.X+right.W-4, y)
	if s.drop.zone != dropRight || s.drop.pane != 1 {
		t.Fatalf("near the pane's right edge: %+v, want the right edge of pane 1", s.drop)
	}
	d.Send(flatte.MouseEvent{X: right.X + right.W - 11, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Settle()
	if s.drop.zone != dropRight {
		t.Fatalf("one cell past the threshold the zone flickered to %v", s.drop.zone)
	}
	d.Send(flatte.MouseEvent{X: right.X + right.W - 16, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Settle()
	if s.drop.zone != dropInto || s.drop.pane != 1 {
		t.Fatalf("clearly inside the pane: %+v, want into pane 1", s.drop)
	}
	d.Send(flatte.MouseEvent{X: right.X + right.W - 16, Y: y, Action: flatte.MouseRelease})
	d.Settle()
}

// A drag stays on the tab strip until the pointer is clearly off it: a cell
// above the strip is still the strip (an insertion slot), not a pane zone.
func TestTabDropStaysOnTheStripNearItsEdge(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n", "c.txt": "c\n"})
	d := launch(t, root)
	d.Resize(160, 50)
	openAll(t, d, "a.txt", "b.txt", "c.txt")
	s := d.State()
	d.Settle()
	strip := s.rects[idTabs]
	tab := tabRects(s)[0]
	if strip.H <= 0 {
		t.Fatalf("no strip: %+v", strip)
	}
	dragTo(t, d, tab, tab.X+3, tab.Y) // on the strip: an insertion slot
	if s.drop.zone != dropStrip {
		t.Fatalf("on the strip: %+v", s.drop)
	}
	insertLine := func() bool { // the strip's own, laid out in this frame
		_, ok := layout.Compose(View(s, flatte.RenderContext{Width: 160, Height: 50}).Root, 160, 50).Rects[idTabs+".insert"]
		return ok
	}
	if !insertLine() {
		t.Fatal("no insertion line in the strip")
	}
	d.Send(flatte.MouseEvent{X: tab.X + 1, Y: strip.Y - 1, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Settle()
	if s.drop.zone != dropStrip {
		t.Fatalf("a cell above the strip left it for %v", s.drop.zone)
	}
	d.Send(flatte.MouseEvent{X: tab.X + 1, Y: strip.Y + 1, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Settle()
	if s.drop.zone != dropStrip {
		t.Fatalf("back over the strip: %v", s.drop.zone)
	}
	d.Send(flatte.MouseEvent{X: tab.X + 1, Y: strip.Y - 4, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Settle()
	if s.drop.zone == dropStrip {
		t.Fatalf("four cells above the strip is still the strip: %+v", s.drop)
	}
	if insertLine() {
		t.Fatal("the insertion line stayed after leaving the strip")
	}
	d.Send(flatte.MouseEvent{X: tab.X + 1, Y: strip.Y - 4, Action: flatte.MouseRelease})
	d.Settle()
}

// The insertion slot follows the pointer without waiting for the next
// layout: after a move the tab rects are still the ones the drag began with.
func TestTabDropSlotFollowsWithoutAFrame(t *testing.T) {
	t.Parallel()
	d := launch(t, restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n", "c.txt": "c\n"}))
	d.Resize(160, 50)
	openAll(t, d, "a.txt", "b.txt", "c.txt")
	s := d.State()
	d.Settle()
	r := tabRects(s)
	if len(r) != 3 {
		t.Fatalf("tabs: %s", tabPaths(s))
	}
	y := r[0].Y
	sendMouse(s, flatte.MouseEvent{Target: tabPrefix + "0", TargetRect: r[0], X: r[0].X + 1, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	sendMouse(s, flatte.MouseEvent{X: r[2].X + r[2].W - 1, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	sendMouse(s, flatte.MouseEvent{X: r[0].X, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	sendMouse(s, flatte.MouseEvent{X: r[0].X, Y: y, Action: flatte.MouseRelease})
	if got := tabPaths(s); got != "a.txt b.txt c.txt" {
		t.Fatalf("the slot waited for a layout: %s", got)
	}
}

// The target does not jump between two panes that share a border: a cell
// either side of it keeps the pane the pointer entered.
func TestTabDropKeepsItsPaneAtTheBorder(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n", "c.txt": "c\n"})
	d := launch(t, root)
	d.Resize(160, 50)
	openAll(t, d, "a.txt", "b.txt", "c.txt")
	s := d.State()
	d.Send(cmdChord('\\'))
	d.Send(cmdChord('1'))
	d.Settle()
	tab := tabRects(s)[1]
	right := s.splitRects[splitBoxPrefix+"r.1"]
	y := right.Y + right.H/2
	dragTo(t, d, tab, right.X+1, y)
	if s.drop.pane != 1 || s.drop.zone != dropLeft {
		t.Fatalf("at the left edge of pane 1: %+v", s.drop)
	}
	d.Send(flatte.MouseEvent{X: right.X - 2, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Settle()
	if s.drop.pane != 1 || s.drop.zone != dropLeft {
		t.Fatalf("a cell into pane 0 moved the target: %+v", s.drop)
	}
	d.Send(flatte.MouseEvent{X: right.X - 2, Y: y, Action: flatte.MouseRelease})
	d.Settle()
}

// Esc cancels a drag: the tab stays where it was and nothing is dropped on
// release.
func TestEscCancelsATabDrag(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n", "c.txt": "c\n"})
	d := launch(t, root)
	d.Resize(160, 50)
	openAll(t, d, "a.txt", "b.txt", "c.txt")
	s := d.State()
	area := s.splitRects[splitBoxPrefix+"r"]
	tab := tabRects(s)[1]
	dragTo(t, d, tab, area.X+area.W-2, area.Y+area.H/2)
	if s.drop.zone == dropNone {
		t.Fatal("the drag did not reach a split zone")
	}
	d.Send(key(flatte.KeyEscape))
	d.Settle()
	if s.tabDrag.hold.held || s.drop.zone != dropNone {
		t.Fatalf("Esc left the drag: hold=%+v drop=%+v", s.tabDrag.hold, s.drop)
	}
	d.Send(flatte.MouseEvent{X: area.X + area.W - 2, Y: area.Y + area.H/2, Action: flatte.MouseRelease})
	d.Settle()
	if got := tabPaths(s); got != "a.txt b.txt c.txt" || s.split() {
		t.Fatalf("release after Esc dropped: %q split %v", got, s.split())
	}
}

// A tab dropped on another pane's tab strip is inserted at the slot under
// the pointer, not appended and not split off into a new pane.
func TestTabDroppedOnAnotherStripInsertsThere(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n", "c.txt": "c\n", "d.txt": "d\n"})
	d := launch(t, root)
	d.Resize(180, 50)
	openAll(t, d, "a.txt", "b.txt", "c.txt")
	s := d.State()
	d.Send(cmdChord('\\')) // pane 1: c.txt
	d.Settle()
	d.Send(cmdChord('2'))
	d.Settle()
	if s.pane != 1 {
		t.Fatalf("pane %d", s.pane)
	}
	openAll(t, d, "d.txt") // pane 1: c d
	d.Send(cmdChord('1'))
	d.Settle()
	if len(s.panes) != 2 || len(s.panes[1].tabs) != 2 {
		t.Fatalf("panes %d, pane 1 tabs %+v", len(s.panes), s.panes[1].tabs)
	}
	tab := tabRects(s)[1] // b.txt
	c := s.rects[paneID(1)+tabPrefix+"0"]
	dd := s.rects[paneID(1)+tabPrefix+"1"]
	x, y := (c.X+c.W+dd.X)/2, c.Y // between c.txt and d.txt
	dragTo(t, d, tab, x, y)
	if s.drop.zone != dropStrip || s.drop.pane != 1 || s.drop.slot != 1 {
		t.Fatalf("between the tabs: %+v", s.drop)
	}
	d.Send(flatte.MouseEvent{X: x, Y: y, Action: flatte.MouseRelease})
	d.Settle()
	if len(s.panes) != 2 {
		t.Fatalf("dropping on a strip split: %d panes", len(s.panes))
	}
	if got := tabPathsOf(s, 1); got != "c.txt b.txt d.txt" {
		t.Fatalf("pane 1 tabs: %s", got)
	}
	if got := tabPathsOf(s, 0); got != "a.txt c.txt" {
		t.Fatalf("pane 0 tabs: %s", got)
	}
}

// tabPathsOf is a pane's tab paths, as tabPaths is the active pane's.
func tabPathsOf(s *State, p int) string {
	var out []string
	for _, tb := range s.panes[p].tabs {
		if tb.preview {
			out = append(out, "("+tb.path+")")
		} else {
			out = append(out, tb.path)
		}
	}
	return strings.Join(out, " ")
}

// A split preview waits for the pointer to rest in its zone, and a new zone
// restarts the wait.
func TestTabDropPreviewSettles(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n", "c.txt": "c\n"})
	d := launch(t, root)
	d.Resize(160, 50)
	openAll(t, d, "a.txt", "b.txt", "c.txt")
	s := d.State()
	d.Send(cmdChord('\\'))
	d.Send(cmdChord('1'))
	d.Settle()
	tab := tabRects(s)[1]
	right := s.splitRects[splitBoxPrefix+"r.1"]
	y := right.Y + right.H/2
	dragTo(t, d, tab, right.X+right.W-4, y)
	if s.drop.zone != dropRight {
		t.Fatalf("zone %+v", s.drop)
	}
	if s.drop.settled {
		t.Fatal("the split preview showed before the pointer rested")
	}
	d.Advance(dropSettle + time.Millisecond)
	if !s.drop.settled {
		t.Fatal("the split preview never settled")
	}
	// Into the pane is another zone: the wait starts again.
	d.Send(flatte.MouseEvent{X: right.X + right.W - 16, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Settle()
	if s.drop.zone != dropInto || s.drop.settled {
		t.Fatalf("a new zone kept the preview: %+v", s.drop)
	}
	d.Advance(dropSettle + time.Millisecond)
	if !s.drop.settled {
		t.Fatal("the second zone did not settle")
	}
	d.Send(flatte.MouseEvent{X: right.X + right.W - 16, Y: y, Action: flatte.MouseRelease})
	d.Settle()
}

// An insertion line in a strip needs no wait.
func TestTabDropStripIsImmediate(t *testing.T) {
	t.Parallel()
	d := launch(t, restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"}))
	d.Resize(160, 50)
	openAll(t, d, "a.txt", "b.txt")
	s := d.State()
	d.Settle()
	tab := tabRects(s)[0]
	dragTo(t, d, tab, tab.X+3, tab.Y)
	if s.drop.zone != dropStrip || !s.drop.settled {
		t.Fatalf("slot %+v", s.drop)
	}
	d.Send(flatte.MouseEvent{X: tab.X + 3, Y: tab.Y, Action: flatte.MouseRelease})
	d.Settle()
}

// A held tab asks for the pointing hand, and the closed hand once it moves:
// a window shows what is being dragged, during the drag too.
func TestTabDragShowsTheClosedHand(t *testing.T) {
	t.Parallel()
	d := launch(t, restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"}))
	d.Resize(160, 50)
	openAll(t, d, "a.txt", "b.txt")
	s := d.State()
	d.Settle()
	tab := tabRects(s)[0]
	d.Send(flatte.MouseEvent{X: tab.X + 1, Y: tab.Y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Settle()
	if got := View(s, flatte.RenderContext{Width: 160, Height: 50}).Pointer; got != flatte.PointerShapeHand {
		t.Fatalf("pointer while held: %v", got)
	}
	d.Send(flatte.MouseEvent{X: tab.X + 1, Y: tab.Y, Action: flatte.MouseRelease})
	d.Settle()
	dragTo(t, d, tab, tab.X+3, tab.Y)
	if got := View(s, flatte.RenderContext{Width: 160, Height: 50}).Pointer; got != flatte.PointerShapeGrabbing {
		t.Fatalf("pointer while dragging: %v", got)
	}
	d.Send(flatte.MouseEvent{X: tab.X + 3, Y: tab.Y, Action: flatte.MouseRelease})
	d.Settle()
	if got := View(s, flatte.RenderContext{Width: 160, Height: 50}).Pointer; got != flatte.PointerShapeDefault {
		t.Fatalf("pointer after the drag: %v", got)
	}
}

// The ghost shows the tab's icon beside its name, as the strip does.
func TestTabDragGhostShowsTheIcon(t *testing.T) {
	t.Parallel()
	s := testScannedState(t, copyFixture(t), "README.md")
	s.ShowTabDragForSnapshot("ghost")
	ghost := s.dragGhost(true, darkPalette())
	if ghost == nil {
		t.Fatal("no ghost")
	}
	scene := layout.LayoutScene(ghost, 800, 400, layout.Metrics{Column: 8, Line: 16, Step: 8, Border: 1, DefaultPadding: true})
	for _, op := range scene.Ops {
		if icon, ok := op.(layout.IconOp); ok && icon.Name == s.tabIcon(s.activeTabs()[s.tabDrag.at]) && icon.Rect.W > 0 {
			return
		}
	}
	t.Fatalf("no icon in the ghost: %+v", scene.Ops)
}
