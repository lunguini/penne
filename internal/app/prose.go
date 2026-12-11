package app

import (
	"math"

	"github.com/rivo/uniseg"

	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/livemd"
	"github.com/lunguini/penne/internal/markdown"
)

// A live Markdown tab in a window sets its prose in the UI font (the
// Markdown font setting): paragraphs, headings, lists, quotes and links
// proportional; inline code, code blocks, a table's or HTML's source and
// the gutter in the code font. Flatte places each prose row's columns at
// measured points (layout.Text.Prose, measured by
// LayoutEvent.MeasureProse) and the view works in the same numbers: such
// a tab always wraps, its rows by points (editor.WrapX); the caret's goal
// across rows is in points (rowX); a click goes to the nearest column
// (proseCell). Everything else stays in cells, which Flatte places.

// goalUnit is how finely rowX measures a caret's goal across rows: in
// 1/goalUnit of a code column.
const goalUnit = 64

// prose reports whether v sets live Markdown's prose in the UI font: a
// live tab in a window that measures it, unless the setting says code.
func (v paneView) prose() bool {
	return v.tall() && v.state.measure != nil && v.state.codeColumn() > 0 && v.state.settings.cfg.Editor.MarkdownFont != config.MarkdownFontCode
}

// proseLine reports whether line i is set in the UI font: not a code
// block's line, nor a table's or HTML's source.
func (v paneView) proseLine(i int) bool {
	if !v.prose() {
		return false
	}
	l := v.line(i)
	return !l.Code && !l.Plain
}

// codeColumn is a code column's width in points (0: not a window).
func (s *State) codeColumn() float64 { return s.faces[layout.FaceCode].Column }

// measuredLine is a prose line's display text set in the UI font: xs is
// the x of each byte boundary in points (len(text)+1), code whether a
// byte is set in the code font, space a space's width (a wrapped row's
// indent is spaces).
type measuredLine struct {
	xs    []float64
	code  []bool
	space float64
}

// fontBits are the faces a prose byte can be set in.
type fontBits uint8

const (
	fontBold fontBits = 1 << iota
	fontItalic
	fontCode
)

// measureLine is line i's display dl as a window sets it in the UI font:
// its runs' bold, italic and inline code, as liveRuns draws them (a
// heading's text all bold), at the line's zoom.
func (v paneView) measureLine(i int, dl livemd.Display) measuredLine {
	l := v.line(i)
	bits := make([]fontBits, len(dl.Text))
	for _, r := range l.Runs {
		var b fontBits
		switch {
		case l.Level > 0: // as livePalette.run draws a heading: bold only
			continue
		case r.Style&markdown.Mono != 0:
			b = fontCode
		}
		if r.Style&markdown.Bold != 0 {
			b |= fontBold
		}
		if r.Style&markdown.Italic != 0 {
			b |= fontItalic
		}
		for k := min(dl.Disp(r.Start), len(bits)); k < min(dl.Disp(r.End), len(bits)); k++ {
			bits[k] |= b
		}
	}
	if l.Level > 0 {
		for k := range bits {
			bits[k] = fontBold
		}
	}
	var runs []layout.Run
	for a := 0; a < len(bits); {
		z := a + 1
		for z < len(bits) && bits[z] == bits[a] {
			z++
		}
		st := layout.TextStyle{Bold: bits[a]&fontBold != 0, Italic: bits[a]&fontItalic != 0}
		if bits[a]&fontCode != 0 {
			st.Role = layout.TextCode
		}
		runs = append(runs, layout.Run{Text: dl.Text[a:z], Style: st})
		a = z
	}
	scale := v.lineScale(i)
	m := measuredLine{xs: v.state.measure(runs, scale), code: make([]bool, len(bits))}
	if len(m.xs) != len(dl.Text)+1 { // a measure that does not keep its word: as cells
		m.xs = make([]float64, len(dl.Text)+1)
		for k := range m.xs {
			m.xs[k] = float64(k) * v.state.codeColumn() * scale
		}
	}
	for k, b := range bits {
		m.code[k] = b&fontCode != 0
	}
	if sp := v.state.measure([]layout.Run{{Text: " "}}, scale); len(sp) == 2 {
		m.space = sp[1]
	}
	return m
}

// proseRow is row r of a prose line as Flatte places it (layout.ProseLine):
// its indent's cells (a row after the first), then each grapheme's cells
// at its measured points, a wide one's spread evenly; inline code's
// columns in Code. ok is false for a line set in cells.
func (v paneView) proseRow(r vrow, dl livemd.Display) (layout.ProseLine, bool) {
	if !v.proseLine(r.line) {
		return layout.ProseLine{}, false
	}
	m := v.measureLine(r.line, dl)
	rows, indent := v.lineRowsOf(r.line, &dl, &m)
	return v.proseRowOf(r, dl, &m, rows, indent)
}

// proseRowOf is proseRow with the line's measure m (nil: not a prose
// line) and its rows.
func (v paneView) proseRowOf(r vrow, dl livemd.Display, measured *measuredLine, rows []editor.Row, indent int) (layout.ProseLine, bool) {
	if measured == nil {
		return layout.ProseLine{}, false
	}
	m := *measured
	k := min(r.sub, len(rows)-1)
	start, end := rows[k].Start, len(dl.Text)
	if k+1 < len(rows) {
		end = rows[k+1].Start
	}
	xs := []float64{0}
	pad := 0.0
	if k > 0 {
		for range indent {
			pad += m.space
			xs = append(xs, pad)
		}
	}
	var out layout.ProseLine
	tabs := v.state.tabStops()
	col := rows[k].Col
	for b, state := start, -1; b < end; {
		var g string
		g, _, _, state = uniseg.FirstGraphemeClusterInString(dl.Text[b:end], state)
		next := tabs.Advance(col, g)
		x0, x1 := pad+m.xs[b]-m.xs[start], pad+m.xs[b+len(g)]-m.xs[start]
		from := len(xs) - 1
		for c := 1; c <= next-col; c++ {
			xs = append(xs, x0+(x1-x0)*float64(c)/float64(next-col))
		}
		if m.code[b] && len(xs)-1 > from {
			if n := len(out.Code); n > 0 && out.Code[n-1][1] == from {
				out.Code[n-1][1] = len(xs) - 1
			} else {
				out.Code = append(out.Code, [2]int{from, len(xs) - 1})
			}
		}
		col, b = next, b+len(g)
	}
	out.X = xs
	return out, true
}

// proseFill is how many columns prose row pl of line i fills to reach the
// view's right edge: its own, then cells at its zoom (a line's fill, the
// caret line's shading, ends at the edge, not at a count of cells).
func (v paneView) proseFill(pl layout.ProseLine, i int) int {
	cell := v.state.codeColumn() * v.lineScale(i)
	room := float64(v.textCols())*v.state.codeColumn() - pl.X[len(pl.X)-1]
	return len(pl.X) + max(int(math.Ceil(room/cell)), 0) // a cell more: the rect ends past whole cells
}

// rowPoints is how far into its row p is drawn on a prose line, in
// points: its row's indent and the text before it.
func (v paneView) rowPoints(p, start int, m measuredLine, k, indent int) float64 {
	x := m.xs[p] - m.xs[start]
	if k > 0 {
		x += float64(indent) * m.space
	}
	return x
}

// proseCell is the column of prose row r nearest x code columns past the
// gutter (a click): the boundary between its columns closest to it.
func (v paneView) proseCell(r vrow, x float64) (int, bool) {
	pl, ok := v.proseRow(r, v.display(r.line))
	if !ok {
		return 0, false
	}
	at := x * v.state.codeColumn()
	for c := 0; c+1 < len(pl.X); c++ {
		if at < (pl.X[c]+pl.X[c+1])/2 {
			return c, true
		}
	}
	return len(pl.X) - 1, true
}

// nearestByte is the grapheme boundary of text in [from, to] whose x
// (xs, from from's) is nearest at.
func nearestByte(text string, xs []float64, from, to int, at float64) int {
	best, dist := from, math.Inf(1)
	for b, state := from, -1; ; {
		if d := math.Abs(xs[b] - xs[from] - at); d < dist {
			best, dist = b, d
		}
		if b >= to {
			return best
		}
		var g string
		g, _, _, state = uniseg.FirstGraphemeClusterInString(text[b:to], state)
		b += len(g)
	}
}

// proseSample is measured to tell one prose measure from another.
const proseSample = "Hamburgefonstiv **"

// setMeasure keeps a window's prose measure (LayoutEvent.MeasureProse),
// and a sample measured by it, so wrapped rows from another font are not
// taken for its own.
func (s *State) setMeasure(m layout.ProseMeasure) {
	s.measure, s.proseSig = m, 0
	if m == nil {
		return
	}
	if xs := m([]layout.Run{{Text: proseSample}, {Text: proseSample, Style: layout.TextStyle{Bold: true}}}, 1); len(xs) > 0 {
		s.proseSig = xs[len(xs)-1]
	}
}
