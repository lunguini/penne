package app

import (
	"math"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/term"
)

func (s *State) terminalModifiers(ev flatte.ModifiersEvent) {
	if ev.Window != "" {
		return
	}
	s.terms.mods = ev.Mod
	s.refreshTerminalHover()
}

func (s *State) terminalHover(m flatte.MouseEvent) {
	s.terms.pointer, s.terms.pointerSet = m, true
	s.terms.mods = m.Mod
	s.refreshTerminalHover()
}

func (s *State) refreshTerminalHover() {
	t := &s.terms
	t.hover, t.hoverSpan = nil, term.Span{}
	if !t.pointerSet || !t.mods.Contains(flatte.ModSuper) {
		return
	}
	pane, base, other := paneOf(t.pointer.Target)
	if !other {
		pane = s.pane
	}
	if base != idTermBody {
		return
	}
	tm := s.terminalAtPane(pane)
	if tm == nil {
		return
	}
	id := paneID(pane) + idTermBody
	if pane == s.pane {
		id = idTermBody
	}
	r, ok := s.rects[id]
	if !ok {
		r = t.pointer.TargetRect
	}
	x, y := s.termHoverPoint(t.pointer, r)
	cols, rows := tm.screen.Size()
	if cols <= 0 || rows <= 0 {
		return
	}
	x, y = min(max(x, 0), cols-1), min(max(y, 0), rows-1)
	span, ok := tm.screen.LinkSpanAt(tm.screen.At(tm.back, x, y))
	if ok {
		t.hover, t.hoverSpan = tm, span
	}
}

func (s *State) termHoverPoint(m flatte.MouseEvent, r layout.Rect) (x, y int) {
	x, y = m.X-r.X, m.Y-r.Y
	if termFace, code, ok := s.termCells(); ok && m.HasPrecise {
		px, py := m.Point()
		x = int(math.Floor((px-float64(r.X))*code.Column/termFace.Column + 1e-9))
		y = int(math.Floor((py-float64(r.Y))*code.Line/termFace.Line + 1e-9))
	}
	return x - 1, y
}
