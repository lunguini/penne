package app

import (
	"slices"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
)

// regionAt is the foldable range that starts at line, and whether there is
// one. Regions come from the file's parse; a view folds them or not.
func (v paneView) regionAt(line int) (editor.Fold, bool) {
	f := v.file
	if f == nil || !f.ready() {
		return editor.Fold{}, false
	}
	i, ok := slices.BinarySearchFunc(f.structure.folds, line, func(r editor.Fold, line int) int { return r.Start - line })
	if !ok {
		return editor.Fold{}, false
	}
	return f.structure.folds[i], true
}

// innerRegion is the narrowest foldable range around line that the view
// does not fold yet: what Fold folds with the caret on line.
func (v paneView) innerRegion(line int) (editor.Fold, bool) {
	f := v.file
	if f == nil || !f.ready() {
		return editor.Fold{}, false
	}
	var best editor.Fold
	found := false
	for _, r := range f.structure.folds {
		if r.Start > line {
			break
		}
		if line > r.End || r.End-r.Start >= best.End-best.Start && found {
			continue
		}
		if folded, ok := f.doc.FoldAt(r.Start); ok && folded == r {
			continue
		}
		best, found = r, true
	}
	return best, found
}

// folded reports whether a fold hides line.
func (v paneView) folded(line int) bool {
	f := v.file
	if f == nil || !f.ready() {
		return false
	}
	return f.doc.Folded(line)
}

// nextLine is line when it is visible, else the next visible line at or
// after it: the file's line count when there is none.
func (v paneView) nextLine(line int) int {
	return min(v.file.doc.VisibleFrom(line), v.file.doc.Lines())
}

// prevLine is the nearest visible line at or before line, or -1.
func (v paneView) prevLine(line int) int {
	return max(v.file.doc.VisibleUpTo(line), -1)
}

// snapLine is the visible line nearest line: itself, the next one, or at
// the file's end the last one.
func (v paneView) snapLine(line int) int {
	line = v.nextLine(line)
	if line >= v.file.doc.Lines() {
		line = v.prevLine(v.file.doc.Lines() - 1)
	}
	return max(line, 0)
}

// visibleIndex is how many visible lines lie between top and line, or -1
// when line is before top.
func (v paneView) visibleIndex(top, line int) int {
	if line < top {
		return -1
	}
	return (line - top) - (v.file.doc.HiddenBefore(line) - v.file.doc.HiddenBefore(top))
}

// visibleLines are the first count visible lines from start on.
func (v paneView) visibleLines(start, count int) []int {
	f := v.file
	if f == nil || !f.ready() {
		return nil
	}
	n := f.doc.Lines()
	out := make([]int, 0, count)
	for line := v.nextLine(start); line < n && len(out) < count; line = v.nextLine(line + 1) {
		out = append(out, line)
	}
	return out
}

// advance is n visible lines from line (back when negative), stopping at
// the first or last visible line.
func (v paneView) advance(line, n int) int {
	for ; n > 0; n-- {
		next := v.nextLine(line + 1)
		if next >= v.file.doc.Lines() {
			break
		}
		line = next
	}
	for ; n < 0; n++ {
		prev := v.prevLine(line - 1)
		if prev < 0 {
			break
		}
		line = prev
	}
	return line
}

// lastTop is the last visible line that can top the view with rows lines
// below it.
func (v paneView) lastTop(rows int) int {
	last := v.prevLine(v.file.doc.Lines() - 1)
	if v.state.line > 0 && v.live() { // rows of their real heights (headings, pictures)
		return max(v.topShowing(last, rows, true), 0)
	}
	line := last
	for i := 1; i < rows && line > 0; i++ {
		line = v.prevLine(line - 1)
	}
	return max(line, 0)
}

// lineAtVisible is the index-th visible line of the file, or the last one.
func (v paneView) lineAtVisible(index int) int {
	f := v.file
	if f == nil || !f.ready() {
		return 0
	}
	return f.doc.VisibleLineAt(index)
}

// chevron is the gutter's fold mark at line: a folded range's ▸, a
// foldable range's ▾ while the pointer is over this pane's gutter, else
// none.
func (v paneView) chevron(line int) rune {
	f := v.file
	if f == nil || !f.ready() {
		return 0
	}
	if _, folded := f.doc.FoldAt(line); folded {
		return '▸'
	}
	if v.state.foldHover == v.index+1 {
		if _, ok := v.regionAt(line); ok {
			return '▾'
		}
	}
	return 0
}

// toggleAt folds or unfolds the range at line, and reports whether there
// was one.
func (v paneView) toggleAt(line int) bool {
	f := v.file
	if f == nil || !f.ready() {
		return false
	}
	if fold, ok := f.doc.FoldAt(line); ok {
		f.doc.ToggleFold(fold)
		return true
	}
	if region, ok := v.regionAt(line); ok {
		f.doc.ToggleFold(region)
		v.caretOutOfFolds()
		return true
	}
	return false
}

// caretOutOfFolds moves a caret that a new fold hid to the fold's first
// line, so folding never reveals again at the next keystroke.
func (v paneView) caretOutOfFolds() {
	d := v.file.doc
	p := d.Cursor()
	if !d.Folded(p.Line) {
		return
	}
	line := d.VisibleUpTo(p.Line)
	d.SetCursor(buffer.Pos{Line: line, Col: min(p.Col, len(d.Line(line)))}, false)
}

// chevronCol is the gutter cell that holds a fold's chevron: the one
// before the gap ahead of the code, or the margin's first without line
// numbers.
func (s *State) chevronCol(cols int) int {
	if s.settings.cfg.Editor.HideLineNumbers {
		return 0
	}
	return cols - 2
}

// fold folds the narrowest range around the caret not folded yet.
func (s *State) fold() {
	f := s.currentFile()
	if !f.ready() {
		return
	}
	v := s.paneView(s.pane)
	if r, ok := v.innerRegion(f.doc.Cursor().Line); ok {
		f.doc.ToggleFold(r)
		v.caretOutOfFolds()
		s.clampScroll()
	}
}

// unfold unfolds the fold on the caret's line.
func (s *State) unfold() {
	f := s.currentFile()
	if !f.ready() {
		return
	}
	if fold, ok := f.doc.FoldAt(f.doc.Cursor().Line); ok {
		f.doc.ToggleFold(fold)
		s.clampScroll()
	}
}

// foldAll folds every range of the file's latest parse.
func (s *State) foldAll() {
	f := s.currentFile()
	if !f.ready() {
		return
	}
	f.doc.FoldAll(f.structure.folds)
	s.paneView(s.pane).caretOutOfFolds()
	s.clampScroll()
}

// unfoldAll removes every fold in the view.
func (s *State) unfoldAll() {
	f := s.currentFile()
	if !f.ready() {
		return
	}
	f.doc.UnfoldAll()
	s.clampScroll()
}

// clickFold handles a press on a fold's gutter chevron or on the "⋯" after
// a folded line: it toggles the fold and reports that it took the press.
// (x, y) is the cell in the code view.
func (s *State) clickFold(x, y, clicks int) bool {
	f := s.currentFile()
	if clicks > 1 || y < 0 || !f.ready() {
		return false
	}
	v := s.paneView(s.pane)
	line := s.posAt(x, y).Line
	chevron := s.chevronCol(s.gutterCols(f.doc.Lines()))
	if s.settings.cfg.Editor.HideLineNumbers && s.bookmarkGlyph(f.path, line) != "" {
		if _, marked := f.diagnostics.mark(line); marked && !v.bulbOn(line) {
			chevron = -1 // the second cell keeps the diagnostic mark
		} else {
			chevron = 1 // the first cell is the bookmark glyph
		}
	}
	if c := chevron; c >= 0 && x >= c && x <= c+1 {
		if first, ok := v.lineRow(line); ok && first == y { // a wrapped line's chevron is on its first row
			return v.toggleAt(line)
		}
		return false
	}
	if _, folded := f.doc.FoldAt(line); folded {
		ex, ey, ok := v.cellOf(buffer.Pos{Line: line, Col: len(f.doc.Line(line))})
		if ok && ey == y && x >= ex && x <= ex+2 { // " ⋯"
			return v.toggleAt(line)
		}
	}
	return false
}

// lineRow is the code view's row that shows line's start, and whether it
// is in view.
func (v paneView) lineRow(line int) (int, bool) {
	if v.softWrap() {
		_, y, ok := v.cellOf(buffer.Pos{Line: line})
		return y, ok
	}
	y := v.visibleIndex(v.snapLine(v.file.scroll), line)
	return y, !v.folded(line) && y >= 0 && y < max(v.rows, 1)
}

// hoverFoldGutter notes which pane's gutter the pointer is over, so that
// pane shows its foldable ranges' chevrons.
func (s *State) hoverFoldGutter(m flatte.MouseEvent) {
	s.foldHover = 0
	for i := range s.panes {
		v := s.paneView(i)
		if v.pane.terminal() != nil || !v.file.ready() || v.body.W <= 0 {
			continue
		}
		b := v.body
		if m.Y >= b.Y && m.Y < b.Y+b.H && m.X >= b.X && m.X < b.X+s.gutterCols(v.file.doc.Lines()) {
			s.foldHover = i + 1
			return
		}
	}
}
