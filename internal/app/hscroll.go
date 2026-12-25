package app

import (
	"math"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/editor"
)

// The editor and the diff scroll sideways by whole columns, the line
// numbers staying put. How far is bounded by the longest line in view, so a
// large file is never measured whole; scrolling up or down keeps the place.

const (
	idEditorBarX = "editor.barx" // the sideways scroll bar (a window's)
	barXPoints   = 8             // its room under the text, always kept
	thumbXPoints = 4
	// caretMargin is how many columns stay visible beside the caret.
	caretMargin = 4
)

// across is where a view at left, cols wide, over lines up to widest, goes
// when scrolled by n. One past the end (the lines now in view are shorter)
// may stay, or come back.
func across(left, n, cols, widest int) int {
	if n > 0 {
		return min(left+n, max(widest-cols, left))
	}
	return max(left+n, 0)
}

// textCols is how many columns of text the code view shows, 0 before a
// layout.
func (s *State) textCols() int {
	return s.paneView(s.pane).textCols()
}

// widestShown is the width of the longest line in view, with room for a
// caret after it.
func (s *State) widestShown() int {
	return s.paneView(s.pane).widestShown()
}

func (v paneView) widestShown() int {
	f, w := v.file, 0
	for _, i := range v.visibleLines(f.scroll, max(v.rows, 1)+1) {
		var cols int
		if v.shownAsSource(i) {
			cols = f.doc.LineWidth(i)
		} else { // a live line without its hidden markers
			line := v.lineText(i)
			cols = f.doc.Tabs().DisplayCol(line, len(line))
		}
		w = max(w, int(math.Ceil(float64(cols)*v.lineScale(i)))+1) // a live heading's columns are wider
	}
	return w
}

// fitAcross scrolls back a view that is past the end of every line in it,
// its text having changed: as far as shows the end of the longest.
func (v paneView) fitAcross() {
	if cols := v.textCols(); cols > 0 && v.pane.left > 0 && !v.softWrap() {
		if widest := v.widestShown(); v.pane.left >= widest {
			v.pane.left = max(widest-cols, 0)
		}
	}
}

// followColumn scrolls the code view sideways to show the caret.
func (s *State) followColumn() {
	f, cols := s.currentFile(), s.textCols()
	if cols == 0 {
		return
	}
	if s.softWrap() {
		f.left = 0
		return
	}
	if s.liveShown() {
		s.parseSmall(f.openFile)
	}
	x := int(math.Round(float64(s.rowX(f.doc.Cursor())) / goalUnit)) // as shown: live Markdown's hidden markers left out
	margin := min(caretMargin, (cols-1)/2)
	switch {
	case x < f.left+margin && f.left > 0:
		f.left = max(x-margin, 0)
	case x > f.left+cols-1-margin:
		f.left = x - (cols - 1 - margin)
	}
}

// diffExtent is how many columns of text the diff shows in a body w wide
// and h lines tall, and the longest line in view.
func (s *State) diffExtent(dv *diffView, w, h int) (cols, widest int) {
	side := s.sideBySideAt(w)
	gw := max(len(strconv.Itoa(max(len(dv.base.Lines), len(dv.work)))), 3)
	w = max(w, 20)
	cols = unifiedTextCols(w, gw)
	if side {
		cols = sideTextCols((w-1)/2, gw)
	}
	tabs := s.diffTabs(dv)
	measure := func(c *editor.Columns, lines []string, i int) {
		if i >= 0 && i < len(lines) {
			widest = max(widest, c.Width(tabs, i, lines[i]))
		}
	}
	rows := s.diffRowsAt(dv, side)
	top := min(max(int(dv.pos), 0), len(rows))
	for _, r := range rows[top:min(top+max(h, 1)+1, len(rows))] {
		if r.Kind == diff.Note || r.Kind == diff.Remark || r.Kind == diff.Fold || r.Kind == diff.FormattingFold {
			continue
		}
		if side || r.Kind != diff.Added {
			measure(&dv.cols[0], dv.base.Lines, r.A)
		}
		if side || r.Kind == diff.Added {
			measure(&dv.cols[1], dv.work, r.B)
		}
	}
	return max(cols, 1), widest
}

// scrollAcross handles a sideways wheel (or Shift and the wheel) over an
// editor pane; it reports whether it was over one.
func (s *State) scrollAcross(m flatte.MouseEvent) bool {
	i, base, other := paneOf(m.Target)
	switch base {
	case idEditorBody, idEditorPane, idEditorBar, idEditorBarX:
	default:
		return false
	}
	if other && (i < 0 || i >= len(s.panes)) {
		return true
	}
	n := m.ScrollLines()
	switch {
	case !m.HasPrecise:
		n *= wheelCols
	case isWheel(m.Button):
		n *= lineCols
	}
	v := s.paneView(s.pane)
	if other && i != s.pane {
		v = s.paneView(i)
	}
	v.pane.acrossWheel += n
	step := int(v.pane.acrossWheel)
	v.pane.acrossWheel -= float64(step)
	if dv := v.shownDiff(); dv != nil {
		if !dv.loading && dv.err == nil {
			cols, widest := s.diffExtent(dv, v.body.W, v.rows)
			dv.left = across(dv.left, step, cols, widest)
		}
		return true
	}
	if !v.file.ready() || v.textCols() == 0 || v.softWrap() {
		return true
	}
	v.pane.left = across(v.pane.left, step, v.textCols(), v.widestShown())
	return true
}

// extent is the shown file's or diff's place across: where the view is, how
// wide, over how much; ok is false without one.
func (s *State) extent() (left, cols, widest int, ok bool) {
	return s.paneView(s.pane).extent()
}

func (v paneView) extent() (left, cols, widest int, ok bool) {
	if dv := v.shownDiff(); dv != nil {
		if dv.loading || dv.err != nil || v.body.W <= 0 {
			return 0, 0, 0, false
		}
		cols, widest = v.state.diffExtent(dv, v.body.W, v.rows)
		return dv.left, cols, max(widest, dv.left+cols), true
	}
	if !v.file.ready() || v.textCols() == 0 || v.softWrap() {
		return 0, 0, 0, false
	}
	cols = v.textCols()
	return v.pane.left, cols, max(v.widestShown(), v.pane.left+cols), true
}

// barX is the sideways scroll bar under the text: its room is always there,
// so the lines never move, its thumb only when a line is cut off.
func (s *State) barX() layout.Node {
	return s.paneView(s.pane).barX()
}

func (s *State) barXAt(v paneView) layout.Node {
	base := layout.NodeBase{ID: v.id(idEditorBarX), W: layout.Grow(1), H: layout.Points(barXPoints), NoPadding: true}
	left, cols, total, ok := v.extent()
	if !ok || total <= cols {
		return layout.Row{NodeBase: base}
	}
	thumb := max(cols, total/12) // never too small to grab
	room := total - thumb
	before := int(math.Round(float64(left) / float64(total-cols) * float64(room)))
	var kids []layout.Node
	gap := func(n int) {
		if n > 0 {
			kids = append(kids, layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(float64(n)), H: layout.Grow(1), NoPadding: true}})
		}
	}
	gap(before)
	kids = append(kids, layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(float64(thumb)), H: layout.Points(thumbXPoints), NoPadding: true, Box: layout.Box{Fill: layout.FillBorder, Round: true}}})
	gap(room - before)
	return layout.Row{NodeBase: base, Children: kids, Align: layout.AlignCenter}
}

// scrollToBarX scrolls sideways to where the pointer, pressed on the bar or
// held after, points on it.
func (s *State) scrollToBarX(m flatte.MouseEvent) {
	r, ok := s.rects[idEditorBarX]
	_, cols, total, shown := s.extent()
	if !ok || !shown || r.W <= 0 || total <= cols {
		return
	}
	px, _ := m.Point()
	at := (px - float64(r.X)) / float64(r.W)
	left := min(max(int(math.Round(at*float64(total)-float64(cols)/2)), 0), total-cols)
	if dv := s.shownDiff(); dv != nil {
		dv.left = left
	} else {
		s.activePane().left = left
	}
}

// shiftCells drops the first n cells of a rendered line. A wide character
// half of which goes leaves a space, so the rest keeps its columns.
func shiftCells(rendered string, n int) string {
	if n <= 0 {
		return rendered
	}
	want := ansi.StringWidth(rendered) - n
	if want <= 0 {
		return ""
	}
	out := ansi.TruncateLeft(rendered, n, "")
	if ansi.StringWidth(out) > want {
		out = ansi.TruncateLeft(rendered, n+1, "")
	}
	return strings.Repeat(" ", max(want-ansi.StringWidth(out), 0)) + out
}
