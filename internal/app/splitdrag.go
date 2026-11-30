package app

import (
	"slices"
	"strconv"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/editor"
)

type splitDrag struct {
	hold   pointerHold
	path   []int
	left   int
	right  int
	down   bool
	a, b   float64
	wa, wb float64
}

const (
	minSplitCols  = 12
	minSplitLines = 4
)

func (s *State) startSplitBorder(m flatte.MouseEvent) bool {
	target := m.Target
	if p, base, other := paneOf(target); base == idTermHeader {
		if !other {
			p = s.pane
		}
		path, i, ok := s.borderBeforeTerminal(p)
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
		actualPath, ok = s.splits.pathOfVisible(path, func(p int) bool { return p >= len(s.panes) || s.panes[p].terminalOnly() })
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
		children := box.visibleChildren(func(p int) bool { return p >= len(s.panes) || s.panes[p].terminalOnly() })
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

type dropZone int

const (
	dropNone dropZone = iota
	dropInto
	dropLeft
	dropRight
	dropTop
	dropBottom
)

type tabDrop struct {
	pane int
	zone dropZone
}

const dropEdge = 0.25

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

func (s *State) dropAt(x, y float64) tabDrop {
	ref, zone := s.zoneAt(s.workspaceTree(), x, y)
	if zone == dropInto && ref.Pane == s.pane {
		return tabDrop{}
	}
	if zone == dropNone {
		return tabDrop{}
	}
	if zone != dropInto && len(s.activeTabs()) < 2 && ref.Pane == s.pane {
		return tabDrop{}
	}
	if zone != dropInto {
		if !s.canSplitDroppedTab(s.activeTabs()[s.tabDrag.at]) {
			return tabDrop{}
		}
	}
	return tabDrop{pane: ref.Pane, zone: zone}
}

func (s *State) canSplitDroppedTab(tab paneTab) bool {
	source := s.activePane()
	removesSource := len(source.tabs) == 1
	newPanes := len(s.panes)
	if !removesSource {
		newPanes++
	}
	if newPanes > maxPanes+maxTermPanes {
		return false
	}
	if tab.terminal == nil {
		count := s.filePaneCount()
		if removesSource {
			count--
		}
		return count < maxPanes
	}
	count := len(s.terminalOnlyPanes())
	if source.terminalOnly() && removesSource {
		count--
	}
	return count < maxTermPanes
}

func (s *State) dropTab() {
	g, d := s.tabDrag, s.drop
	if d.zone == dropNone || g.at < 0 || g.at >= len(s.activeTabs()) || d.pane < 0 || d.pane >= len(s.panes) {
		return
	}
	from, tab := s.pane, s.activeTabs()[g.at]
	source := s.panes[from]
	wasShown := source.shown == g.at
	sels, primary := s.selectionsForTab(tab.path, source.viewID)
	source.tabs = slices.Delete(slices.Clone(source.tabs), g.at, g.at+1)
	if len(source.tabs) == 0 {
		s.removePane(from)
		if d.pane > from {
			d.pane--
		}
	} else {
		if source.shown == g.at {
			source.shown = min(g.at, len(source.tabs)-1)
		} else if source.shown > g.at {
			source.shown--
		}
		s.panes[from] = source
	}
	to := d.pane
	if d.zone != dropInto {
		to = len(s.panes)
		moved := paneState{viewID: s.nextPaneViewID()} // the tab joins it below, as it would any pane
		s.panes = append(s.panes, moved)
		if !s.splits.insertRef(splitRef{Pane: d.pane}, splitRef{Pane: to}, d.zone == dropTop || d.zone == dropBottom, d.zone == dropLeft || d.zone == dropTop) {
			s.removePane(to)
			return
		}
	}
	dest := &s.panes[to]
	// A pane holds a file or a terminal once: a dropped tab already there
	// is shown, not added again.
	index := slices.IndexFunc(dest.tabs, func(other paneTab) bool {
		if tab.terminal != nil {
			return other.terminal == tab.terminal
		}
		return other.terminal == nil && other.path == tab.path
	})
	if index < 0 {
		if tab.terminal == nil && wasShown && dest.shownPath() != tab.path {
			dest.scroll, dest.frac, dest.left, dest.col = source.scroll, source.frac, source.left, source.col
		}
		dest.tabs = append(dest.tabs, tab)
		index = len(dest.tabs) - 1
	}
	dest.shown = index
	if tab.terminal == nil {
		s.seedPaneView(tab.path, source.viewID, dest.viewID, sels, primary)
	}
	s.pane = to
	s.activateShownTab(to)
	s.tabRects = nil
}

func (s *State) selectionsForTab(path string, viewID int) ([]editor.Sel, int) {
	f := s.files[path]
	if f == nil || !f.ready() {
		return nil, 0
	}
	if !f.doc.HasView(viewID) {
		f.doc.AddView(viewID, editor.UnshownView)
	}
	return f.doc.SelsForView(viewID)
}

func (s *State) seedPaneView(path string, from, to int, sels []editor.Sel, primary int) {
	if f := s.files[path]; f != nil && f.ready() && !f.doc.HasView(to) {
		f.doc.AddView(to, from)
		f.doc.SetSelsForView(to, sels, primary)
	}
}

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
	return layout.Col{NodeBase: outer, Children: []layout.Node{
		bar(true),
		layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{bar(false), box, bar(false)}},
		bar(true),
	}}
}

const dropBarPoints = 3
