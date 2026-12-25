package app

import (
	"math"
	"slices"
	"strings"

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

// isWheel reports whether b is the wheel turning up or down.
func isWheel(b flatte.MouseButton) bool {
	return b == flatte.MouseWheelUp || b == flatte.MouseWheelDown
}

// glideList scrolls g, a list shown in the Scroll view with its content
// and rows named rowPrefix+…, when m is the wheel over one of them or over
// another of also (its pane). It reports whether it did.
func (s *State) glideList(g *glide, m flatte.MouseEvent, view, content, rowPrefix string, also ...string) bool {
	if !isWheel(m.Button) {
		return false
	}
	if m.Target != view && m.Target != content && !strings.HasPrefix(m.Target, rowPrefix) && !slices.Contains(also, m.Target) {
		return false
	}
	s.glideBy(g, m, view, content)
	return true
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

// inPane sets sc in a pane's inset. The inset is around the Scroll, not its
// own: its rect is then what shows, which paging, revealing and the
// scroll's end go by. Nor is it the content's: a long list's is thousands of
// rows tall, and a padded node is painted whole.
func inPane(sc layout.Scroll) layout.Node {
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), PanePadding: true}, Children: []layout.Node{sc}}
}

// scrolled places sc at g: the whole lines, then the rest in points.
func (s *State) scrolled(sc layout.Scroll, g glide) layout.Scroll {
	whole := math.Floor(g.at)
	sc.OffsetY = int(whole)
	sc.OffsetPoints = (g.at - whole) * s.line
	return sc
}
