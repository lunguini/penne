package app

import "github.com/lunguini/flatte/flatui/layout"

// editorBar is the code view's scroll bar: where the visible lines sit in
// the file. A press or drag on it scrolls there (scrollToBar).
func (s *State) editorBar() layout.ScrollBar {
	f := s.file
	return layout.ScrollBar{
		NodeBase: layout.NodeBase{ID: idEditorBar},
		Offset:   f.scroll, Visible: max(s.editorRows, 1), Total: f.doc.Lines(),
	}
}

// scrollToBar scrolls the code view to where line y of the window (the
// pointer, while the bar is pressed or held) points on the bar. Only the
// view moves; the cursor stays, as in other editors.
func (s *State) scrollToBar(y int) {
	r, ok := s.rects[idEditorBar]
	if !ok || !s.file.ready() || r.H <= 0 {
		return
	}
	s.file.scroll = s.editorBar().OffsetAt(y-r.Y, r.H)
	s.clampScroll()
}
