package app

import (
	"math"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
)

// Layout IDs of the draggable pane borders.
const (
	idSplitTree     = "split.tree"     // files | editor
	idSplitSessions = "split.sessions" // editor | agents
	idSplitSettings = "split.settings" // the settings groups | the page
	idSplitLogTree  = "split.logtree"  // the Git Log's branches | its commits
)

// split is a pane border being dragged.
type split int

const (
	splitNone split = iota
	splitTree
	splitSessions
	splitStackL
	splitStackR
	splitSettings
	splitBottom
	splitLogTree
)

// sizes are pane sizes the user dragged to, and the drag in progress. A
// window and a terminal keep sizes of their own: paneSizes are the ones
// shown, other the other kind's, kept for it.
type sizes struct {
	paneSizes
	other  paneSizes
	window bool // laid out in a window
}

// sizeDrag is a pane border held, and the pane's size when it was pressed.
type sizeDrag struct {
	hold  pointerHold
	split split
	start int
}

// paneSizes are the files and agents panes' widths and the terminal's
// rows, in cells (0: the default).
type paneSizes struct {
	treeW, sessionsW, termRows int
	stackL, stackR             int // a side's lower pane, in rows, when two stack
	settingsW                  int // the settings page's group list
	logTreeW                   int // the Git Log's branches
}

// inWindow notes the frame is laid out in a window, from then on showing
// the window's sizes.
func (z *sizes) inWindow() {
	if !z.window {
		z.window = true
		z.paneSizes, z.other = z.other, z.paneSizes
	}
}

// terminal and windowed are the terminal's and the window's sizes.
func (z *sizes) terminal() paneSizes {
	if z.window {
		return z.other
	}
	return z.paneSizes
}

func (z *sizes) windowed() paneSizes {
	if z.window {
		return z.paneSizes
	}
	return z.other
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
	case idSplitStackL:
		return splitStackL
	case idSplitStackR:
		return splitStackR
	case idSplitSettings:
		return splitSettings
	case idSplitBottom:
		return splitBottom
	case idSplitLogTree:
		return splitLogTree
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
	z, d := &s.sizes, &s.sizeDrag
	if m.Clicks == 2 {
		switch sp {
		case splitTree:
			z.treeW = 0
		case splitSessions:
			z.sessionsW = 0
		case splitStackL:
			z.stackL = 0
		case splitStackR:
			z.stackR = 0
		case splitSettings:
			z.settingsW = 0
		case splitBottom:
			z.termRows = 0
		case splitLogTree:
			z.logTreeW = 0
		}
		return true
	}
	*d = sizeDrag{split: sp}
	switch sp {
	case splitTree:
		d.start = s.rects[idSideLeft].W
	case splitSessions:
		d.start = s.rects[idSideRight].W
	case splitStackL, splitStackR:
		d.start = s.stackRows(sp == splitStackL, s.frameH)
	case splitSettings:
		d.start = s.rects[idSettingsGroups].W
	case splitBottom:
		d.start = s.termRows(s.frameH)
	case splitLogTree:
		d.start = s.rects[idLogTree].W
	}
	d.hold.press(m, moveDragThreshold)
	return true
}

func (s *State) mouseSplitter(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	if m.Button != flatte.MouseLeft || !s.startSplit(m) && !s.startSplitBorder(m) {
		return false
	}
	if m.Clicks == 2 {
		s.writeState(fx) // put back to the default size
	}
	return true
}

// dragSplit follows the pointer while a border is held.
func (s *State) dragSplit(m flatte.MouseEvent) {
	d, z := &s.sizeDrag, &s.sizes
	if !d.hold.move(m) {
		return
	}
	dx := m.X - int(math.Floor(d.hold.originX))
	dy := m.Y - int(math.Floor(d.hold.originY))
	w, h := s.frameW, s.frameH
	switch d.split {
	case splitTree:
		z.treeW = clamp(d.start+dx, minTreeW, max(w/2, minTreeW))
	case splitSessions:
		z.sessionsW = clamp(d.start-dx, minSessionsW, max(w/2, minSessionsW))
	case splitStackL:
		z.stackL = d.start - dy
		z.stackL = s.stackRows(true, h)
	case splitStackR:
		z.stackR = d.start - dy
		z.stackR = s.stackRows(false, h)
	case splitSettings:
		z.settingsW = clamp(d.start+dx, minSettingsGroupW, maxSettingsGroupW)
	case splitBottom:
		z.termRows = max(d.start-dy, minTermRows)
		z.termRows = s.termRows(h)
	case splitLogTree: // the commits keep their room, or the tree would give way to it
		z.logTreeW = clamp(d.start+dx, minLogTreeW, max(min(d.start+s.rects[idLogView].W-minLogCommits, maxLogTreeW), minLogTreeW))
	}
}

// hairSplit is a border inside a pane (the settings groups and the page,
// the Git Log's branches and commits): a splitter, drawn as the hairline it
// replaces.
func hairSplit(id string, g bool) layout.Node {
	if !g {
		return rule{NodeBase: layout.NodeBase{ID: id, W: layout.Fixed(1), H: layout.Grow(1)}, glyph: "│"}
	}
	return layout.Row{NodeBase: layout.NodeBase{ID: id, W: layout.Points(paneGapPoints), H: layout.Grow(1), Box: layout.Box{Resize: layout.ResizeColumns}},
		Align: layout.AlignStretch, Children: []layout.Node{layout.NewSpacer(), vrule(true), layout.NewSpacer()}}
}

func clamp(v, lo, hi int) int { return min(max(v, lo), hi) }

// roomyEditor is an editor width the agents pane grows from.
const roomyEditor = 90

// treeWidth, sessionsWidth and termRows are the pane sizes to lay out: the
// dragged size, or the default share of the frame. A dragged size is kept
// to what the frame has room for, so a size from a larger frame never
// pushes the editor below its minimum or off the frame.
func (s *State) treeWidth(frameW int) int {
	if s.sizes.treeW > 0 {
		room := frameW - minEditorCols - 1 // and its border
		if s.rightShown(frameW) {
			room -= minSessionsW + 1
		}
		return clamp(s.sizes.treeW, minTreeW, max(room, minTreeW))
	}
	if s.line > 0 { // a window's rows have icons, and names are what the pane is read for
		// As IntelliJ, a quarter of a window with room for it: 320 of 1280
		// points.
		return max(min(frameW/4, windowTreeW+max(frameW-wideWindowW, 0)/2, wideTreeW), treeMinW)
	}
	return min(max(frameW/5, treeMinW), treeMaxW)
}

func (s *State) sessionsWidth(frameW int) int {
	if s.sizes.sessionsW > 0 {
		room := frameW - minEditorCols - 1
		if s.leftShown(frameW) {
			room -= s.treeWidth(frameW) + 1
		}
		return clamp(s.sizes.sessionsW, minSessionsW, max(room, minSessionsW))
	}
	// Wider where the editor has room anyway: a row has the branch, the
	// state and its buttons on one line.
	left := 0
	if s.leftShown(frameW) {
		left = s.treeWidth(frameW)
	}
	return min(max(frameW/5, sessionsMinW, frameW-left-roomyEditor), sessionsMaxW)
}

// sessionsShown reports whether a frame frameW wide shows the agents pane.
func (s *State) sessionsShown(frameW int) bool {
	return frameW >= sessionsHideBelow && s.toolOn(toolAgents)
}

// termRows is the bottom area's height, and the terminal's first-open
// weight in the editors' split (and legacy workspace migration).
func (s *State) termRows(frameH int) int {
	if s.sizes.termRows > 0 {
		return clamp(s.sizes.termRows, minTermRows, max(frameH-minEditorRows-8, minTermRows))
	}
	rows, room := panelRows, max(frameH*2/5, 4)
	if s.gitLog.open && s.groupOf("log").bottom() { // under its header and filters, the commits and branches
		rows = logPanelRows
		room = max(room, min(frameH/2, leastLogRows)) // a low window still shows a few commits
	}
	return min(rows, room-1)
}

// vsplit is a draggable vertical border: in a window the gap between
// the panes on both sides, in a terminal the │ column.
func vsplit(id string, g bool) layout.Node {
	if g {
		return layout.Col{NodeBase: layout.NodeBase{ID: id, W: layout.Points(paneGapPoints), H: layout.Grow(1), Box: layout.Box{Resize: layout.ResizeColumns}}}
	}
	return rule{NodeBase: layout.NodeBase{ID: id, W: layout.Fixed(1), H: layout.Grow(1)}, glyph: "│"}
}

// hsplit is a draggable horizontal border between workspace boxes.
func hsplit(id string, g bool) layout.Node {
	if !g {
		return rule{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Fixed(1)}, glyph: "─", across: true}
	}
	return layout.Col{NodeBase: layout.NodeBase{ID: id, W: layout.Grow(1), H: layout.Points(paneGapPoints), Box: layout.Box{Resize: layout.ResizeRows}}}
}
