package app

import (
	"slices"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
)

// splitDrag is a border between two split boxes held: the boxes' sizes
// along the split and their weights when the press came, and where it was.
type splitDrag struct {
	held   bool
	path   []int
	i      int // the border is before Kids[i]
	down   bool
	origin float64
	a, b   float64
	wa, wb float64
}

// Smallest split box a border drag leaves, in columns and lines.
const (
	minSplitCols  = 12
	minSplitLines = 4
)

// startSplitBorder takes a press on a border between split boxes: a drag
// moves it, a double-click shares the room evenly. It reports whether the
// press was on one.
func (s *State) startSplitBorder(m flatte.MouseEvent) bool {
	path, i, ok := borderOf(m.Target)
	if !ok {
		return false
	}
	box := s.splits.at(path)
	if box == nil || box.leaf() || i >= len(box.Kids) {
		return true
	}
	ka, kb := &box.Kids[i-1], &box.Kids[i]
	if m.Clicks == 2 {
		w := (ka.weight() + kb.weight()) / 2
		ka.Weight, kb.Weight = w, w
		return true
	}
	ra := s.splitRects[splitBoxPrefix+pathString(append(slices.Clip(path), i-1))]
	rb := s.splitRects[splitBoxPrefix+pathString(append(slices.Clip(path), i))]
	x, y := m.Point()
	d := splitDrag{held: true, path: path, i: i, down: box.Down, origin: x, a: float64(ra.W), b: float64(rb.W), wa: ka.weight(), wb: kb.weight()}
	if box.Down {
		d.origin, d.a, d.b = y, float64(ra.H), float64(rb.H)
	}
	s.splitDrag = d
	return true
}

// dragSplitBorder follows the pointer with a held border.
func (s *State) dragSplitBorder(m flatte.MouseEvent) {
	d := s.splitDrag
	box := s.splits.at(d.path)
	if box == nil || box.leaf() || d.i >= len(box.Kids) {
		return
	}
	x, y := m.Point()
	pos, least := x, float64(minSplitCols)
	if d.down {
		pos, least = y, minSplitLines
	}
	total := d.a + d.b
	if total < 2*least {
		return
	}
	a := min(max(d.a+pos-d.origin, least), total-least)
	w := d.wa + d.wb
	box.Kids[d.i-1].Weight = w * a / total
	box.Kids[d.i].Weight = w - box.Kids[d.i-1].Weight
}

// dropZone is where a dragged tab would land on a pane: into it, or a new
// split on one of its sides.
type dropZone int

const (
	dropNone dropZone = iota
	dropInto
	dropLeft
	dropRight
	dropTop
	dropBottom
)

// tabDrop is the pane and zone under a tab dragged off the strip.
type tabDrop struct {
	pane int
	zone dropZone
}

// dropEdge is how far into a pane, as a share of its size, its edges take a
// tab to make a new split.
const dropEdge = 0.25

// paneRect is pane i's rect in the last layout (one pane: the editor's).
func (s *State) paneRect(i int) (layout.Rect, bool) {
	var path []int
	if s.split() {
		p, ok := s.splits.pathOf(i)
		if !ok {
			return layout.Rect{}, false
		}
		path = p
	} else if i != 0 {
		return layout.Rect{}, false
	}
	r, ok := s.splitRects[splitBoxPrefix+pathString(path)]
	return r, ok
}

// dropAt is where the dragged tab would land at (x, y).
func (s *State) dropAt(x, y float64) tabDrop {
	panes := []int{0}
	if s.split() {
		panes = s.splits.leaves()
	}
	for _, i := range panes {
		r, ok := s.paneRect(i)
		if !ok || r.W <= 0 || r.H <= 0 || x < float64(r.X) || x >= float64(r.X+r.W) || y < float64(r.Y) || y >= float64(r.Y+r.H) {
			continue
		}
		fx, fy := (x-float64(r.X))/float64(r.W), (y-float64(r.Y))/float64(r.H)
		zone := dropInto
		switch edge := min(fx, 1-fx, fy, 1-fy); {
		case edge >= dropEdge:
		case edge == fx:
			zone = dropLeft
		case edge == 1-fx:
			zone = dropRight
		case edge == fy:
			zone = dropTop
		default:
			zone = dropBottom
		}
		if zone == dropInto && (i == s.pane || !s.split()) {
			return tabDrop{} // its own pane: the strip reorders
		}
		if zone != dropInto && (len(s.tabs) < 2 && i == s.pane || len(s.panes) >= maxPanes) {
			return tabDrop{} // a lone tab beside its own pane, or no room
		}
		return tabDrop{pane: i, zone: zone}
	}
	return tabDrop{}
}

// dropTab moves the dragged tab where s.drop says: into another pane, or
// into a new split beside one. A pane left without tabs closes.
func (s *State) dropTab() {
	g, d := s.tabDrag, s.drop
	if d.zone == dropNone || g.at < 0 || g.at >= len(s.tabs) {
		return
	}
	tab := s.tabs[g.at]
	moved := s.liveView()
	moved.tabs = []editorTab{tab}
	moved.path = tab.path
	// What the source pane keeps.
	rest := slices.Delete(slices.Clone(s.tabs), g.at, g.at+1)
	src := editorView{tabs: rest}
	if len(rest) > 0 {
		src.path = rest[min(g.at, len(rest)-1)].path
		if f, ok := s.files[src.path]; ok {
			src.scroll, src.frac = f.scroll, f.frac
			if f.ready() {
				src.sels, src.primary = f.doc.Sels()
			}
		}
	}
	if !s.split() {
		s.panes, s.pane, s.splits = []editorView{{}}, 0, leafBox(0)
	}
	from := s.pane
	s.panes[from] = src
	to := d.pane
	if d.zone == dropInto {
		v := &s.panes[to]
		if !slices.ContainsFunc(v.tabs, func(t editorTab) bool { return t.path == tab.path }) {
			v.tabs = append(v.tabs, tab)
		}
		v.path, v.scroll, v.frac, v.sels, v.primary = moved.path, moved.scroll, moved.frac, moved.sels, moved.primary
	} else {
		n := len(s.panes)
		s.panes = append(s.panes, moved)
		s.splits.insert(to, n, d.zone == dropTop || d.zone == dropBottom, d.zone == dropLeft || d.zone == dropTop)
		to = n
	}
	if len(rest) == 0 {
		s.removePane(from)
		if to > from {
			to--
		}
	}
	s.pane = to
	s.load(s.panes[to])
	s.tabRects = nil
	s.focus.Select(int(PaneEditor))
	if len(s.panes) == 1 {
		s.panes, s.pane, s.splits = nil, 0, splitBox{}
	}
}

// dropHinted is pane i's box with an accent bar where a dragged tab would
// land on it (a window only; a terminal just drops).
func (s *State) dropHinted(i int, box layout.Col, g bool) layout.Node {
	d := s.drop
	if !g || !s.tabDrag.moved || d.zone == dropNone || d.pane != i {
		return box
	}
	outer := box.NodeBase
	box.NodeBase = layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}
	bar := func(across bool) layout.Node {
		nb := layout.NodeBase{W: layout.Points(dropBarPoints), H: layout.Grow(1), Box: layout.Box{Fill: layout.FillAccent}}
		if across {
			nb.W, nb.H = layout.Grow(1), layout.Points(dropBarPoints)
		}
		return layout.Col{NodeBase: nb}
	}
	switch d.zone {
	case dropLeft:
		return layout.Row{NodeBase: outer, Children: []layout.Node{bar(false), box}}
	case dropRight:
		return layout.Row{NodeBase: outer, Children: []layout.Node{box, bar(false)}}
	case dropTop:
		return layout.Col{NodeBase: outer, Children: []layout.Node{bar(true), box}}
	case dropBottom:
		return layout.Col{NodeBase: outer, Children: []layout.Node{box, bar(true)}}
	}
	// Into the pane: a frame of bars.
	return layout.Col{NodeBase: outer, Children: []layout.Node{
		bar(true),
		layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{bar(false), box, bar(false)}},
		bar(true),
	}}
}

// dropBarPoints is a drop hint bar's thickness.
const dropBarPoints = 3
