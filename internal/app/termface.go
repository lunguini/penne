package app

import (
	"math"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/config"
)

// The terminal's font settings.
const (
	keyTermFont    = "terminal.font"
	keyTermSize    = "terminal.fontSize"
	keyTermSpacing = "terminal.lineSpacing"
)

// lineSpacingOptions are the Line spacing choice's values, in order; 1 is
// the code's spacing and saves nothing.
var lineSpacingOptions = []float64{1, 1.1, 1.2, 1.3, 1.5}

// shownTerminal is the terminal settings the window gets: a font family
// that is not installed is left to the code font, as the page says.
func (st *settingsState) shownTerminal() config.Terminal {
	t := st.cfg.Terminal
	t.Font = strings.TrimSpace(t.Font)
	if st.fonts.missing(t.Font) {
		t.Font = ""
	}
	return t
}

// frameTheme is the design the frame is drawn in: the appearance's, with
// the terminal's face.
func (st *settingsState) frameTheme(g bool) *theme.Theme {
	th := withTerminalFace(st.themeFor(st.shownAppearance()), st.shownTerminal())
	if th == nil && g { // a window draws in Penne's design, its shipped fonts included
		th = &defaultTheme
	}
	return th
}

// withTerminalFace is th (nil: the default design) with t's font, size
// and line spacing as its terminal face; th itself when t sets none.
func withTerminalFace(th *theme.Theme, t config.Terminal) *theme.Theme {
	font, pt, gap := strings.TrimSpace(t.Font), t.Points(), t.Spacing()
	if font == "" && pt == 0 && gap == 1 {
		return th
	}
	out := defaultTheme
	if th != nil {
		out = *th
	}
	out.TerminalFont = font
	out.Type.Terminal = theme.TextSpec{Size: pt, Weight: out.Type.Code.Weight}
	if gap != 1 {
		// Spaced from the line code has at the size: the design's code
		// line scaled to it.
		size := pt
		if size == 0 {
			size = out.Type.Code.Size
		}
		out.Type.Terminal.Line = math.Round(size * defaultTheme.Type.Code.Line / defaultTheme.Type.Code.Size * gap)
	}
	return &out
}

// termPointsShown is the terminal text size the page shows: the one set,
// else the code's.
func (st *settingsState) termPointsShown() float64 {
	if pt := st.cfg.Terminal.Points(); pt > 0 {
		return pt
	}
	return codeSize.shown(st.cfg.Appearance)
}

// setTermPoints sets the terminal text size; the code's saves nothing (the
// terminal follows the code size).
func (st *settingsState) setTermPoints(pt float64) {
	st.cfg.Terminal.FontSize = clampPoints(pt, codeSize.shown(st.cfg.Appearance))
}

// spacingChoice is the Line spacing control: the options, the one set
// selected (none for a value only the file has).
func spacingChoice(cur float64, open bool, highlighted int) layout.Node {
	seg := kit.Segmented{ID: setPrefix + keyTermSpacing, Selected: -1, Open: open, Highlighted: highlighted}
	for i, o := range lineSpacingOptions {
		seg.Options = append(seg.Options, strconv.FormatFloat(o, 'f', 1, 64))
		if o == cur {
			seg.Selected = i
		}
	}
	return seg.Layout()
}

// setSpacing takes the Line spacing choice's option (its index); it
// reports whether there is one.
func (st *settingsState) setSpacing(option string) bool {
	i, err := strconv.Atoi(option)
	if err != nil || i < 0 || i >= len(lineSpacingOptions) {
		return false
	}
	st.cfg.Terminal.LineSpacing = 0
	if v := lineSpacingOptions[i]; v != 1 {
		st.cfg.Terminal.LineSpacing = v
	}
	return true
}

// termCells is the terminal face's cell and the code's in points, from the
// last layout; ok is false in a terminal (cells are cells).
func (s *State) termCells() (term, code layout.CellSize, ok bool) {
	term, code = s.faces[layout.FaceTerminal], s.faces[layout.FaceCode]
	ok = term.Column > 0 && term.Line > 0 && code.Column > 0 && code.Line > 0
	return term, code, ok
}

// termGridSize is the size of a screen whose body is r (pr in points):
// the body less the left padding, in the terminal face's cells in a
// window.
func (s *State) termGridSize(r layout.Rect, pr layout.PointRect, hasPoints bool) layout.Rect {
	if term, _, ok := s.termCells(); ok && hasPoints {
		r = term.Cells(pr)
	}
	r.W-- // the screen's left padding
	return r
}

// termPoint is the screen cell under the pointer, unclamped: in the
// terminal face's cells in a window, from the pointer's points.
func (s *State) termPoint(m flatte.MouseEvent) (x, y int) {
	r, _ := s.termRect(idTermBody)
	return s.termPointAt(m, r)
}

// termPointAt maps a pointer in this terminal body to its screen cell.
func (s *State) termPointAt(m flatte.MouseEvent, r layout.Rect) (x, y int) {
	x, y = m.X-r.X, m.Y-r.Y
	if term, code, ok := s.termCells(); ok && m.HasPrecise {
		px, py := m.Point() // code cells
		x = int(math.Floor((px-float64(r.X))*code.Column/term.Column + 1e-9))
		y = int(math.Floor((py-float64(r.Y))*code.Line/term.Line + 1e-9))
	}
	return x - 1, y // less the left padding
}

// termLines is a wheel event's scroll in the terminal's lines: a
// trackpad's lines are the code's.
func (s *State) termLines(m flatte.MouseEvent) float64 {
	lines := m.ScrollLines()
	if term, code, ok := s.termCells(); ok && m.HasPrecise {
		lines *= code.Line / term.Line
	}
	return lines
}
