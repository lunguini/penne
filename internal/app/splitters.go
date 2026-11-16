package app

import (
	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
)

// Layout IDs of the draggable pane borders.
const (
	idSplitTree     = "split.tree"     // files | editor
	idSplitSessions = "split.sessions" // editor | agents
	idSplitTerm     = "split.term"     // editor above the terminal
	idTermHeader    = "term.header"    // the terminal panel's header drags too
)

// split is a pane border being dragged.
type split int

const (
	splitNone split = iota
	splitTree
	splitSessions
	splitTerm
)

// sizes are pane sizes the user dragged to (0: the default), and the drag
// in progress.
type sizes struct {
	treeW, sessionsW, termRows int

	dragging split
	origin   int // pointer column (or line) at the press
	start    int // the pane's size at the press
}

// Smallest sizes a drag leaves, so a pane never collapses to nothing.
const (
	minTreeW, minSessionsW = 14, 18
	minTermRows            = 3
	minEditorRows          = 5
	minEditorCols          = 30
)

// splitFor is the border a press on target grabs.
func splitFor(target string) split {
	switch target {
	case idSplitTree:
		return splitTree
	case idSplitSessions:
		return splitSessions
	case idSplitTerm, idTermHeader:
		return splitTerm
	}
	return splitNone
}

// startSplit begins dragging the border under a press; a double-click puts
// the pane back to its default size. It reports whether the press was on a
// border.
func (s *State) startSplit(m flatte.MouseEvent) bool {
	sp := splitFor(m.Target)
	if sp == splitNone {
		return false
	}
	z := &s.sizes
	if m.Clicks == 2 {
		switch sp {
		case splitTree:
			z.treeW = 0
		case splitSessions:
			z.sessionsW = 0
		case splitTerm:
			z.termRows = 0
		}
		return true
	}
	z.dragging = sp
	switch sp {
	case splitTree:
		z.origin, z.start = m.X, s.rects[idTreePane].W
	case splitSessions:
		z.origin, z.start = m.X, s.rects[idSessionsPane].W
	case splitTerm:
		z.origin, z.start = m.Y, s.rects[idTermPanel].H-1 // less the header
	}
	return true
}

// dragSplit follows the pointer while a border is held.
func (s *State) dragSplit(m flatte.MouseEvent) {
	z := &s.sizes
	w, h := s.frameW, s.frameH
	switch z.dragging {
	case splitTree:
		z.treeW = clamp(z.start+m.X-z.origin, minTreeW, max(w/2, minTreeW))
	case splitSessions:
		z.sessionsW = clamp(z.start-(m.X-z.origin), minSessionsW, max(w/2, minSessionsW))
	case splitTerm:
		z.termRows = clamp(z.start-(m.Y-z.origin), minTermRows, max(h-minEditorRows-8, minTermRows))
	}
}

func clamp(v, lo, hi int) int { return min(max(v, lo), hi) }

// treeWidth, sessionsWidth and termRows are the pane sizes to lay out: the
// dragged size, or the default share of the frame.
func (s *State) treeWidth(frameW int) int {
	if s.sizes.treeW > 0 {
		return min(s.sizes.treeW, max(frameW-minEditorCols, minTreeW))
	}
	return min(max(frameW/5, treeMinW), treeMaxW)
}

func (s *State) sessionsWidth(frameW int) int {
	if s.sizes.sessionsW > 0 {
		return min(s.sizes.sessionsW, max(frameW-minEditorCols, minSessionsW))
	}
	return min(max(frameW/5, sessionsMinW), sessionsMaxW)
}

func (s *State) termRows(frameH int) int {
	if s.sizes.termRows > 0 {
		return min(s.sizes.termRows, max(frameH-minEditorRows-8, minTermRows))
	}
	return min(panelRows, max(frameH*2/5, 4)-1)
}

// vsplit is a draggable vertical border: in a window a hairline in a
// five-point grab area, in a terminal the │ column.
func vsplit(id string, g bool) layout.Node {
	if g {
		return layout.Row{NodeBase: layout.NodeBase{ID: id, W: layout.Points(5), H: layout.Grow(1), Box: layout.Box{Resize: layout.ResizeColumns}}, Children: []layout.Node{
			gap(2),
			layout.Col{NodeBase: layout.NodeBase{W: layout.Points(separatorPoints), H: layout.Grow(1), Box: layout.Box{Fill: layout.FillSeparator}}},
			gap(2),
		}}
	}
	return rule{NodeBase: layout.NodeBase{ID: id, W: layout.Fixed(1), H: layout.Grow(1)}, glyph: "│"}
}

// hsplit is the draggable border above the terminal panel (a window's; a
// terminal drags the panel header instead).
func hsplit(id string, g bool) layout.Node {
	if !g {
		return hrule(g)
	}
	return layout.Col{NodeBase: layout.NodeBase{ID: id, W: layout.Grow(1), H: layout.Points(5), Box: layout.Box{Resize: layout.ResizeRows}}, Children: []layout.Node{
		layout.Col{NodeBase: layout.NodeBase{H: layout.Points(2)}},
		layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Points(separatorPoints), Box: layout.Box{Fill: layout.FillSeparator}}},
	}}
}
