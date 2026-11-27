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

// maxTermPanes is the most terminal panes in a workspace.
const maxTermPanes = 8

// termPane is one terminal pane: the terminal it shows and
// how far its tabs are scrolled. Which terminals are in it is their own
// (terminal.pane); the active pane is the current terminal's.
type termPane struct {
	shown  *terminal
	scroll tabScroll
}

// Terminal pane content IDs: pane 0's are plain; pane i's begin
// "tpane<i>:".
const termPanePrefix = "tpane"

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

// moveTerminal puts tm in pane p, or in a new pane on zone's side of it.
// A pane left without terminals closes.
func (s *State) moveTerminal(tm *terminal, target splitRef, zone dropZone) {
	t := &s.terms
	from := tm.pane
	switch zone {
	case dropNone:
		return
	case dropInto:
		if !target.Term || target.Pane >= len(t.panes) || len(t.in(target.Pane)) == 0 {
			return
		}
		tm.pane = target.Pane
	default:
		if len(s.splits.leavesOf(true)) >= maxTermPanes || target.Term && len(t.in(from)) < 2 && target.Pane == from {
			return // no room, or alone beside its own place
		}
		n := len(s.splits.leavesOf(true))
		if !s.splits.insertRef(target, splitRef{Pane: n, Term: true}, zone == dropTop || zone == dropBottom, zone == dropLeft || zone == dropTop) {
			return
		}
		*t.at(n) = termPane{}
		tm.pane = n
	}
	t.show(tm)
	s.pruneTerminalPane(from)
}

// pruneTerminalPane closes pane p when no terminal is left in it.
func (s *State) pruneTerminalPane(p int) {
	t := &s.terms
	if len(t.in(p)) > 0 || !slices.Contains(s.splits.leavesOf(true), p) {
		return
	}
	for len(t.panes) <= p {
		t.panes = append(t.panes, termPane{})
	}
	s.splits.removeRef(splitRef{Pane: p, Term: true})
	t.panes = slices.Delete(t.panes, p, p+1)
	for _, tm := range t.list {
		if tm.pane > p {
			tm.pane--
		}
	}
}

// ensureTerminalLeaf adds the default bottom terminal pane when the
// workspace has none. Its weight matches the former panel's first-open size.
func (s *State) ensureTerminalLeaf() {
	if len(s.splits.leavesOf(true)) > 0 {
		return
	}
	n := 0
	if s.splits.empty() {
		s.splits = termLeafBox(n)
		return
	}
	frameH := s.frameH
	if frameH <= 0 {
		frameH = panelRows + minEditorRows + 2
	}
	termWeight := float64(s.termRows(frameH) + 1)
	editorWeight := float64(max(frameH-int(termWeight)-1, minEditorRows))
	if s.splits.Down {
		total := 0.0
		for _, k := range s.splits.Kids {
			total += k.weight()
		}
		for i := range s.splits.Kids {
			s.splits.Kids[i].Weight = editorWeight * s.splits.Kids[i].weight() / total
		}
		s.splits.Kids = append(s.splits.Kids, termLeafBox(n))
		s.splits.Kids[len(s.splits.Kids)-1].Weight = termWeight
		s.splits.Weight = editorWeight + termWeight
		return
	}
	root := s.splits
	root.Weight = editorWeight
	terminal := termLeafBox(n)
	terminal.Weight = termWeight
	s.splits = splitBox{Down: true, Weight: editorWeight + termWeight, Kids: []splitBox{root, terminal}}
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
	if len(s.splits.leavesOf(true)) >= maxTermPanes {
		return
	}
	p, was := tm.pane, t.shownIn(tm.pane)
	t.show(tm)
	fresh := s.startTerminal(tm.place(), "", fx)
	s.moveTerminal(fresh, splitRef{Pane: p, Term: true}, zone)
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
	tm := t.shownIn(p)
	if tm == nil {
		return false
	}
	if m.Button == flatte.MouseWheelUp || m.Button == flatte.MouseWheelDown {
		m.Target = base
		cur := t.cur
		t.cur = slices.Index(t.list, tm)
		s.terminalPress(*m, fx)
		t.cur = cur
		return true
	}
	if tm != t.current() {
		t.show(tm)
	}
	if base == idTermHeader {
		if _, _, ok := s.splits.borderBeforeTerminal(p); !ok {
			m.Target = base
			s.focus.Select(int(PaneTerminal))
			return true
		}
		return false
	}
	m.Target = base
	return false
}

// termRect is the current terminal's rect of id in the last layout.
func (s *State) termRect(id string) (layout.Rect, bool) {
	r, ok := s.rects[tid(s.terms.pane(), id)]
	return r, ok
}

// adoptTerms takes terminal geometry from a layout.
func (s *State) adoptTerms(rects map[string]layout.Rect, points map[string]layout.PointRect) {
	t := &s.terms
	for _, p := range s.splits.leavesOf(true) {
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

// termPaneNode draws terminal pane pn: its header (the terminals' tabs)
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
	ref, zone := s.zoneAt(s.workspaceTree(), x, y)
	switch {
	case zone == dropInto && !ref.Term:
		zone = dropNone
	case zone == dropInto && ref.Pane == g.tm.pane:
		zone = dropNone
	case zone != dropInto && ref.Term && ref.Pane == g.tm.pane && len(t.in(g.tm.pane)) < 2:
		zone = dropNone
	case zone != dropInto && len(s.splits.leavesOf(true)) >= maxTermPanes:
		zone = dropNone
	}
	// Along the strips a tab goes into that pane, never beside it.
	for _, p := range s.splits.leavesOf(true) {
		if r, ok := s.rects[tid(p, idTermTabs+".view")]; ok && y >= float64(r.Y) && y < float64(r.Y+r.H) && x >= float64(r.X) && x < float64(r.X+r.W) {
			ref, zone = splitRef{Pane: p, Term: true}, dropInto
			if p == g.tm.pane {
				zone = dropNone
			}
		}
	}
	g.drop = tabDrop{pane: ref.Pane, term: ref.Term, zone: zone}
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
		s.moveTerminal(g.tm, splitRef{Pane: g.drop.pane, Term: g.drop.term}, g.drop.zone)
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
