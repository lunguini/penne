package app

import (
	"math"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
)

// glide is a scrolled list's place (Settings, Agents, Changed Files): the
// lines scrolled past. A terminal keeps it whole; a window moves it by any
// fraction and stops it exactly at the content's end, from point geometry.
type glide struct {
	at    float64
	wheel float64 // whole-line scrolling's remainder
}

// lines is how far m scrolls, in lines: a terminal's notch is wheelLines.
func wheelBy(m flatte.MouseEvent) float64 {
	n := m.ScrollLines()
	if !m.HasPrecise {
		n *= wheelLines
	}
	return n
}

// smooth reports scrolling by fractions of a line: a window's trackpad,
// unless line-by-line scrolling is on.
func (s *State) smooth(m flatte.MouseEvent) bool {
	return s.line > 0 && m.HasPrecise && !s.settings.cfg.Editor.StepScroll
}

// glideBy scrolls g by m within the Scroll view showing content.
func (s *State) glideBy(g *glide, m flatte.MouseEvent, view, content string) {
	n := wheelBy(m)
	if !s.smooth(m) {
		g.wheel += n
		n = float64(int(g.wheel)) // toward zero, keeping the remainder's sign
		g.wheel -= n
	}
	g.at = s.clampGlide(g.at+n, view, content)
}

// clampGlide keeps at within view's content: in points in a window, where
// whole lines would stop short of the end, in rows in a terminal.
func (s *State) clampGlide(at float64, view, content string) float64 {
	if v, ok := s.pointRects[view]; ok && s.line > 0 {
		end := max((s.pointRects[content].H-v.H)/s.line, 0)
		return clampScrollOffset(at, end)
	}
	if math.IsNaN(at) {
		at = 0
	}
	return float64(layout.ClampScroll(int(at), s.rects[view].H, s.rects[content].H))
}

// clampScrollOffset bounds a point or row offset, sending NaN to the top.
func clampScrollOffset(offset, end float64) float64 {
	if math.IsNaN(offset) {
		return 0
	}
	return min(max(offset, 0), max(end, 0))
}

// glideLines is view and content's heights in lines, fractional in a
// window.
func (s *State) glideLines(view, content string) (v, c float64) {
	if pv, ok := s.pointRects[view]; ok && s.line > 0 {
		return pv.H / s.line, s.pointRects[content].H / s.line
	}
	return float64(s.rects[view].H), float64(s.rects[content].H)
}

// scrolled places sc at g: the whole lines, then the rest in points.
func (s *State) scrolled(sc layout.Scroll, g glide) layout.Scroll {
	whole := math.Floor(g.at)
	sc.OffsetY = int(whole)
	sc.OffsetPoints = (g.at - whole) * s.line
	return sc
}
