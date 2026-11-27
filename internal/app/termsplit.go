package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/term"
)

// maxTermPanes is how many panes the terminal panel splits into at most.
const maxTermPanes = 8

// termPane is one pane of the terminal panel: the terminal it shows and
// how far its tabs are scrolled. Which terminals are in it is their own
// (terminal.pane); the active pane is the current terminal's.
type termPane struct {
	shown  *terminal
	scroll tabScroll
}

// Layout IDs in the terminal panel: pane 0's are the plain ones, pane i's
// begin "tpane<i>:"; its split boxes' and borders' begin "t".
const (
	termPanePrefix = "tpane"
	termSplitIDs   = "t"
)

func tid(p int, base string) string {
	if p == 0 {
		return base
	}
	return termPanePrefix + strconv.Itoa(p) + ":" + base
}

// termPaneOf is the terminal pane a layout ID belongs to (0 for a plain
// one) and the ID without its prefix.
func termPaneOf(id string) (p int, base string) {
	if rest, ok := strings.CutPrefix(id, termPanePrefix); ok {
		if n, after, ok := strings.Cut(rest, ":"); ok {
			if p, err := strconv.Atoi(n); err == nil && p > 0 {
				return p, after
			}
		}
	}
	return 0, id
}

// at is pane p's own state.
func (t *terminals) at(p int) *termPane {
	for len(t.panes) <= p {
		t.panes = append(t.panes, termPane{})
	}
	return &t.panes[p]
}

// in is the terminals of pane p, as their indexes in the list.
func (t *terminals) in(p int) []int {
	var out []int
	for i, tm := range t.list {
		if tm.pane == p {
			out = append(out, i)
		}
	}
	return out
}

// shownIn is the terminal pane p shows, or nil.
func (t *terminals) shownIn(p int) *terminal {
	if tm := t.current(); tm != nil && tm.pane == p {
		return tm
	}
	if p < len(t.panes) {
		if tm := t.panes[p].shown; tm != nil && tm.pane == p && slices.Contains(t.list, tm) {
			return tm
		}
	}
	if in := t.in(p); len(in) > 0 {
		return t.list[in[0]]
	}
	return nil
}

// pane is the active pane.
func (t *terminals) pane() int {
	if tm := t.current(); tm != nil {
		return tm.pane
	}
	return 0
}

// show makes tm the current terminal, shown in its pane.
func (t *terminals) show(tm *terminal) {
	if i := slices.Index(t.list, tm); i >= 0 {
		t.cur = i
		t.at(tm.pane).shown = tm
	}
}

// split reports whether the panel has more than one pane.
func (t *terminals) split() bool { return !t.splits.leaf() }

// move puts tm in pane p, or in a new pane on zone's side of it. A pane
// left without terminals closes.
func (t *terminals) move(tm *terminal, p int, zone dropZone) {
	from := tm.pane
	switch zone {
	case dropNone:
		return
	case dropInto:
		tm.pane = p
	default:
		leaves := t.splits.leaves()
		if len(leaves) >= maxTermPanes || len(t.in(from)) < 2 && p == from {
			return // no room, or alone beside its own place
		}
		if !t.split() {
			t.splits = leafBox(0)
		}
		n := len(leaves)
		if !t.splits.insert(p, n, zone == dropTop || zone == dropBottom, zone == dropLeft || zone == dropTop) {
			return
		}
		*t.at(n) = termPane{}
		tm.pane = n
	}
	t.show(tm)
	t.prune(from)
}

// prune closes pane p when no terminal is left in it.
func (t *terminals) prune(p int) {
	if !t.split() || len(t.in(p)) > 0 {
		return
	}
	t.splits.remove(p)
	t.at(p)
	t.panes = slices.Delete(t.panes, p, p+1)
	for _, tm := range t.list {
		if tm.pane > p {
			tm.pane--
		}
	}
	if t.splits.leaf() {
		t.splits = splitBox{}
	}
}

// splitTerminal opens a terminal in the folder of tm's, in a new pane on
// zone's side of tm's pane.
func (s *State) splitTerminal(tm *terminal, zone dropZone, fx flatte.Effects[State]) {
	t := &s.terms
	if tm == nil {
		t.open = true
		s.newTerminal(fx)
		s.focus.Select(int(PaneTerminal))
		return
	}
	if len(t.splits.leaves()) >= maxTermPanes {
		return
	}
	p, was := tm.pane, t.shownIn(tm.pane)
	t.show(tm)
	fresh := s.startTerminal(tm.place(), "", fx)
	t.move(fresh, p, zone)
	t.at(p).shown = was
	t.open = true
	s.focus.Select(int(PaneTerminal))
}

// activateTermPane makes pane p's terminal the current one.
func (s *State) activateTermPane(p int) {
	if tm := s.terms.shownIn(p); tm != nil {
		s.terms.show(tm)
	}
	s.focus.Select(int(PaneTerminal))
}

// termPaneMouse takes an event over a terminal pane other than the first:
// a wheel scrolls it where it is (true: done); a press makes it active,
// with m retargeted to the plain IDs. A press on the first pane makes that
// active the same way.
func (s *State) termPaneMouse(m *flatte.MouseEvent, fx flatte.Effects[State]) bool {
	t := &s.terms
	p, base := termPaneOf(m.Target)
	switch base {
	case idTermBody, idTermBar, idTermHeader, idTermNew, idTermSplit:
	default:
		return false
	}
	m.Target = base
	tm := t.shownIn(p)
	if tm == nil {
		return false
	}
	if m.Button == flatte.MouseWheelUp || m.Button == flatte.MouseWheelDown {
		cur := t.cur
		t.cur = slices.Index(t.list, tm)
		s.terminalPress(*m, fx)
		t.cur = cur
		return true
	}
	if tm != t.current() {
		t.show(tm)
	}
	if base == idTermHeader && !t.splits.onTop(p) {
		s.focus.Select(int(PaneTerminal)) // only the top panes' headers drag the panel
		return true
	}
	return false
}

// termRect is the current terminal's rect of id in the last layout.
func (s *State) termRect(id string) (layout.Rect, bool) {
	r, ok := s.rects[tid(s.terms.pane(), id)]
	return r, ok
}

// adoptTerms takes the panel's geometry from a layout.
func (s *State) adoptTerms(rects map[string]layout.Rect, points map[string]layout.PointRect) {
	t := &s.terms
	for _, p := range t.splits.leaves() {
		for _, id := range []string{idTermBody, idTermBar, idTermTabs + ".view", idTermTabs + ".content"} {
			if r, ok := rects[tid(p, id)]; ok {
				s.rects[tid(p, id)] = r
			}
		}
		if r, ok := rects[tid(p, idTermBody)]; ok {
			pr, hasPoints := points[tid(p, idTermBody)]
			s.adoptTermSize(p, s.termGridSize(r, pr, hasPoints))
		}
		for _, i := range t.in(p) {
			if r, ok := rects[termTabPrefix+strconv.Itoa(i)]; ok {
				s.rects[termTabPrefix+strconv.Itoa(i)] = r
			}
		}
	}
}

// onTop reports whether pane p touches the top of the box; first and
// topRight are the top corners' panes.
func (b splitBox) onTop(p int) bool {
	if b.leaf() {
		return b.Pane == p
	}
	for i, k := range b.Kids {
		if i > 0 && b.Down {
			break
		}
		if k.onTop(p) {
			return true
		}
	}
	return false
}

func (b splitBox) first() int { return b.leaves()[0] }

func (b splitBox) topRight() int {
	for !b.leaf() {
		if b.Down {
			b = b.Kids[0]
		} else {
			b = b.Kids[len(b.Kids)-1]
		}
	}
	return b.Pane
}

// termPaneNode draws pane pn of the panel: its header (the terminals' tabs)
// and the shown one's screen.
func (s *State) termPaneNode(pn int, g bool, p *theme.Palette) layout.Node {
	t := &s.terms
	tm := t.shownIn(pn)
	active := s.focused() == PaneTerminal && pn == t.pane()
	header := s.termHeader(pn, tm, active, g)
	var body layout.Node = layout.Label{}
	bar := layout.ScrollBar{NodeBase: layout.NodeBase{ID: tid(pn, idTermBar)}}
	if tm != nil {
		// The screen fills the body in the terminal's face, its left
		// padding a cell of it.
		sel := tm.sel
		if tm.flash != nil { // a visual bell: the whole screen, as selected
			cols, rows := tm.screen.Size()
			sel = term.Span{From: tm.screen.At(tm.back, 0, 0), To: tm.screen.At(tm.back, cols, rows-1)}
		}
		hover := term.Span{}
		if s.terms.hover == tm {
			hover = s.terms.hoverSpan
		}
		text := layout.Text{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), PadLeft: 1}, String: tm.screen.RenderBack(tm.back, sel, p.TextSelection, hover), Face: layout.FaceTerminal}
		if x, y, ok := tm.screen.Cursor(); ok && active && !tm.exited && tm.back == 0 {
			text.Caret = &layout.Caret{X: x, Y: y}
		}
		body = text
		sb := tm.screen.Scrollback()
		bar.Offset, bar.Visible, bar.Total = sb-tm.back, tm.rows(), sb+tm.rows()
	}
	return layout.Col{
		NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)},
		Children: []layout.Node{
			header,
			layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), Box: underTabs}, Children: []layout.Node{
				layout.Col{NodeBase: layout.NodeBase{ID: tid(pn, idTermBody), W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{body}},
				bar, // always there, so the terminal's width never changes with it
			}},
		},
	}
}

// termDrag is a terminal's tab held: where the press was, and where it
// would land.
type termDrag struct {
	hold pointerHold
	tm   *terminal
	drop tabDrop
}

func (s *State) holdTermTab(tm *terminal, m flatte.MouseEvent) {
	s.termDrag = termDrag{tm: tm}
	s.termDrag.hold.press(m, moveDragThreshold)
}

// dragTermTab follows a held terminal tab: over another pane it would move
// there, near a pane's edge into a new pane on that side.
func (s *State) dragTermTab(m flatte.MouseEvent) {
	g, t := &s.termDrag, &s.terms
	x, y := m.Point()
	if !g.hold.move(m) {
		return
	}
	pane, zone := s.zoneAt(termSplitIDs, t.splits, x, y)
	switch own := g.tm.pane == pane; {
	case own && zone == dropInto, own && len(t.in(pane)) < 2,
		zone != dropInto && len(t.splits.leaves()) >= maxTermPanes:
		zone = dropNone
	}
	// Along the strips a tab goes into that pane, never beside it.
	for _, p := range t.splits.leaves() {
		if r, ok := s.rects[tid(p, idTermTabs+".view")]; ok && y >= float64(r.Y) && y < float64(r.Y+r.H) && x >= float64(r.X) && x < float64(r.X+r.W) {
			if pane, zone = p, dropInto; p == g.tm.pane {
				zone = dropNone
			}
		}
	}
	g.drop = tabDrop{pane: pane, zone: zone}
}

func (s *State) mouseTermTab(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	n, ok := rowOf(m.Target, termTabPrefix)
	if !ok || n >= len(s.terms.list) {
		return false
	}
	switch m.Button {
	case flatte.MouseLeft:
		tm := s.terms.list[n]
		s.terms.show(tm)
		s.holdTermTab(tm, m)
		return true
	case flatte.MouseMiddle:
		s.pointerCloseTerm(n, func() { s.requestCloseTerminal(n, fx) })
		return true
	}
	return false
}

func (s *State) dropTermTab() {
	g := s.termDrag
	if g.hold.moved && slices.Contains(s.terms.list, g.tm) {
		s.terms.move(g.tm, g.drop.pane, g.drop.zone)
	}
}

// idTermSplit is a terminal pane's split action.
const idTermSplit = "term.split"

// termSplitAction is the header's split button.
func termSplitAction(p int) layout.Node {
	return kit.Action{ID: tid(p, idTermSplit), Icon: layout.IconSidebarRight, Glyph: "◫", Tooltip: "Split right  ⌘\\  (down: ⇧⌘\\)"}.Layout()
}

// splitSides are the four ways to split, as menus offer them.
var splitSides = []struct {
	zone  dropZone
	label string
}{{dropRight, "Right"}, {dropLeft, "Left"}, {dropBottom, "Down"}, {dropTop, "Up"}}

// sideItems are the four sides as menu actions: act with arg and the side.
func sideItems(act, arg string, disabled bool) []flatte.MenuItem {
	var out []flatte.MenuItem
	for _, sd := range splitSides {
		it := action(act, strconv.Itoa(int(sd.zone))+":"+arg, sd.label)
		it.Disabled = disabled
		out = append(out, it)
	}
	return out
}

// sideArg reads a sideItems argument.
func sideArg(arg string) (dropZone, string, bool) {
	z, rest, ok := strings.Cut(arg, ":")
	n, err := strconv.Atoi(z)
	return dropZone(n), rest, ok && err == nil && n >= int(dropLeft) && n <= int(dropBottom)
}
