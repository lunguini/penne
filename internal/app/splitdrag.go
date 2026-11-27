package app

import (
	"slices"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
)

// splitDrag is a border between two split boxes held: the boxes' sizes
// along the split and their weights when the press came, and where it was.
type splitDrag struct {
	hold   pointerHold
	ids    string // which split: the editor's or the terminals'
	path   []int
	i      int // the border is before Kids[i]
	down   bool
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
	ids, target := "", m.Target
	if rest, ok := strings.CutPrefix(target, termSplitIDs+splitBorderPrefix); ok {
		ids, target = termSplitIDs, splitBorderPrefix+rest
	}
	path, i, ok := borderOf(target)
	if !ok {
		return false
	}
	box := s.splitTree(ids).at(path)
	if box == nil || box.leaf() || i >= len(box.Kids) {
		return true
	}
	ka, kb := &box.Kids[i-1], &box.Kids[i]
	if m.Clicks == 2 {
		w := (ka.weight() + kb.weight()) / 2
		ka.Weight, kb.Weight = w, w
		return true
	}
	ra := s.splitRects[ids+splitBoxPrefix+pathString(append(slices.Clip(path), i-1))]
	rb := s.splitRects[ids+splitBoxPrefix+pathString(append(slices.Clip(path), i))]
	d := splitDrag{ids: ids, path: path, i: i, down: box.Down, a: float64(ra.W), b: float64(rb.W), wa: ka.weight(), wb: kb.weight()}
	if box.Down {
		d.a, d.b = float64(ra.H), float64(rb.H)
	}
	d.hold.press(m, moveDragThreshold)
	s.splitDrag = d
	return true
}

// splitTree is the split layout whose layout IDs begin ids.
func (s *State) splitTree(ids string) *splitBox {
	if ids == termSplitIDs {
		return &s.terms.splits
	}
	return &s.splits
}

// dragSplitBorder follows the pointer with a held border.
func (s *State) dragSplitBorder(m flatte.MouseEvent) {
	d := s.splitDrag
	if !d.hold.move(m) {
		return
	}
	box := s.splitTree(d.ids).at(d.path)
	if box == nil || box.leaf() || d.i >= len(box.Kids) {
		return
	}
	x, y := m.Point()
	origin, pos, least := d.hold.originX, x, float64(minSplitCols)
	if d.down {
		origin, pos, least = d.hold.originY, y, float64(minSplitLines)
	}
	total := d.a + d.b
	if total < 2*least {
		return
	}
	a := min(max(d.a+pos-origin, least), total-least)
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

// zoneAt is the pane of a split at (x, y) and the zone of it there.
func (s *State) zoneAt(ids string, tree splitBox, x, y float64) (int, dropZone) {
	for _, i := range tree.leaves() {
		path, ok := tree.pathOf(i)
		if !ok {
			continue
		}
		r, ok := s.splitRects[ids+splitBoxPrefix+pathString(path)]
		if !ok || r.W <= 0 || r.H <= 0 || x < float64(r.X) || x >= float64(r.X+r.W) || y < float64(r.Y) || y >= float64(r.Y+r.H) {
			continue
		}
		fx, fy := (x-float64(r.X))/float64(r.W), (y-float64(r.Y))/float64(r.H)
		switch edge := min(fx, 1-fx, fy, 1-fy); {
		case edge >= dropEdge:
			return i, dropInto
		case edge == fx:
			return i, dropLeft
		case edge == 1-fx:
			return i, dropRight
		case edge == fy:
			return i, dropTop
		}
		return i, dropBottom
	}
	return 0, dropNone
}

// dropAt is where the dragged tab would land at (x, y).
func (s *State) dropAt(x, y float64) tabDrop {
	i, zone := s.zoneAt("", s.splits, x, y)
	if zone == dropInto && (i == s.pane || !s.split()) {
		return tabDrop{} // its own pane: the strip reorders
	}
	if zone == dropNone || zone != dropInto && (len(s.tabs) < 2 && i == s.pane || len(s.panes) >= maxPanes) {
		return tabDrop{} // nowhere, a lone tab beside its own pane, or no room
	}
	return tabDrop{pane: i, zone: zone}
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
			src.scroll, src.frac, src.left, src.col = f.scroll, f.frac, f.left, f.scrollCol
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
		v.path, v.scroll, v.frac, v.left, v.col, v.sels, v.primary = moved.path, moved.scroll, moved.frac, moved.left, moved.col, moved.sels, moved.primary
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

// dropHinted is a pane's box with an accent bar where a dragged tab would
// land on it, d (a window only; a terminal just drops).
func dropHinted(d tabDrop, box layout.Col, g bool) layout.Node {
	if !g || d.zone == dropNone {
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
