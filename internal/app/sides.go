package app

import (
	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
)

// Layout IDs of the side columns, the border between two panes stacked in
// one, and the side bars.
const (
	idSideLeft     = "side.left"
	idSideRight    = "side.right"
	idSplitStackL  = "split.stack.left"  // the left side's two panes
	idSplitStackR  = "split.stack.right" // the right side's
	idRailLeft     = "rail.left"
	idRailRight    = "rail.right"
	minStackedRows = 4 // the least a stacked pane keeps
)

// sideOf is the side tool t shows on: where the user moved it, else its
// own.
func (s *State) sideOf(t tool) toolSide {
	if side, ok := s.toolSides[t.id]; ok && t.side != sideBottom {
		return side
	}
	return t.side
}

// moveTool puts side pane id on side (left or right), with its button.
func (s *State) moveTool(id string, side toolSide) {
	own, ok := sidePaneHome[id]
	if !ok || side == sideBottom {
		return
	}
	if s.toolSides == nil {
		s.toolSides = map[string]toolSide{}
	}
	if side == own {
		delete(s.toolSides, id)
	} else {
		s.toolSides[id] = side
	}
}

// sidePaneHome is each movable side pane's own side (as in tools, which
// cannot be read here: tools' toggles reach this through the menus).
var sidePaneHome = map[string]toolSide{"files": sideLeft, "agents": sideRight, "outline": sideRight, "search": sideLeft, "problems": sideLeft, "commit": sideLeft}

// paneShown reports whether side pane id shows in a frame frameW wide.
func (s *State) paneShown(id string, frameW int) bool {
	switch id {
	case "files":
		return !s.hideTree
	case "agents":
		return s.sessionsShown(frameW)
	case "outline":
		return !s.hideOutline && frameW >= sessionsHideBelow
	case "search":
		return !s.hideSearch
	case "problems":
		return !s.hideProblems
	case "commit":
		return s.commitShown()
	}
	return false
}

// sidePanes are the panes showing on a side, top to bottom.
func (s *State) sidePanes(left bool, frameW int) []string {
	want := sideRight
	if left {
		want = sideLeft
	}
	var ids []string
	for _, t := range tools {
		if s.sideOf(t) == want && s.paneShown(t.id, frameW) {
			ids = append(ids, t.id)
		}
	}
	return ids
}

// leftShown and rightShown report a side showing a pane.
func (s *State) leftShown(frameW int) bool  { return len(s.sidePanes(true, frameW)) > 0 }
func (s *State) rightShown(frameW int) bool { return len(s.sidePanes(false, frameW)) > 0 }

// sideColumn is a side's panes, stacked with a border between them, at
// the side's width; nil when none shows.
func (s *State) sideColumn(left bool, frameW, frameH int, g bool) layout.Node {
	ids := s.sidePanes(left, frameW)
	if len(ids) == 0 {
		return nil
	}
	id, w, split := idSideRight, s.sessionsWidth(frameW), idSplitStackR
	if left {
		id, w, split = idSideLeft, s.treeWidth(frameW), idSplitStackL
	}
	var kids []layout.Node
	for i, p := range ids {
		var n layout.Col
		switch p {
		case "files":
			n = s.treePane(frameW, g).(layout.Col)
		case "agents":
			n = s.sessionsPane(frameW, g).(layout.Col)
		case "outline":
			n = s.outlinePane(frameW, g).(layout.Col)
		case "search":
			n = s.searchPane(frameW, g).(layout.Col)
		case "problems":
			n = s.problemsPane(frameW, g).(layout.Col)
		case "commit":
			n = s.commitPane(frameW, g).(layout.Col)
		}
		n.W, n.H = layout.Grow(1), layout.Grow(1)
		switch {
		case i > 0 && i == len(ids)-1: // the last pane takes the dragged size
			n.H = layout.Fixed(s.stackRows(left, frameH))
			kids = append(kids, hsplit(split, g))
		case i > 0: // a third pane shares the rest evenly
			kids = append(kids, hsplit("", g))
		}
		kids = append(kids, n)
	}
	return layout.Col{NodeBase: layout.NodeBase{ID: id, W: layout.Fixed(w), H: layout.Grow(1)}, Children: kids}
}

// stackRows is the lower pane's height on a side showing two: the
// dragged size, else half the side.
func (s *State) stackRows(left bool, frameH int) int {
	rows := s.sizes.stackR
	if left {
		rows = s.sizes.stackL
	}
	room := max(frameH-4, 2*minStackedRows) // less the header and status bars
	if rows <= 0 {
		return room / 2
	}
	return clamp(rows, minStackedRows, room-minStackedRows)
}

// moveSideItem is the menu item that moves side pane id to the other side.
func (s *State) moveSideItem(id string) flatte.MenuItem {
	label := "Move to Right Side"
	if t, ok := s.toolFor(id); ok && s.sideOf(t) == sideRight {
		label = "Move to Left Side"
	}
	return action(actMoveSide, id, label)
}

// moveToOtherSide moves side pane id to the other side, showing it there,
// and keeps the layout.
func (s *State) moveToOtherSide(id string, fx flatte.Effects[State]) {
	t, ok := s.toolFor(id)
	if !ok {
		return
	}
	to := sideLeft
	if s.sideOf(t) == sideLeft {
		to = sideRight
	}
	s.moveTool(id, to)
	if !t.open(s) {
		t.toggle(s, fx)
	}
	s.writeState(fx)
}

// toolFor is tool id (read at run time, not in package initialisation).
func (s *State) toolFor(id string) (tool, bool) {
	for _, t := range tools {
		if t.id == id {
			return t, true
		}
	}
	return tool{}, false
}

// isSidePane reports a tool that can move between the sides.
func isSidePane(id string) bool { _, ok := sidePaneHome[id]; return ok }

// railDrag is a side bar button held: a click shows or hides its pane on
// release; dragged onto the other side bar, the pane moves there.
type railDrag struct {
	hold pointerHold
	id   string
	over bool // the pointer is over the other side bar
}

// dragRailButton follows the pointer while a side bar button is held.
func (s *State) dragRailButton(m flatte.MouseEvent) {
	d := &s.railDrag
	d.hold.move(m)
	d.over = d.hold.moved && s.overOtherRail(d.id, m.X, m.Y)
}

// dropRailButton ends a side bar button's hold: a click toggles its pane,
// a drop on the other side bar moves the pane there.
func (s *State) dropRailButton(m flatte.MouseEvent, fx flatte.Effects[State]) {
	d := s.railDrag
	moved := s.railDrag.hold.release()
	s.railDrag = railDrag{}
	switch {
	case !moved:
		s.toggleTool(d.id, fx)
	case s.overOtherRail(d.id, m.X, m.Y):
		s.moveToOtherSide(d.id, fx)
	}
}

// overOtherRail reports (x, y) on the side bar, or the side, other than
// the one tool id is on.
func (s *State) overOtherRail(id string, x, y int) bool {
	t, ok := s.toolFor(id)
	if !ok {
		return false
	}
	rail, side := idRailRight, idSideRight
	if s.sideOf(t) == sideRight {
		rail, side = idRailLeft, idSideLeft
	}
	return s.rects[rail].Contains(x, y) || s.rects[side].Contains(x, y)
}

// dragTarget reports the side bar (left or right) a held button would move
// its pane to: the other one than its own.
func (s *State) dragTarget(left bool) bool {
	t, ok := s.toolFor(s.railDrag.id)
	return ok && (s.sideOf(t) == sideRight) == left
}

// sideIcon is a side pane's toggle icon: the sidebar on its side.
func (s *State) sideIcon(id string) layout.IconName {
	if t, ok := s.toolFor(id); ok && s.sideOf(t) == sideRight {
		return layout.IconSidebarRight
	}
	return layout.IconSidebarLeft
}

// railTools reports a side bar with a tool button (the left one always
// has the terminal's and the gear).
func (s *State) railTools(left bool) bool {
	if left {
		return true
	}
	for _, t := range tools {
		if s.sideOf(t) == sideRight {
			return true
		}
	}
	return false
}
