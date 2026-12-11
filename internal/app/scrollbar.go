package app

import (
	"math"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
)

// editorBar is the code view's scroll bar: where the visible lines sit in
// the file. A press or drag on it scrolls there (scrollToBar).
func (s *State) editorBar() layout.ScrollBar {
	return s.editorBarAt(s.paneView(s.pane))
}

func (s *State) editorBarAt(v paneView) layout.ScrollBar {
	f := v.file
	if !f.ready() {
		return layout.ScrollBar{NodeBase: layout.NodeBase{ID: v.id(idEditorBar)}}
	}
	if v.tall() { // by real heights, in points
		offset, visible, total := v.tallBar()
		return layout.ScrollBar{NodeBase: layout.NodeBase{ID: v.id(idEditorBar)}, Offset: offset, Visible: visible, Total: total}
	}
	top := v.snapLine(f.scroll)
	return layout.ScrollBar{
		NodeBase: layout.NodeBase{ID: v.id(idEditorBar)},
		Offset:   top - f.doc.HiddenBefore(top), Visible: max(v.rows, 1), Total: f.doc.VisibleLines(),
	}
}

// scrollToBar scrolls the code view to where the pointer (pressed on the
// bar, or held after) points on it: whole cells in a terminal, with the
// thumb's middle under the pointer; in a window, any line, as finely as
// the pointer moves. Only the view moves; the cursor stays, as in other
// editors.
func (s *State) scrollToBar(m flatte.MouseEvent) {
	r, ok := s.rects[idEditorBar]
	f := s.currentFile()
	if !ok || !f.ready() || r.H <= 0 {
		return
	}
	v := s.paneView(s.pane)
	if v.tall() { // the thumb's middle under the pointer, by real heights
		_, py := m.Point()
		if !m.HasPrecise {
			py = float64(m.Y) + 0.5
		}
		h := v.heights()
		at := (py - float64(r.Y)) / float64(r.H) * h.tops[len(h.heights)]
		v.tallBarTo(at - v.viewLines()/2)
		return
	}
	if !m.HasPrecise {
		f.scroll, f.frac, f.col = v.lineAtVisible(s.editorBar().OffsetAt(m.Y-r.Y, r.H)), 0, 0
		s.clampScroll()
		return
	}
	_, py := m.Point()
	at := (py - float64(r.Y)) / float64(r.H) // 0 at the top, 1 at the bottom
	top := at*float64(f.doc.VisibleLines()) - float64(max(s.editorRows, 1))/2
	f.scroll, f.frac, f.col = v.lineAtVisible(int(math.Round(top))), 0, 0
	s.clampScroll()
}
