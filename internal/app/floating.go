package app

import (
	"math"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
)

// A floating panel is an overlay the user moves by its header and resizes
// from any edge or corner, as a window inside Penne's. floating keeps
// where it was put and the drag; floatNode draws its frame. The panel's
// own handlers call press before anything else, and floatHold gives a drag
// the pointer until the button is let go. A terminal shows the panel where
// it opens by default.

// floatPlace is where a floating panel is: its top left and its size, in
// columns and lines, fractional. The zero place is its default.
type floatPlace struct{ x, y, w, h float64 }

// floatRoom is what a panel is placed in: the frame, less the top lines it
// stays under (the title bar), the least size the panel needs, and the most
// it opens at. All in columns and lines.
type floatRoom struct {
	w, h, top  float64
	minW, minH float64
	maxW, maxH float64
}

// initial is where a panel opens: about two thirds of the frame across and
// three quarters down, in the middle.
func (r floatRoom) initial() floatPlace {
	p := floatPlace{w: min(r.w*2/3, r.maxW), h: min(r.h*3/4, r.maxH)}
	p.w, p.h = r.size(p.w, p.h)
	p.x, p.y = (r.w-p.w)/2, r.top+(r.h-r.top-p.h)/2
	return p
}

// size is w by h as the room allows: no less than the panel needs, no more
// than there is.
func (r floatRoom) size(w, h float64) (float64, float64) {
	return min(max(w, r.minW), r.w), min(max(h, r.minH), r.h-r.top)
}

// fit is p inside the room: a place kept in a larger frame gives way to a
// smaller one, whole and in view.
func (r floatRoom) fit(p floatPlace) floatPlace {
	p.w, p.h = r.size(p.w, p.h)
	p.x, p.y = min(max(p.x, 0), r.w-p.w), min(max(p.y, r.top), r.h-p.h)
	return p
}

// floating is where a panel was put, and the drag that moves or resizes it.
type floating struct {
	kept floatPlace // zero: the default
	was  floatPlace // the place a double-click on the header left for the default
	drag floatDrag
}

// floatDrag is an edge or the header held: which way each axis moves (-1
// the left or top edge, 1 the right or bottom one, both 0 the header), and
// the place it started from.
type floatDrag struct {
	hold   pointerHold
	dx, dy int
	start  floatPlace
}

// floatDragThreshold is under a cell: a panel follows the pointer at once,
// and a double-click's jitter moves nothing.
const floatDragThreshold = 0.4

// place is where the panel shows in r.
func (f *floating) place(r floatRoom) floatPlace {
	if f.kept == (floatPlace{}) {
		return r.initial()
	}
	return r.fit(f.kept)
}

// press starts a drag when m is on panel id's edges or header; a
// double-click on the header goes to the default place, and back. It
// reports whether it took the press, and whether the place changed.
func (f *floating) press(id string, m flatte.MouseEvent, r floatRoom) (took, changed bool) {
	dx, dy, ok := floatEdge(id, m.Target)
	if !ok {
		return false, false
	}
	if dx == 0 && dy == 0 && m.Clicks == 2 {
		f.drag = floatDrag{}
		f.kept, f.was = f.was, f.kept
		return true, f.kept != f.was
	}
	f.drag = floatDrag{dx: dx, dy: dy, start: f.place(r)}
	f.drag.hold.press(m, floatDragThreshold)
	return true, false
}

// move follows the pointer: the held edges go with it, the others stay.
func (f *floating) move(m flatte.MouseEvent, r floatRoom) {
	d := &f.drag
	if !d.hold.move(m) {
		return
	}
	x, y := m.Point()
	x, y = x-d.hold.originX, y-d.hold.originY
	p := d.start
	if d.dx == 0 && d.dy == 0 {
		p.x, p.y = p.x+x, p.y+y
	} else {
		p.x, p.w = pullEdge(p.x, p.w, x, d.dx, 0, r.w, r.minW)
		p.y, p.h = pullEdge(p.y, p.h, y, d.dy, r.top, r.h, r.minH)
	}
	f.kept, f.was = r.fit(p), floatPlace{}
}

// pullEdge moves one edge of a span (at, long) by d, its start (side -1)
// or its end (1), between lo and hi and never shorter than least.
func pullEdge(at, long, d float64, side int, lo, hi, least float64) (float64, float64) {
	end := at + long
	switch side {
	case -1:
		at = max(min(at+d, end-least), lo)
	case 1:
		end = min(max(end+d, at+least), hi)
	}
	return at, end - at
}

// release ends the drag and reports whether it changed the place.
func (f *floating) release() bool {
	moved := f.drag.hold.release()
	f.drag = floatDrag{}
	return moved
}

// Parts of a floating panel's IDs, after the panel's own.
const (
	floatHead    = ".head"
	floatEdgeTag = ".edge:"
)

// floatEdge is which edges of panel id target is: dx and dy as in
// floatDrag, both 0 for its header; ok is false for anything else.
func floatEdge(id, target string) (dx, dy int, ok bool) {
	if target == id+floatHead {
		return 0, 0, true
	}
	at, ok := strings.CutPrefix(target, id+floatEdgeTag)
	if !ok {
		return 0, 0, false
	}
	at = strings.TrimSuffix(at, "+") // a corner's part down the side
	side := func(lo, hi string) int {
		switch {
		case strings.Contains(at, lo):
			return -1
		case strings.Contains(at, hi):
			return 1
		}
		return 0
	}
	return side("w", "e"), side("n", "s"), true
}

// The edges' own thickness inside the panel, and how far a corner reaches
// along both its sides, in points. The host's grip reaches past them.
const (
	floatEdgePoints   = 3
	floatCornerPoints = 14
)

// floatNode is panel id at p with content in it. Its header is the
// content's node named id+floatHead. In a window (cells column by line
// points) edges and corners to drag line it.
func floatNode(id string, p floatPlace, g bool, column, line float64, content ...layout.Node) layout.Node {
	base := layout.NodeBase{ID: id, Overlay: true, NoPadding: true, At: &layout.Point{X: p.x, Y: p.y},
		W: layout.Fixed(int(p.w)), H: layout.Fixed(int(p.h)), Box: layout.Box{Border: layout.BorderRounded, Fill: layout.FillRaised}}
	if !g {
		return layout.Col{NodeBase: base, Children: content}
	}
	base.W, base.H = layout.Points(int(math.Floor(p.w*column+0.01))), layout.Points(int(math.Floor(p.h*line+0.01)))
	edge := func(at string, w, h layout.Size, along layout.Resize) layout.Node {
		return layout.Col{NodeBase: layout.NodeBase{ID: id + floatEdgeTag + at, W: w, H: h, NoPadding: true, Box: layout.Box{Resize: along}}}
	}
	thick, corner := layout.Points(floatEdgePoints), layout.Points(floatCornerPoints)
	across := func(at string) layout.Node {
		return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: thick, NoPadding: true}, Children: []layout.Node{
			edge(at+"w", corner, thick, layout.ResizeRows), edge(at, layout.Grow(1), thick, layout.ResizeRows), edge(at+"e", corner, thick, layout.ResizeRows),
		}}
	}
	down := func(at string) layout.Node {
		return layout.Col{NodeBase: layout.NodeBase{W: thick, H: layout.Grow(1), NoPadding: true}, Children: []layout.Node{
			edge("n"+at+"+", thick, corner, layout.ResizeColumns), edge(at, thick, layout.Grow(1), layout.ResizeColumns), edge("s"+at+"+", thick, corner, layout.ResizeColumns),
		}}
	}
	return layout.Col{NodeBase: base, Children: []layout.Node{
		across("n"),
		layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), NoPadding: true}, Align: layout.AlignStretch, Children: []layout.Node{
			down("w"),
			layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), NoPadding: true}, Children: content},
			down("e"),
		}},
		across("s"),
	}}
}

// cellSize is a cell of the frame, in points, for a node sized in points
// (g: in a window; a terminal's is one by one).
func (s *State) cellSize(g bool) (column, line float64) {
	if !g {
		return 1, 1
	}
	column, line = s.column, s.line
	if column <= 0 { // before the first layout
		column = layout.PointsPerColumn
	}
	if line <= 0 {
		line = layout.PointsPerLine
	}
	return column, line
}

// floatHold gives a floating panel's drag every move and the release,
// wherever the pointer is; it reports whether there is such a drag.
func (s *State) floatHold(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	fw := &s.findWin
	if !fw.float.drag.hold.held && !fw.split.held {
		return false
	}
	if m.Action == flatte.MouseMotion && m.Button == flatte.MouseLeft {
		if fw.split.held {
			s.dragFindSplit(m)
		} else {
			fw.float.move(m, s.findRoom(s.frameW, s.frameH, s.inWindow()))
		}
		return true
	}
	// Let go, here or where the host did not say.
	resized, split := fw.float.release(), fw.split.release()
	if resized || split {
		s.keepFindPlace(fx)
	}
	return true
}
