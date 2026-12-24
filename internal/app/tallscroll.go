package app

import (
	"math"
	"sort"
	"unicode/utf8"

	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/livemd"
)

// A tall view (live Markdown in a window, tall) has rows of their real
// heights: a heading's zoom, a fence's smaller label, and the picture,
// diagram or table drawn under a line. One model of those heights moves
// it every way. Its place is a row (top) and how far into that row it is
// scrolled, in lines (frac), which passes a whole line when the row has
// something drawn under it, so the view can stop part way through a
// picture taller than itself. The wheel and trackpad (glideTall), pages
// (pageTall), the caret kept in view (showTall), jumps (centreTall), the
// file's end (tallEnd) and the scroll bar (tallBar, tallHeights) all go
// through it. Without soft wrap a row is a line (lineRows gives one), so
// the same walk serves both.

// rowSpan is row r's height in lines: its line's zoom and, with room,
// what is drawn under the line's last row.
func (v paneView) rowSpan(r vrow, withRoom bool) float64 {
	h := v.ownHeight(r.line)
	if withRoom {
		if rows, _ := v.lineRows(r.line); r.sub == len(rows)-1 {
			h += v.pictureRoom(r.line)
		}
	}
	return h
}

// viewLines is the view's height in lines.
func (v paneView) viewLines() float64 { return float64(max(v.rows, 1)) }

// placeTall puts a tall view's top at, lines into row top (past it onto
// the rows below, before it onto those above), within the file: no
// higher than its start, and no lower than its end (tallEnd).
func (v paneView) placeTall(top vrow, at float64) {
	if at != at || math.IsInf(at, 0) {
		at = 0
	}
	for at < 0 {
		prev, moved := v.step(top, -1)
		if moved == 0 {
			at = 0
			break
		}
		top, at = prev, at+v.rowSpan(prev, true)
	}
	for at > 0 {
		h := v.rowSpan(top, true)
		if at < h {
			break
		}
		next, moved := v.step(top, 1)
		if moved == 0 { // past the end: held at it below
			at = 0
			break
		}
		top, at = next, at-h
	}
	if v.nearEnd(top) {
		if end, endAt := v.tallEnd(); end.before(top) || end == top && at > endAt {
			top, at = end, endAt
		}
	}
	v.setTop(top)
	v.pane.frac = at
}

// nearEnd reports whether the view's end could be in reach from row top:
// fewer visible lines after it than could fill the view at their
// smallest (a closing fence's zoom), so the far side of a file skips the
// walk back from its end.
func (v paneView) nearEnd(top vrow) bool {
	d := v.file.doc
	n := d.Lines()
	after := (n - d.HiddenBefore(n)) - (top.line - d.HiddenBefore(top.line))
	return float64(after)*fenceScale <= v.viewLines()+1
}

// glideTall scrolls a tall view d lines of real height toward the end
// (back when negative), as finely as d says.
func (v paneView) glideTall(d float64) {
	if d != d {
		return
	}
	v.placeTall(v.top(), v.pane.frac+d)
}

// clampTall keeps a tall view's place within the file and its row, as
// heights change (a picture loads, the width changes).
func (v paneView) clampTall() {
	f := v.file
	f.scroll, f.left = min(max(f.scroll, 0), f.doc.Lines()-1), 0
	v.placeTall(v.top(), f.frac)
}

// tallEnd is the furthest a tall view scrolls: the last row, and what is
// drawn under it, ending at the view's bottom (as source mode stops with
// its last line there); the file's start when it all fits.
func (v paneView) tallEnd() (vrow, float64) {
	rows := v.viewLines()
	r := v.lastRow()
	h := v.rowSpan(r, true)
	for h < rows-1e-9 {
		prev, moved := v.step(r, -1)
		if moved == 0 {
			return r, 0
		}
		r, h = prev, h+v.rowSpan(prev, true)
	}
	return r, max(h-rows, 0)
}

// tallAbove is the place h lines above row r's top: a row and how far
// into it, or the file's start.
func (v paneView) tallAbove(r vrow, h float64) (vrow, float64) {
	acc := 0.0
	for acc < h {
		prev, moved := v.step(r, -1)
		if moved == 0 {
			return r, 0
		}
		r, acc = prev, acc+v.rowSpan(prev, true)
	}
	return r, acc - max(h, 0)
}

// tallBelow is how far row b's top is below row a's, in lines, while
// within limit; ok is false past it, or when b is above a.
func (v paneView) tallBelow(a, b vrow, limit float64) (h float64, ok bool) {
	if b.before(a) {
		return 0, false
	}
	for a.before(b) {
		h += v.rowSpan(a, true)
		if h > limit {
			return h, false
		}
		next, moved := v.step(a, 1)
		if moved == 0 {
			break
		}
		a = next
	}
	return h, true
}

// showTall scrolls a tall view as little as shows row c (the caret's)
// whole: its top at the view's top when above it, its bottom at the
// view's bottom when below. The last row shows the file's end, what is
// drawn under it included.
func (v paneView) showTall(c vrow) {
	if top := v.top(); c.before(top) || c == top && v.pane.frac > 0 {
		v.placeTall(c, 0)
		return
	}
	if v.rowShown(c) {
		return
	}
	if c == v.lastRow() {
		end, at := v.tallEnd()
		v.placeTall(end, at)
		return
	}
	r, at := v.tallAbove(c, v.viewLines()-v.rowSpan(c, false))
	v.placeTall(r, at)
}

// caretShown reports whether the caret's own row is whole in a tall view.
func (v paneView) caretShown() bool { return v.rowShown(v.rowOf(v.file.doc.Cursor())) }

// rowShown reports whether row c's own part is whole in a tall view, at
// the rows' real heights.
func (v paneView) rowShown(c vrow) bool {
	top, frac := v.top(), v.pane.frac
	if c.before(top) || c == top && frac > 0 {
		return false
	}
	y, ok := v.tallBelow(top, c, v.viewLines()+frac)
	return ok && y-frac+v.rowSpan(c, false) <= v.viewLines()+1e-6
}

// centreTall puts row c lines lines below the view's top (a jump's
// target, half a view down as source mode puts it), by real heights.
func (v paneView) centreTall(c vrow, lines int) {
	r, at := v.tallAbove(c, float64(lines))
	v.placeTall(r, at)
}

// tallRows is the rows a tall view draws, top first: each whose top is
// above the view's bottom.
func (v paneView) tallRows() []vrow {
	view := v.viewLines()
	out := make([]vrow, 0, max(v.rows, 1)+1)
	r, y := v.top(), -v.pane.frac
	for y < view && len(out) < maxRenderedLines {
		out = append(out, r)
		y += v.rowSpan(r, true)
		next, moved := v.step(r, 1)
		if moved == 0 {
			break
		}
		r = next
	}
	return out
}

// tallRowAt is the row holding the point h lines below row r's top
// (above when negative), or past: -1 before the file's start, 1 after its
// end. A point in the room under a line (a picture) gives the row past
// that room in h's direction: the one below it going down, the line it
// is under going up.
func (v paneView) tallRowAt(r vrow, h float64) (vrow, int) {
	at := 0.0 // r's top, from the start point
	if h < 0 {
		for at > h {
			prev, moved := v.step(r, -1)
			if moved == 0 {
				return r, -1
			}
			r = prev
			at -= v.rowSpan(r, true)
		}
		return r, 0 // within r: its own row, or the room under it
	}
	for {
		own, span := v.rowSpan(r, false), v.rowSpan(r, true)
		if h < at+own {
			return r, 0
		}
		next, moved := v.step(r, 1)
		if moved == 0 {
			return r, 1
		}
		if h < at+span { // the room under r: the row after it
			return next, 0
		}
		r, at = next, at+span
	}
}

// pageTall is Page Down (dir 1) or Up (-1) in a tall view: the view
// moves its height less a line, as source mode's page does, and each
// caret as far, keeping its column (tallRowAt); past the file's start or
// end, to it. ensureVisible then keeps the caret's row in view.
func (s *State) pageTall(dir int, extend bool) {
	v := s.paneView(s.pane)
	page := float64(dir) * max(v.viewLines()-1, 1)
	v.glideTall(page)
	d := v.file.doc
	d.VerticalBy(dir, extend, v.rowX, func(p buffer.Pos, _, x int) buffer.Pos {
		r, past := v.tallRowAt(v.rowOf(p), page)
		switch {
		case past < 0:
			return buffer.Pos{}
		case past > 0:
			last := d.Lines() - 1
			return buffer.Pos{Line: last, Col: len(d.Line(last))}
		}
		return v.atRowX(r, x)
	})
}

// tallHeights is a tall view's height line by line, for its scroll bar:
// each visible line's zoom, rows and what is drawn under it, in lines
// (rowHeights over the visible lines). A line's rows are estimated from
// its length (wrapping every line would measure the whole file); the
// lines in view take their real rows (tallBar). It is made again only
// when what it reads changes (heightsKey).
type tallHeights struct {
	key heightsKey
	rowHeights
}

// heightsKey is what a tall view's heights depend on. An edit to a large
// file keeps its decoration with its text (followLive): its heights follow
// when the edit's parse lands, a new decoration.
type heightsKey struct {
	doc              *livemd.Doc
	caretFence       int // the caret's line in a code block (its fence shows as source), else -1
	hidden           int // lines folded or collapsed (a drawn table, a diagram)
	drawn            int // State.drawn: pictures and diagrams landed
	cols             int
	wrap, prose      bool
	line, width, sig float64
}

// heights is the view's tallHeights, made again when stale.
func (v paneView) heights() *tallHeights {
	f, s := v.file, v.state
	caret := f.doc.Cursor().Line
	if !v.line(caret).Code {
		caret = -1
	}
	n := f.doc.Lines()
	var d *livemd.Doc
	if f.live != nil {
		d = f.live.doc
	}
	key := heightsKey{doc: d, caretFence: caret, hidden: f.doc.HiddenBefore(n), drawn: s.drawn, cols: v.wrapCols(),
		wrap: v.softWrap(), prose: v.prose(), line: s.line, width: v.textPoints(), sig: s.proseSig}
	h := &v.pane.heights
	if h.key == key && h.tops != nil {
		return h
	}
	lines := f.doc.Text().LinesRange(nil, 0, n)
	per := v.rowLength()
	dl := f.decoration()
	heights := make([]float64, 0, n-key.hidden)
	for i := v.nextLine(0); i < n; i = v.nextLine(i + 1) {
		if dl == nil || i >= len(dl.Lines) || v.tallLine(dl, i) {
			heights = append(heights, v.estimatedRows(i, lines[i], per)*v.ownHeight(i)+v.pictureRoom(i))
			continue
		}
		rows := 1.0
		if l := &dl.Lines[i]; key.wrap {
			rows = wrappedRows(lines[i], per.of(key.prose && !l.Plain))
		}
		heights = append(heights, rows)
	}
	*h = tallHeights{key: key, rowHeights: sizeRows(heights)}
	return h
}

// tallLine reports whether line i of decoration d can be other than its
// rows' height: a heading, a code block's line (a fence's label), a
// picture, a diagram or table drawn under it, or the line before a fence
// (its label's room).
func (v paneView) tallLine(d *livemd.Doc, i int) bool {
	l := &d.Lines[i]
	if l.Level > 0 || l.Code || l.Src != "" || l.Diagram.Source != "" || i+1 < len(d.Lines) && d.Lines[i+1].Code {
		return true
	}
	_, ok := v.collapsedAfter(i)
	return ok
}

// rowLength is how many characters a row of the view holds without zoom:
// a code line's, a column each, and a prose line's, at the UI font's
// average width (proseSample).
type rowLength struct{ code, prose float64 }

func (r rowLength) of(prose bool) float64 {
	if prose {
		return r.prose
	}
	return r.code
}

func (v paneView) rowLength() rowLength {
	cols := float64(v.wrapCols())
	per := rowLength{cols, cols}
	if s := v.state; s.proseSig > 0 && s.codeColumn() > 0 {
		per.prose = cols * s.codeColumn() / (s.proseSig / float64(2*len(proseSample)))
	}
	return per
}

// estimatedRows is how many rows line i (its source, text) wraps to,
// from its length (per: rowLength) at its zoom.
func (v paneView) estimatedRows(i int, text string, per rowLength) float64 {
	if !v.softWrap() {
		return 1
	}
	return wrappedRows(text, per.of(v.proseLine(i))/v.lineScale(i))
}

// wrappedRows is the rows text takes at per characters a row: one at
// least.
func wrappedRows(text string, per float64) float64 {
	if text == "" {
		return 1
	}
	return max(math.Ceil(float64(utf8.RuneCountInString(text))/max(per, 1)), 1)
}

// at is the height above row r's line in lines, by h.
func (h *tallHeights) at(v paneView, line int) float64 {
	k := line - v.file.doc.HiddenBefore(line)
	return h.tops[min(max(k, 0), len(h.heights))]
}

// tallOffset is where a tall view's top is in its heights, in lines: the
// heights above its top line, and as far through that line's height as
// the view is through the line's real rows.
func (v paneView) tallOffset(h *tallHeights) float64 {
	top := v.top()
	at := h.at(v, top.line)
	rows, _ := v.lineRows(top.line)
	real, into := 0.0, v.pane.frac
	for k := range rows {
		span := v.rowSpan(vrow{top.line, k}, true)
		real += span
		if k < top.sub {
			into += span
		}
	}
	if k := top.line - v.file.doc.HiddenBefore(top.line); real > 0 && k < len(h.heights) {
		at += into / real * h.heights[k]
	}
	return at
}

// tallBar is a tall view's scroll bar, in points: its heights, and where
// in them the view is; at the view's end, the bar's.
func (v paneView) tallBar() (offset, visible, total int) {
	h := v.heights()
	unit := v.state.line
	visible = int(math.Round(v.viewLines() * unit))
	total = max(int(math.Round(h.tops[len(h.heights)]*unit)), visible)
	offset = int(math.Round(v.tallOffset(h) * unit))
	if end, at := v.tallEnd(); v.top() == end && math.Abs(v.pane.frac-at) < 1e-6 {
		offset = total - visible
	}
	return min(max(offset, 0), total-visible), visible, total
}

// tallBarTo scrolls a tall view so its top is at lines of its heights
// (tallBar's measure): the line there, as far into its real rows as
// lines is into its height.
func (v paneView) tallBarTo(lines float64) {
	h := v.heights()
	n := len(h.heights)
	if n == 0 {
		return
	}
	k := min(sort.Search(n, func(k int) bool { return h.tops[k+1] > lines }), n-1)
	line := v.file.doc.VisibleLineAt(k)
	through := 0.0
	if h.heights[k] > 0 {
		through = min(max((lines-h.tops[k])/h.heights[k], 0), 1)
	}
	rows, _ := v.lineRows(line)
	real := 0.0
	for k := range rows {
		real += v.rowSpan(vrow{line, k}, true)
	}
	v.placeTall(vrow{line: line}, through*real)
}

// tallNode is a tall view's code grid scrolled by its frac, which may pass
// a line: in a window's Scroll, the grid as tall as the view and the part
// scrolled past, moved up by it in points.
func (v paneView) tallNode(code layout.Text) layout.Node {
	pts := v.pane.frac * v.state.line
	view := v.state.pointRects[v.id(idEditorBody)].H
	if view <= 0 {
		view = v.viewLines() * v.state.line
	}
	code.OffsetY = 0
	code.H = layout.Points(int(math.Ceil(view + pts + v.state.line)))
	return layout.Scroll{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, OffsetPoints: pts, Child: code}
}
