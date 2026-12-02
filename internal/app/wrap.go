package app

import (
	"math"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/syntax"
)

// Soft wrap shows a line too long for the code view on as many rows as it
// takes (editor.Wrap), and the view works in those rows: drawing, the
// caret, clicks, scrolling, and moving up and down. The view's top is a
// line and the byte its top row starts at (scroll, scrollCol), so a new
// width keeps the place. Lines are wrapped as they are reached, never the
// whole file: the scroll bar still counts lines.

// vrow is a row of the code view: a line, and which of its rows.
type vrow struct{ line, sub int }

func (a vrow) before(b vrow) bool { return a.line < b.line || a.line == b.line && a.sub < b.sub }

// oneRow is a line that is not wrapped.
var oneRow = []editor.Row{{}}

// softWrap reports whether the code view wraps lines: the setting, once a
// layout has given the view's width.
func (s *State) softWrap() bool { return s.paneView(s.pane).softWrap() }

// toggleSoftWrap turns soft wrap on or off and saves the setting.
func (s *State) toggleSoftWrap(fx flatte.Effects[State]) {
	s.settings.cfg.Editor.SoftWrap = !s.settings.cfg.Editor.SoftWrap
	s.wrapChanged()
	s.saveSettings(fx)
}

// wrapChanged keeps every view's place once soft wrap is turned on or off:
// the same top line, and the cursor in view.
func (s *State) wrapChanged() {
	for i := range s.panes {
		s.panes[i].col, s.panes[i].left = 0, 0
	}
	s.ensureVisible()
}

// wrapKey is a file at a width: panes of one file can differ.
type wrapKey struct {
	path  string
	width int
	tabs  editor.Tabs // rows wrapped at other stops are not these
}

// wrapped is a line's rows, with the text they were made from.
type wrapped struct {
	text   string
	rows   []editor.Row
	indent int
}

// wrapCache keeps lines' rows as they are wrapped, by file and width. An
// entry counts only while its line's text is the same, so an edit, an
// undo, or a reload never shows stale rows; a new width has its own.
type wrapCache struct {
	by map[wrapKey]map[int]wrapped
}

const (
	wrapCacheLines  = 1 << 14 // lines kept for one file and width
	wrapCacheWidths = 16      // files and widths kept
)

func (c *wrapCache) rows(key wrapKey, i int, line string) ([]editor.Row, int) {
	if c == nil {
		return key.tabs.Wrap(line, key.width)
	}
	m := c.by[key]
	if w, ok := m[i]; ok && w.text == line {
		return w.rows, w.indent
	}
	if m == nil || len(m) >= wrapCacheLines {
		if c.by == nil || len(c.by) >= wrapCacheWidths {
			c.by = map[wrapKey]map[int]wrapped{}
		}
		m = map[int]wrapped{}
		c.by[key] = m
	}
	rows, indent := key.tabs.Wrap(line, key.width)
	m[i] = wrapped{text: line, rows: rows, indent: indent}
	return rows, indent
}

func (v paneView) wrapCols() int { return max(v.textCols()-1, 1) }

// lineRows is line i's rows in the code view, and its continuation rows'
// indent: one row unless wrapping. A live Markdown line wraps as it is
// shown, its markers hidden; rows are in display bytes (toSrc maps back).
func (v paneView) lineRows(i int) ([]editor.Row, int) {
	f := v.file
	if !v.softWrap() || i < 0 || i >= f.doc.Lines() {
		return oneRow, 0
	}
	cols := v.wrapCols()
	if scale := v.ownHeight(i); scale > 1 { // a window's heading: wider columns, fewer to a row
		cols = max(int(float64(cols)/scale), 1)
	}
	return v.state.wraps.rows(wrapKey{f.path, cols, f.doc.Tabs()}, i, v.lineText(i))
}

func (s *State) lineRows(i int) ([]editor.Row, int) { return s.paneView(s.pane).lineRows(i) }

// step is the row n rows below r (above when n is negative), stopping at
// the first and the last; moved is how far it went.
func (v paneView) step(r vrow, n int) (to vrow, moved int) {
	for n > 0 {
		rows, _ := v.lineRows(r.line)
		left := len(rows) - 1 - r.sub
		if left >= n {
			r.sub += n
			return r, moved + n
		}
		next := v.nextLine(r.line + 1) // a fold's hidden lines are not rows
		if next >= v.file.doc.Lines() {
			r.sub = len(rows) - 1
			return r, moved + left
		}
		moved, n = moved+left+1, n-left-1
		r = vrow{next, 0}
	}
	for n < 0 {
		if r.sub >= -n {
			r.sub += n
			return r, moved + n
		}
		prev := v.prevLine(r.line - 1)
		if prev < 0 {
			moved -= r.sub
			r.sub = 0
			return r, moved
		}
		moved, n = moved-r.sub-1, n+r.sub+1
		r.line = prev
		rows, _ := v.lineRows(r.line)
		r.sub = len(rows) - 1
	}
	return r, moved
}

func (s *State) step(r vrow, n int) (vrow, int) { return s.paneView(s.pane).step(r, n) }

// rowsBetween is how many rows b is below a, or -1 when it is above;
// counting stops once past limit.
func (v paneView) rowsBetween(a, b vrow, limit int) int {
	if b.before(a) {
		return -1
	}
	n := 0
	for a.line < b.line {
		rows, _ := v.lineRows(a.line)
		n += len(rows) - a.sub
		if n > limit {
			return n
		}
		next := v.nextLine(a.line + 1)
		if next > b.line {
			break
		}
		a = vrow{next, 0}
	}
	return n + b.sub - a.sub
}

func (s *State) rowsBetween(a, b vrow, limit int) int {
	return s.paneView(s.pane).rowsBetween(a, b, limit)
}

// rowOf is the row p is on: a place where a line breaks is on the row the
// break starts.
func (v paneView) rowOf(p buffer.Pos) vrow {
	rows, _ := v.lineRows(p.Line)
	return vrow{p.Line, editor.RowOf(rows, v.toDisp(p.Line, p.Col))}
}

func (s *State) rowOf(p buffer.Pos) vrow { return s.paneView(s.pane).rowOf(p) }

// top is the code view's first row: the top line, or the next visible one
// when a fold hides it.
func (v paneView) top() vrow {
	line := v.snapLine(v.pane.scroll)
	col := v.pane.col
	if line != v.pane.scroll {
		col = 0
	}
	return v.rowOf(buffer.Pos{Line: line, Col: col})
}

func (s *State) top() vrow { return s.paneView(s.pane).top() }

// setTop scrolls the code view so r is its first row.
func (v paneView) setTop(r vrow) {
	rows, _ := v.lineRows(r.line)
	v.pane.scroll, v.pane.col = r.line, v.toSrc(r.line, rows[min(r.sub, len(rows)-1)].Start)
}

func (s *State) setTop(r vrow) { s.paneView(s.pane).setTop(r) }

// lastRow is the file's last visible row.
func (v paneView) lastRow() vrow {
	last := v.prevLine(v.file.doc.Lines() - 1)
	rows, _ := v.lineRows(last)
	return vrow{last, len(rows) - 1}
}

func (s *State) lastRow() vrow { return s.paneView(s.pane).lastRow() }

// rowX is p's cell across the text of its row as shown (live Markdown's
// hidden markers left out, a heading's wider columns counted), the
// continuation rows' indent included.
func (v paneView) rowX(p buffer.Pos) int {
	line := v.lineText(p.Line)
	rows, indent := v.lineRows(p.Line)
	k := editor.RowOf(rows, v.toDisp(p.Line, p.Col))
	x := v.state.tabStops().DisplayCol(line, v.toDisp(p.Line, p.Col)) - rows[k].Col
	if k > 0 {
		x += indent
	}
	return int(math.Round(float64(x) * v.lineScale(p.Line)))
}

func (s *State) rowX(p buffer.Pos) int { return s.paneView(s.pane).rowX(p) }

// atRowX is the place on row r nearest cell x across the text.
func (v paneView) atRowX(r vrow, x int) buffer.Pos {
	if scale := v.lineScale(r.line); scale != 1 {
		x = int(math.Round(float64(x) / scale))
	}
	rows, indent := v.lineRows(r.line)
	if r.sub > 0 {
		x -= indent
	}
	return buffer.Pos{Line: r.line, Col: v.toSrc(r.line, v.state.tabStops().ColInRow(v.lineText(r.line), rows, r.sub, x))}
}

func (s *State) atRowX(r vrow, x int) buffer.Pos { return s.paneView(s.pane).atRowX(r, x) }

// vertical moves the cursors n rows down (up when negative), keeping their
// columns on screen; past the first or last row, to the file's start or end. Folded
// lines are not rows: the cursors step over them.
func (s *State) vertical(n int, extend bool) {
	d := s.currentFile().doc
	if !s.softWrap() && !d.HasFolds() && !s.liveShown() { // live Markdown moves by the text as shown
		d.Vertical(n, extend)
		return
	}
	d.VerticalBy(n, extend, s.rowX, func(p buffer.Pos, n, x int) buffer.Pos {
		r, moved := s.step(s.rowOf(p), n)
		switch {
		case moved > n:
			return buffer.Pos{}
		case moved < n:
			last := d.Lines() - 1
			return buffer.Pos{Line: last, Col: len(d.Line(last))}
		}
		to := s.atRowX(r, x)
		if n != 1 && n != -1 { // a page goes past
			return to
		}
		return enterCollapsed(d.Collapsed(), p, to)
	})
}

// enterCollapsed is to, a move from from, stopped in the collapsed range it
// steps over: on its first line going down, its last going up, so the
// arrows walk into a diagram's source.
func enterCollapsed(collapsed []editor.Fold, from, to buffer.Pos) buffer.Pos {
	for _, c := range collapsed {
		switch {
		case from.Line < c.Start && to.Line > c.End:
			return buffer.Pos{Line: c.Start}
		case from.Line > c.End && to.Line < c.Start:
			return buffer.Pos{Line: c.End}
		}
	}
	return to
}

// scrollRows scrolls the code view n rows (a page); clampScroll keeps it
// within the file.
func (s *State) scrollRows(n int) {
	if !s.softWrap() {
		v := s.paneView(s.pane)
		s.activePane().scroll = v.advance(s.activePane().scroll, n)
		s.clampScroll()
		return
	}
	r, _ := s.step(s.top(), n)
	s.setTop(r)
}

// home moves the cursors to their row's start, then as Doc.Home does.
func (s *State) home(extend bool) {
	d := s.currentFile().doc
	if !s.softWrap() {
		d.Home(extend)
		return
	}
	v := s.paneView(s.pane)
	d.Move(extend, func(p buffer.Pos) buffer.Pos {
		rows, _ := s.lineRows(p.Line)
		if k := editor.RowOf(rows, v.toDisp(p.Line, p.Col)); k > 0 && v.toDisp(p.Line, p.Col) != rows[k].Start {
			return buffer.Pos{Line: p.Line, Col: v.toSrc(p.Line, rows[k].Start)}
		}
		line := d.Line(p.Line)
		first := len(line) - len(strings.TrimLeft(line, " \t"))
		if p.Col == first {
			first = 0
		}
		return buffer.Pos{Line: p.Line, Col: first}
	})
}

// end moves the cursors to their row's end, then to their line's.
func (s *State) end(extend bool) {
	d := s.currentFile().doc
	if !s.softWrap() {
		d.End(extend)
		return
	}
	v := s.paneView(s.pane)
	d.Move(extend, func(p buffer.Pos) buffer.Pos {
		line := v.lineText(p.Line)
		rows, _ := s.lineRows(p.Line)
		if k := editor.RowOf(rows, v.toDisp(p.Line, p.Col)); k < len(rows)-1 {
			if e := editor.RowEnd(line, rows, k); v.toDisp(p.Line, p.Col) != e {
				return buffer.Pos{Line: p.Line, Col: v.toSrc(p.Line, e)}
			}
		}
		return buffer.Pos{Line: p.Line, Col: len(d.Line(p.Line))}
	})
}

// ensureWrapped is ensureVisible with soft wrap: the cursor's row in view.
func (s *State) ensureWrapped() {
	f := s.currentFile()
	f.doc.Reveal(f.doc.Cursor().Line)
	c, top, rows := s.rowOf(f.doc.Cursor()), s.top(), max(s.editorRows, 1)
	switch {
	case c.before(top) || c == top && f.frac > 0:
		s.setTop(c)
		f.frac = 0
	case s.rowsBetween(top, c, rows) >= rows:
		r, _ := s.step(c, -(rows - 1))
		s.setTop(r)
		f.frac = 0
	}
	if v := s.paneView(s.pane); v.tall() && !v.wrapFits(v.top(), c, rows) { // rows of their real heights
		v.setTop(v.wrapTopShowing(c, rows, false))
		f.frac = 0
	}
	s.clampScroll()
}

// posWrapped is posAt with soft wrap.
func (s *State) posWrapped(x, y int) buffer.Pos {
	d := s.currentFile().doc
	r, moved := s.step(s.top(), y)
	switch {
	case moved > y:
		return buffer.Pos{}
	case moved < y:
		last := d.Lines() - 1
		return buffer.Pos{Line: last, Col: len(d.Line(last))}
	}
	return s.atRowX(r, max(x-s.gutterCols(d.Lines()), 0))
}

// cellOf is p's cell in the code view, and whether it is in view.
func (v paneView) cellOf(p buffer.Pos) (x, y int, ok bool) {
	f := v.file
	if !v.softWrap() {
		if v.folded(p.Line) {
			return 0, 0, false
		}
		y = v.visibleIndex(v.snapLine(f.scroll), p.Line)
		if y < 0 || y >= max(v.rows, 1) {
			return 0, 0, false
		}
		x = v.state.gutterCols(f.doc.Lines()) + f.doc.Tabs().DisplayCol(v.lineText(p.Line), v.toDisp(p.Line, p.Col)) - f.left
		cols := v.textCols()
		if x < v.state.gutterCols(f.doc.Lines()) || cols > 0 && x >= v.state.gutterCols(f.doc.Lines())+cols {
			return 0, 0, false
		}
		ok = true
		return x, y, ok
	}
	rows := max(v.rows, 1)
	if y = v.rowsBetween(v.top(), v.rowOf(p), rows); y < 0 || y >= rows {
		return 0, 0, false
	}
	return v.state.gutterCols(f.doc.Lines()) + v.rowX(p), y, true
}

func (s *State) cellOf(p buffer.Pos) (x, y int, ok bool) {
	return s.paneView(s.pane).cellOf(p)
}

// positionPoint is p's cell in the code view, from its top-left, in
// columns and lines (a window's taller live rows and its part-scrolled top
// included), with the line's height.
func (v paneView) positionPoint(p buffer.Pos, g bool) (x, y, h float64, ok bool) {
	cx, cy, ok := v.cellOf(p)
	if !ok {
		return 0, 0, 0, false
	}
	x, y, h = float64(cx), float64(cy), 1
	if !g || !v.tall() {
		if g {
			y -= v.pane.frac
		}
		return x, y, h, true
	}
	lines := v.rowLines()
	top := -v.pane.frac
	for row := 0; row < cy && row < len(lines); row++ {
		top += v.lineScale(lines[row]) + v.roomUnder(lines, row)
	}
	if cy < len(lines) {
		h = v.lineScale(lines[cy])
		if gut := float64(v.state.gutterCols(v.file.doc.Lines())); x > gut {
			x = gut + (x-gut)*h
		}
	}
	return x, top, h, true
}

// wrappedLines renders the rows in view, as codeLines does lines: a line
// number on each line's first row, the rest indented as the line.
func (v paneView) wrappedLines(p *theme.Palette, withCarets bool) (string, []float64) {
	f := v.file
	n := max(v.rows, 1)
	if f.frac > 0 {
		n++ // the row the view is part way into at the bottom
	}
	top := v.top()
	shown := make([]vrow, 0, n)
	for r, i := top, 0; i < n; i++ {
		shown = append(shown, r)
		next, moved := v.step(r, 1)
		if moved == 0 {
			break
		}
		r = next
	}
	pal := codePaletteOf(p)
	lp := livePaletteOf(p)
	st := codeStyle{kinds: pal.kinds, selection: bg(p.TextSelection), match: bg(p.Match), caret: lipgloss.NewStyle().Reverse(true), under: underlinesOf(p), tabs: v.state.tabStops()}
	sels := v.lineSelections(top.line, shown[len(shown)-1].line+1, withCarets)
	cols := v.state.gutterCols(f.doc.Lines())
	blank := strings.Repeat(" ", cols)
	cursorLine := f.doc.Cursor().Line
	out := make([]string, 0, len(shown))
	var scales []float64
	var spans []syntax.Span
	for k, r := range shown {
		dl := v.display(r.line) // shown as the source when not live
		line := dl.Text
		rows, indent := v.lineRows(r.line)
		if k == 0 || r.sub == 0 {
			spans = nil
			if f.colors != nil {
				spans = f.colors.Line(r.line)
			}
			spans = v.file.tokens.over(spans, r.line) // the server's kinds win where it has them
		}
		gst, lst := pal.gutter, st
		if r.line == cursorLine {
			gst = pal.gutterCur
			if !f.doc.Multi() {
				lst.line = v.state.currentLine(p)
			}
		}
		lst = v.liveStyle(r.line, lst, &lp)
		head := blank
		if r.sub == 0 {
			head = v.gutter(gst, cols, r.line, p)
		}
		end := len(line)
		if r.sub+1 < len(rows) {
			end = rows[r.sub+1].Start
		}
		text := v.content(r.line, dl, rows[r.sub].Start, end, rows[r.sub].Col, spans, sels[r.line], lst, &lp)
		if _, folded := f.doc.FoldAt(r.line); folded && r.sub == len(rows)-1 {
			text += lipgloss.NewStyle().Foreground(p.TextMuted).Render(" ⋯") // the fold's hidden lines
		}
		if r.sub > 0 && indent > 0 {
			pad := strings.Repeat(" ", indent)
			if lst.line != nil {
				pad = lipgloss.NewStyle().Background(lst.line).Render(pad)
			}
			text = pad + text
		}
		out = append(out, head+fillLine(text, lst.line, v.textCols()))
		if scale := v.lineScale(r.line); scale != 1 {
			for len(scales) < k {
				scales = append(scales, 1)
			}
			scales = append(scales, scale)
		}
	}
	return strings.Join(out, "\n"), scales
}
