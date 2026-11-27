package app

import (
	"slices"
	"strconv"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
)

// splitDrag is a border between two split boxes held: the boxes' sizes
// along the split and their weights when the press came, and where it was.
type splitDrag struct {
	hold   pointerHold
	path   []int
	left   int
	right  int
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
	target := m.Target
	if p, base := termPaneOf(target); base == idTermHeader {
		path, i, ok := s.splits.borderBeforeTerminal(p)
		if !ok {
			return false
		}
		target = splitBorderPrefix + pathString(path) + ":" + strconv.Itoa(i)
	}
	path, i, ok := borderOf(target)
	if !ok {
		return false
	}
	visible := s.workspaceTree()
	visibleBox := visible.at(path)
	if visibleBox == nil || visibleBox.leaf() || i >= len(visibleBox.Kids) {
		return true
	}
	actualPath := path
	if !s.terms.open {
		var ok bool
		actualPath, ok = s.splits.pathOfVisible(path)
		if !ok {
			return true
		}
	}
	box := s.splits.at(actualPath)
	if box == nil || box.leaf() {
		return true
	}
	left, right := i-1, i
	if !s.terms.open {
		children := box.visibleChildren()
		if i >= len(children) {
			return true
		}
		left, right = children[i-1], children[i]
	}
	ka, kb := &box.Kids[left], &box.Kids[right]
	if m.Clicks == 2 {
		w := (ka.weight() + kb.weight()) / 2
		ka.Weight, kb.Weight = w, w
		return true
	}
	ra := s.splitRects[splitBoxPrefix+pathString(append(slices.Clip(path), i-1))]
	rb := s.splitRects[splitBoxPrefix+pathString(append(slices.Clip(path), i))]
	d := splitDrag{path: actualPath, left: left, right: right, down: box.Down, a: float64(ra.W), b: float64(rb.W), wa: ka.weight(), wb: kb.weight()}
	if box.Down {
		d.a, d.b = float64(ra.H), float64(rb.H)
	}
	d.hold.press(m, moveDragThreshold)
	s.splitDrag = d
	return true
}

// dragSplitBorder follows the pointer with a held border.
func (s *State) dragSplitBorder(m flatte.MouseEvent) {
	d := s.splitDrag
	if !d.hold.move(m) {
		return
	}
	box := s.splits.at(d.path)
	if box == nil || box.leaf() || d.left < 0 || d.right >= len(box.Kids) {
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
	box.Kids[d.left].Weight = w * a / total
	box.Kids[d.right].Weight = w - box.Kids[d.left].Weight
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
	term bool
	zone dropZone
}

// dropEdge is how far into a pane, as a share of its size, its edges take a
// tab to make a new split.
const dropEdge = 0.25

// zoneAt is the pane of the workspace tree at (x, y) and its drop zone.
func (s *State) zoneAt(tree splitBox, x, y float64) (splitRef, dropZone) {
	for _, ref := range tree.refs() {
		path, ok := tree.pathOfRef(ref)
		if !ok {
			continue
		}
		r, ok := s.splitRects[splitBoxPrefix+pathString(path)]
		if !ok || r.W <= 0 || r.H <= 0 || x < float64(r.X) || x >= float64(r.X+r.W) || y < float64(r.Y) || y >= float64(r.Y+r.H) {
			continue
		}
		fx, fy := (x-float64(r.X))/float64(r.W), (y-float64(r.Y))/float64(r.H)
		switch edge := min(fx, 1-fx, fy, 1-fy); {
		case edge >= dropEdge:
			return ref, dropInto
		case edge == fx:
			return ref, dropLeft
		case edge == 1-fx:
			return ref, dropRight
		case edge == fy:
			return ref, dropTop
		}
		return ref, dropBottom
	}
	return splitRef{}, dropNone
}

// dropAt is where the dragged tab would land at (x, y).
func (s *State) dropAt(x, y float64) tabDrop {
	ref, zone := s.zoneAt(s.workspaceTree(), x, y)
	if zone == dropInto && (ref.Term || ref.Pane == s.pane) {
		return tabDrop{} // its own pane: the strip reorders
	}
	if zone == dropNone || zone != dropInto && (len(s.tabs) < 2 && !ref.Term && ref.Pane == s.pane || len(s.panes) >= maxPanes) {
		return tabDrop{} // nowhere, a lone tab beside its own pane, or no room
	}
	return tabDrop{pane: ref.Pane, term: ref.Term, zone: zone}
}

// dropTab moves the dragged tab where s.drop says: into another pane, or
// into a new split beside one. A pane left without tabs closes.
func (s *State) dropTab() {
	g, d := s.tabDrag, s.drop
	if d.zone == dropNone || g.at < 0 || g.at >= len(s.tabs) {
		return
	}
	if d.zone == dropInto && d.term {
		return
	}
	if d.zone == dropInto {
		if d.pane >= len(s.panes) {
			return
		}
	} else if _, ok := s.splits.pathOfRef(splitRef{Pane: d.pane, Term: d.term}); !ok {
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
	from := s.pane
	if len(s.panes) == 0 {
		s.panes = []editorView{src}
		s.pane = 0
		from = 0
	} else {
		s.panes[from] = src
	}
	to := d.pane
	if d.zone == dropInto {
		if d.term || to >= len(s.panes) {
			return
		}
		v := &s.panes[to]
		if !slices.ContainsFunc(v.tabs, func(t editorTab) bool { return t.path == tab.path }) {
			v.tabs = append(v.tabs, tab)
		}
		v.path, v.scroll, v.frac, v.left, v.col, v.sels, v.primary = moved.path, moved.scroll, moved.frac, moved.left, moved.col, moved.sels, moved.primary
	} else {
		n := len(s.panes)
		s.panes = append(s.panes, moved)
		if !s.splits.insertRef(splitRef{Pane: d.pane, Term: d.term}, splitRef{Pane: n}, d.zone == dropTop || d.zone == dropBottom, d.zone == dropLeft || d.zone == dropTop) {
			s.panes = s.panes[:len(s.panes)-1]
			return
		}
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
		s.panes, s.pane = nil, 0
		if len(s.splits.leavesOf(true)) == 0 {
			s.splits = leafBox(0)
		}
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
