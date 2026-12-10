package app

import (
	"slices"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"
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
	idBottomArea   = "bottom.area"   // the bottom groups' panes
	idSplitBottom  = "split.bottom"  // the border above them
	idTermDock     = "terminal.dock" // the terminal panes away from the editors
	minStackedRows = 4               // the least a stacked pane keeps
)

// paneShown reports whether side pane id shows in a frame frameW wide.
func (s *State) paneShown(id string, frameW int) bool {
	if s.light {
		return false // the light editor has only its editors
	}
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
	case "log":
		return s.gitLog.open
	case "terminal": // its panes, when they show away from the editors
		return s.terminalAway()
	}
	return false
}

// sidePanes are the panes showing on a side, top to bottom: its top
// group's tools, in the group's order.
func (s *State) sidePanes(left bool, frameW int) []string {
	g := groupRightTop
	if left {
		g = groupLeftTop
	}
	return s.shownIn(frameW, g)
}

// shownIn are the tools of groups that show, in order.
func (s *State) shownIn(frameW int, groups ...railGroup) []string {
	var ids []string
	for _, g := range groups {
		for _, id := range s.railOrder()[g] {
			if s.paneShown(id, frameW) {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

// leftShown and rightShown report a side showing a pane.
func (s *State) leftShown(frameW int) bool  { return len(s.sidePanes(true, frameW)) > 0 }
func (s *State) rightShown(frameW int) bool { return len(s.sidePanes(false, frameW)) > 0 }

// sideColumn is a side's panes, stacked with a border between them, at
// the side's width; nil when none shows.
func (s *State) sideColumn(left bool, frameW, frameH int, g bool, pal *theme.Palette) layout.Node {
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
		n := s.toolPane(p, frameW, g, pal)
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

// toolPane is tool id's pane, filling the room it is given.
func (s *State) toolPane(id string, frameW int, g bool, pal *theme.Palette) layout.Col {
	var n layout.Col
	switch id {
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
	case "log":
		n = s.gitLogPane(frameW, g, pal).(layout.Col)
	case "terminal":
		n = s.terminalDock(g, pal)
	}
	n.W, n.H = layout.Grow(1), layout.Grow(1)
	return n
}

// bottomArea is the bottom groups' panes side by side under the editors,
// the left group's first, at the bottom's height; nil when no tool but the
// terminal is there (the terminal alone stays in the editors' split, where
// it can be split and dragged).
func (s *State) bottomArea(frameW, frameH int, g bool, pal *theme.Palette) layout.Node {
	if !s.bottomToolsOpen() {
		return nil
	}
	ids := s.shownIn(frameW, groupLeftBottom, groupRightBottom)
	if len(ids) == 0 {
		return nil
	}
	var kids []layout.Node
	for i, id := range ids {
		if i > 0 {
			kids = append(kids, vsplit("", g))
		}
		kids = append(kids, s.toolPane(id, frameW, g, pal))
	}
	return layout.Row{NodeBase: layout.NodeBase{ID: idBottomArea, W: layout.Grow(1), H: layout.Fixed(s.termRows(frameH))}, Children: kids}
}

// bottomToolsOpen reports a tool other than the terminal open in a bottom
// group: the bottom area shows.
func (s *State) bottomToolsOpen() bool {
	order := s.railOrder()
	for _, id := range slices.Concat(order[groupLeftBottom], order[groupRightBottom]) {
		if t, ok := s.toolFor(id); ok && id != "terminal" && t.open(s) {
			return true
		}
	}
	return false
}

// terminalAway reports the terminal panes showing away from the editors'
// split: on a side, or in the bottom area beside other tools.
func (s *State) terminalAway() bool {
	if !s.terms.open || !s.hasTerminalOnlyPane() {
		return false
	}
	return !s.groupOf("terminal").bottom() || s.bottomToolsOpen()
}

// termsInWorkspace reports the terminal panes drawn in the editors' split.
func (s *State) termsInWorkspace() bool { return s.terms.open && !s.terminalAway() }

// terminalDock is the terminal panes, as the editors' split has them,
// drawn where the terminal's button put them.
func (s *State) terminalDock(g bool, pal *theme.Palette) layout.Col {
	tree := withoutPanes(s.splits, func(i int) bool { return i < 0 || i >= len(s.panes) || !s.panes[i].terminalOnly() })
	return layout.Col{NodeBase: layout.NodeBase{ID: idTermDock}, Children: []layout.Node{splitLayout(tree, idTermDock+":", nil, g, s.paneLeaf(g, pal))}}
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
	if !s.groupOf(id).left() {
		label = "Move to Left Side"
	}
	return action(actMoveSide, id, label)
}

// moveToOtherSide moves tool id to the other side's group at its level,
// showing it there, and keeps the layout.
func (s *State) moveToOtherSide(id string, fx flatte.Effects[State]) {
	s.placeTool(id, s.groupOf(id).across(), -1, fx)
}

// toolFor is tool id (read at run time, not in package initialisation).
func (s *State) toolFor(id string) (tool, bool) {
	for _, t := range toolTable() {
		if t.id == id {
			return t, true
		}
	}
	return tool{}, false
}

// sideIcon is a side pane's toggle icon: the sidebar on its side.
func (s *State) sideIcon(id string) layout.IconName {
	if !s.groupOf(id).left() {
		return layout.IconSidebarRight
	}
	return layout.IconSidebarLeft
}

// railTools reports a side bar with a tool button (the left one always
// has the gear).
func (s *State) railTools(left bool) bool {
	if left {
		return true
	}
	order := s.railOrder()
	return len(order[groupRightTop])+len(order[groupRightBottom]) > 0
}
