package app

import (
	"fmt"
	"slices"

	"charm.land/lipgloss/v2"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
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

// foldArrow is the arrow in the gutter for a line that folds, 0 for none:
// a folded range's ▸, else ▾, always or while the pointer is over this
// pane's gutter, as set.
func (v paneView) foldArrow(line int) rune {
	f := v.file
	if f == nil || !f.ready() {
		return 0
	}
	if _, folded := f.doc.FoldAt(line); folded {
		return '▸'
	}
	if v.state.settings.cfg.Editor.FoldArrows == config.FoldArrowsHover && v.state.foldHover != v.index+1 {
		return 0
	}
	if _, ok := v.regionAt(line); ok {
		return '▾'
	}
	return 0
}

// chevronText is line's fold arrow as the gutter draws it, "" for none. It
// is as quiet as the line's number, st, and stands out while the pointer
// is over the gutter and where something is folded.
func (v paneView) chevronText(line int, st lipgloss.Style, p *theme.Palette) string {
	arrow := v.foldArrow(line)
	if arrow == 0 {
		return ""
	}
	if arrow == '▸' || v.state.foldHover == v.index+1 {
		st = codePaletteOf(p).gutterCur
	}
	return st.Render(string(arrow))
}

// foldMark is what follows a folded line: "⋯", and how many lines it hides
// while the pointer is on it.
func (v paneView) foldMark(line int) string {
	const mark = " ⋯"
	if v.state.foldMarkHover != (foldMarkAt{pane: v.index + 1, line: line}) {
		return mark
	}
	fold, ok := v.file.doc.FoldAt(line)
	if !ok {
		return mark
	}
	n := fold.End - fold.Start
	return fmt.Sprintf("%s %d %s", mark, n, pluralWord(n, "line", "lines"))
}

// foldMarkAt is the folded line whose "⋯" the pointer is on: 1 + its pane
// (0: none) and the line.
type foldMarkAt struct{ pane, line int }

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

// filePaneView is the pane that shows currentFile: with a terminal in the
// active one, the editor's beside it.
func (s *State) filePaneView() paneView {
	i, _, _ := s.currentTab()
	return s.paneView(i)
}

// fold folds the narrowest range around the caret not folded yet.
func (s *State) fold() {
	f := s.currentFile()
	if !f.ready() {
		return
	}
	v := s.filePaneView()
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

// withFolds runs a command that folds the current file's ranges, once they
// are those of its text: at once, or when the parse that finds them lands
// (dropped if the text changes or another file shows first).
func (s *State) withFolds(run func(*State), fx flatte.Effects[State]) {
	f := s.currentFile()
	if !f.ready() || f.light() {
		return
	}
	if s.structureNow(f.openFile, fx) {
		run(s)
		return
	}
	f.structure.folding = run
}

// foldAll folds every range of the file's latest parse.
func (s *State) foldAll() {
	f := s.currentFile()
	if !f.ready() {
		return
	}
	s.setFolds(f.structure.folds)
}

// foldTree folds the range around the caret and every range in it.
func (s *State) foldTree() {
	f := s.currentFile()
	if !f.ready() {
		return
	}
	v, line := s.filePaneView(), f.doc.Cursor().Line
	r, ok := f.doc.FoldAt(line)
	if !ok {
		if r, ok = v.innerRegion(line); !ok {
			return
		}
	}
	s.setFolds(append(f.doc.Folds(), rangesIn(f.structure.folds, r)...))
}

// unfoldTree unfolds the fold on the caret's line and every one in it.
func (s *State) unfoldTree() {
	f := s.currentFile()
	if !f.ready() {
		return
	}
	r, ok := f.doc.FoldAt(f.doc.Cursor().Line)
	if !ok {
		if r, ok = s.filePaneView().regionAt(f.doc.Cursor().Line); !ok {
			return
		}
	}
	s.setFolds(slices.DeleteFunc(f.doc.Folds(), func(o editor.Fold) bool { return r.Start <= o.Start && o.End <= r.End }))
}

// foldToLevel leaves n levels of the file's ranges open and folds the
// rest: at 1 its outermost ones are folded.
func (s *State) foldToLevel(n int) {
	f := s.currentFile()
	if !f.ready() {
		return
	}
	var folds, around []editor.Fold
	for _, r := range f.structure.folds {
		for len(around) > 0 && around[len(around)-1].End < r.End {
			around = around[:len(around)-1]
		}
		around = append(around, r)
		if len(around) >= n {
			folds = append(folds, r)
		}
	}
	s.setFolds(folds)
}

// rangesIn is the ranges of folds within r, itself included.
func rangesIn(folds []editor.Fold, r editor.Fold) []editor.Fold {
	var out []editor.Fold
	for _, o := range folds {
		if r.Start <= o.Start && o.End <= r.End {
			out = append(out, o)
		}
	}
	return out
}

// setFolds makes folds the current view's, the caret kept in sight.
func (s *State) setFolds(folds []editor.Fold) {
	s.currentFile().doc.SetFolds(folds)
	s.filePaneView().caretOutOfFolds()
	s.clampScroll()
}

// unfoldAll removes every fold in the view.
func (s *State) unfoldAll() {
	f := s.currentFile()
	if !f.ready() {
		return
	}
	f.structure.folding = nil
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
	return v.onFoldMark(line, x, y) && v.toggleAt(line)
}

// onFoldMark reports whether cell (x, y) of the code view is on what
// follows line when it is folded.
func (v paneView) onFoldMark(line, x, y int) bool {
	if _, folded := v.file.doc.FoldAt(line); !folded {
		return false
	}
	ex, ey, ok := v.cellOf(buffer.Pos{Line: line, Col: len(v.file.doc.Line(line))})
	return ok && ey == y && x >= ex && x < ex+lipgloss.Width(v.foldMark(line))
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
// pane's fold arrows stand out, and the "⋯" it is on in the current pane.
func (s *State) hoverFoldGutter(m flatte.MouseEvent) {
	s.foldHover = 0
	was := s.foldMarkHover
	s.foldMarkHover = foldMarkAt{}
	if f := s.currentFile(); m.Target == idEditorBody && f.ready() && f.doc.HasFolds() {
		x, y := s.codeCell(m, s.editorBody)
		s.foldMarkHover = was // as drawn: the pointer may be on its count
		at := foldMarkAt{pane: s.pane + 1, line: s.posAt(x, y).Line}
		if v := s.paneView(s.pane); y < 0 || !v.onFoldMark(at.line, x, y) {
			at = foldMarkAt{}
		}
		s.foldMarkHover = at
	}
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
