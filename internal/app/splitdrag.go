package app

import (
	"slices"
	"strconv"
	"time"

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
		if s.terminalAway() { // no border of the editors' split above it
			return false
		}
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
	if !s.termsInWorkspace() {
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
	if !s.termsInWorkspace() {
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
	dropStrip // a pane's tab strip: insert at Slot
)

// tabDrop is where a held tab would land: a pane, and either a split zone
// or a slot in that pane's tab strip. Settled reports that the pointer has
// rested in the zone long enough for the split preview to show.
type tabDrop struct {
	pane    int
	zone    dropZone
	slot    int
	settled bool
}

const (
	dropEdge   = 0.25
	dropMargin = 2.0 // cells: a zone or slot changes only clearly past its edge
	dropSettle = 120 * time.Millisecond
)

// dropAt is where a tab held at x, y would land. The current drop d keeps a
// zone, a slot and a pane until the pointer is clearly in another, so the
// preview does not flicker at a threshold or a shared border.
func (s *State) dropAt(x, y float64) tabDrop {
	cur := s.drop
	curPane := -1 // no target yet: the pane under the pointer is the target
	if cur.zone != dropNone {
		curPane = cur.pane
	}
	ref, outside, ok := s.paneAt(x, y, curPane)
	if !ok {
		return tabDrop{}
	}
	if outside {
		return cur // still within a pane's margin: hold the last target
	}
	if slot, ok := s.stripDrop(ref.Pane, x, y, cur); ok {
		d := tabDrop{pane: ref.Pane, zone: dropStrip, slot: slot}
		if cur.pane == d.pane && cur.zone == dropStrip && cur.slot == slot {
			d.settled = cur.settled
		}
		return d
	}
	r, ok := s.paneRect(ref.Pane)
	if !ok {
		return tabDrop{}
	}
	zone := s.zoneAt(r, x, y, cur.zoneOf(ref.Pane))
	switch zone {
	case dropInto:
		if ref.Pane == s.pane {
			return tabDrop{}
		}
	case dropNone:
		return tabDrop{}
	default:
		if len(s.activeTabs()) < 2 && ref.Pane == s.pane {
			return tabDrop{}
		}
		g := s.tabDrag
		if g.at < 0 || g.at >= len(s.activeTabs()) || !s.canSplitDroppedTab(s.activeTabs()[g.at]) {
			return tabDrop{}
		}
	}
	d := tabDrop{pane: ref.Pane, zone: zone}
	if cur.pane == d.pane && cur.zone == d.zone {
		d.settled = cur.settled
	}
	return d
}

// zoneOf is the drop's zone when it is pane's, else none.
func (d tabDrop) zoneOf(pane int) dropZone {
	if d.pane == pane && d.zone != dropStrip {
		return d.zone
	}
	return dropNone
}

// paneAt is the pane under the pointer, keeping cur while the pointer is
// within dropMargin of it. outside reports that the pointer is in that
// margin rather than in the pane.
func (s *State) paneAt(x, y float64, cur int) (ref splitRef, outside, ok bool) {
	tree := s.workspaceTree()
	for _, ref := range tree.refs() {
		path, ok := tree.pathOfRef(ref)
		if !ok {
			continue
		}
		r, ok := s.splitRects[splitBoxPrefix+pathString(path)]
		if !ok || r.W <= 0 || r.H <= 0 || x < float64(r.X) || x >= float64(r.X+r.W) || y < float64(r.Y) || y >= float64(r.Y+r.H) {
			continue
		}
		if cur >= 0 && ref.Pane != cur && s.nearPane(cur, x, y) {
			return splitRef{Pane: cur}, true, true
		}
		return ref, false, true
	}
	if cur >= 0 && s.nearPane(cur, x, y) {
		return splitRef{Pane: cur}, true, true
	}
	return splitRef{}, false, false
}

// nearPane reports that x, y is within dropMargin of pane's box.
func (s *State) nearPane(pane int, x, y float64) bool {
	r, ok := s.paneRect(pane)
	return ok && x >= float64(r.X)-dropMargin && x < float64(r.X+r.W)+dropMargin && y >= float64(r.Y)-dropMargin && y < float64(r.Y+r.H)+dropMargin
}

// paneRect is pane's box in the last layout.
func (s *State) paneRect(pane int) (layout.Rect, bool) {
	if pane < 0 || pane >= len(s.panes) {
		return layout.Rect{}, false
	}
	path, ok := s.workspaceTree().pathOf(pane)
	if !ok {
		return layout.Rect{}, false
	}
	r, ok := s.splitRects[splitBoxPrefix+pathString(path)]
	return r, ok && r.W > 0 && r.H > 0
}

// zoneAt is the split zone at x, y in r: into the pane, or a new split at
// its nearest edge. A zone changes only when the pointer is clearly in the
// new one: an edge keeps the current zone until the pointer is dropMargin
// inside another edge, and into keeps it until the pointer is dropMargin
// away from every edge.
func (s *State) zoneAt(r layout.Rect, x, y float64, cur dropZone) dropZone {
	fx, fy := (x-float64(r.X))/float64(r.W), (y-float64(r.Y))/float64(r.H)
	dl, dr := fx*float64(r.W), (1-fx)*float64(r.W)
	dt, db := fy*float64(r.H), (1-fy)*float64(r.H)
	fl, fr, ft, fb := fx, 1-fx, fy, 1-fy
	var raw dropZone
	switch m := min(fl, fr, ft, fb); {
	case m >= dropEdge:
		raw = dropInto
	case m == fl:
		raw = dropLeft
	case m == fr:
		raw = dropRight
	case m == ft:
		raw = dropTop
	default:
		raw = dropBottom
	}
	if cur == dropNone || cur == raw {
		return raw
	}
	mx := min(dropMargin/float64(r.W), dropEdge/2)
	my := min(dropMargin/float64(r.H), dropEdge/2)
	switch raw {
	case dropInto:
		if min(fl, fr, ft, fb) >= dropEdge+min(mx, my) {
			return dropInto
		}
	case dropLeft:
		if fl <= dropEdge-mx && dl <= dt-dropMargin && dl <= db-dropMargin {
			return dropLeft
		}
	case dropRight:
		if fr <= dropEdge-mx && dr <= dt-dropMargin && dr <= db-dropMargin {
			return dropRight
		}
	case dropTop:
		if ft <= dropEdge-my && dt <= dl-dropMargin && dt <= dr-dropMargin {
			return dropTop
		}
	case dropBottom:
		if fb <= dropEdge-my && db <= dl-dropMargin && db <= dr-dropMargin {
			return dropBottom
		}
	}
	return cur
}

// stripDrop reports a slot in pane's tab strip when the pointer is on it.
// A strip is a thin target: it is entered at once, and left only when the
// pointer is clearly past its top or bottom.
func (s *State) stripDrop(pane int, x, y float64, cur tabDrop) (int, bool) {
	strip := s.paneStripRect(pane)
	if strip.W <= 0 || strip.H <= 0 {
		return 0, false
	}
	pr, ok := s.paneRect(pane)
	if !ok || x < float64(pr.X) || x >= float64(pr.X+pr.W) {
		return 0, false
	}
	if y >= float64(strip.Y) && y < float64(strip.Y+strip.H) {
		return s.tabSlot(pane, x, cur), true
	}
	if cur.zone == dropStrip && cur.pane == pane && y >= float64(strip.Y)-dropMargin && y < float64(strip.Y+strip.H)+dropMargin {
		return s.tabSlot(pane, x, cur), true
	}
	return 0, false
}

// paneStripRect is pane's tab strip in the last layout.
func (s *State) paneStripRect(pane int) layout.Rect {
	return s.rects[s.paneLayoutID(pane, idTabs)]
}

// tabSlot is the insertion slot in pane's strip at x: how many tabs lie
// before it. It changes only clearly past the middle of the tab between
// the current slot and the new one.
func (s *State) tabSlot(pane int, x float64, cur tabDrop) int {
	rects := s.visibleTabRects(pane)
	raw := len(rects)
	for i, r := range rects {
		if x < float64(r.X)+float64(r.W)/2 {
			raw = i
			break
		}
	}
	if cur.zone != dropStrip || cur.pane != pane || cur.slot == raw {
		return raw
	}
	j := min(cur.slot, raw)
	if j < 0 || j >= len(rects) {
		return raw
	}
	mid := float64(rects[j].X) + float64(rects[j].W)/2
	switch {
	case raw > cur.slot && x >= mid+dropMargin:
		return raw
	case raw < cur.slot && x < mid-dropMargin:
		return raw
	}
	return cur.slot
}

// visibleTabRects is pane's tab rects, in order, leaving out tabs hidden
// with the terminals (whose IDs keep their own index).
func (s *State) visibleTabRects(pane int) []layout.Rect {
	if pane < 0 || pane >= len(s.panes) {
		return nil
	}
	var out []layout.Rect
	for i, t := range s.panes[pane].tabs {
		if s.tabHidden(t) {
			continue
		}
		if r, ok := s.rects[s.paneLayoutID(pane, tabPrefix+strconv.Itoa(i))]; ok {
			out = append(out, r)
		}
	}
	return out
}

// tabInsertIndex is where visible slot falls in tabs, past tabs hidden with
// the terminals; the end when it is past them all.
func tabInsertIndex(tabs []paneTab, slot int, hidden func(paneTab) bool) int {
	for i, t := range tabs {
		if hidden(t) {
			continue
		}
		if slot <= 0 {
			return i
		}
		slot--
	}
	return len(tabs)
}

// settleDrop starts the wait before a split preview shows: the pointer must
// rest in its zone. A new zone restarts the wait; a strip slot shows at once.
func (s *State) settleDrop(fx flatte.Effects[State]) {
	s.cancelDropSettle()
	if s.drop.zone == dropNone {
		return
	}
	if s.drop.zone == dropStrip {
		s.drop.settled = true
		return
	}
	if s.drop.settled {
		return
	}
	scope := flatte.NewScope(fx, "tab.drop")
	s.tabDrag.settle = scope
	_ = flatte.ScopeEvery(scope, fx, dropSettle, func(s *State, _ time.Time) {
		if s.tabDrag.settle != scope {
			return
		}
		scope.Cancel()
		s.tabDrag.settle = nil
		if s.drop.zone != dropNone {
			s.drop.settled = true
		}
	})
}

// cancelDropSettle ends the wait for the split preview.
func (s *State) cancelDropSettle() {
	if s.tabDrag.settle != nil {
		s.tabDrag.settle.Cancel()
		s.tabDrag.settle = nil
	}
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
	to := d.pane
	same := to == from
	at := len(s.panes[to].tabs)
	if d.zone == dropStrip {
		at = tabInsertIndex(s.panes[to].tabs, d.slot, s.tabHidden)
		if same && len(source.tabs) == 1 {
			return // its only tab, dropped on its own strip: it is already there
		}
	}
	if d.zone != dropInto && d.zone != dropStrip {
		to = len(s.panes)
		moved := paneState{viewID: s.nextPaneViewID()} // the tab joins it below, as it would any pane
		s.panes = append(s.panes, moved)
		if !s.splits.insertRef(splitRef{Pane: d.pane}, splitRef{Pane: to}, d.zone == dropTop || d.zone == dropBottom, d.zone == dropLeft || d.zone == dropTop) {
			s.removePane(to)
			return
		}
		at = 0
	}
	source.tabs = slices.Delete(slices.Clone(source.tabs), g.at, g.at+1)
	if len(source.tabs) == 0 {
		s.removePane(from)
		if to > from {
			to--
		}
	} else {
		if source.shown == g.at {
			source.shown = min(g.at, len(source.tabs)-1)
		} else if source.shown > g.at {
			source.shown--
		}
		s.panes[from] = source
	}
	if same && at > g.at {
		at-- // the tab left its place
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
		at = min(max(at, 0), len(dest.tabs))
		dest.tabs = slices.Insert(dest.tabs, at, tab)
		index = at
	}
	dest.shown = index
	if tab.terminal == nil {
		s.seedPaneView(tab.path, source.viewID, dest.viewID, sels, primary)
	}
	s.pane = to
	s.activateShownTab(to)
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
