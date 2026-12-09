package app

import (
	"slices"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
)

// toolSide is where a tool window opens: a side pane or the bottom panel.
type toolSide int

const (
	sideLeft toolSide = iota
	sideRight
	sideBottom
)

// tool is a tool window, as in IntelliJ: a pane's content the side bars
// open and close. A side shows its open tools stacked, and a side tool can
// move to the other side (moveTool); adding a tool is an entry here (and
// its view where the side draws it).
type tool struct {
	id     string
	label  string
	cmd    string // its menu command: the toggle, and the tooltip's chord
	icon   layout.IconName
	side   toolSide
	open   func(s *State) bool                      // whether it shows now
	toggle func(s *State, fx flatte.Effects[State]) // shows or hides it
	// badge is a count on its button ("" none) and the count's color.
	badge func(s *State) (string, layout.TextColor)
}

// byMenu is a tool toggled by its menu command.
func byMenu(cmd string) func(*State, flatte.Effects[State]) {
	return func(s *State, fx flatte.Effects[State]) { s.menu(cmd, fx) }
}

var tools = []tool{
	{id: "files", label: "Files", cmd: mToggleFiles, icon: layout.IconFolder, side: sideLeft, toggle: byMenu(mToggleFiles), open: func(s *State) bool { return !s.hideTree }},
	{id: "agents", label: "Agents", cmd: mToggleAgents, icon: layout.IconSparkle, side: sideRight, toggle: byMenu(mToggleAgents), open: func(s *State) bool { return !s.hideSessions }},
	{id: "search", label: "Find in Files", cmd: mSearchPane, icon: layout.IconSearch, side: sideLeft, toggle: toggleSearch, open: func(s *State) bool { return !s.hideSearch }},
	{id: "problems", label: "Problems", cmd: mToggleProblems, icon: layout.IconWarning, side: sideLeft, toggle: byMenu(mToggleProblems), open: func(s *State) bool { return !s.hideProblems }, badge: (*State).problemsBadge},
	{id: "commit", label: "Commit", cmd: mCommit, icon: layout.IconGit, side: sideLeft, toggle: toggleCommit, open: (*State).commitShown},
	{id: "outline", label: "Outline", cmd: mToggleOutline, icon: layout.IconOutline, side: sideRight, toggle: byMenu(mToggleOutline), open: func(s *State) bool { return !s.hideOutline }},
	{id: "terminal", label: "Terminal", cmd: mToggleTerm, icon: layout.IconTerminal, side: sideBottom, toggle: byMenu(mToggleTerm), open: func(s *State) bool { return s.terms.open }},
}

// toggleSearch opens Find in Files with the keyboard in its query, or
// closes it.
func toggleSearch(s *State, fx flatte.Effects[State]) {
	if s.hideSearch {
		s.openSearch(fx)
		return
	}
	s.hideSearch = true
	s.leaveHidden()
}

// toolPrefix starts a side bar button's ID.
const toolPrefix = "tool:"

// toggleTool shows tool id (hiding the other tools on its side) or, when it
// shows, hides it.
func (s *State) toggleTool(id string, fx flatte.Effects[State]) {
	var t *tool
	for i := range tools {
		if tools[i].id == id {
			t = &tools[i]
		}
	}
	if t == nil {
		return
	}
	t.toggle(s, fx) // a side shows its open tools stacked
}

// toolClick handles a press on a side bar button.
func (s *State) toolClick(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	target := m.Target
	id, ok := strings.CutPrefix(target, toolPrefix)
	if !ok {
		return false
	}
	if isSidePane(id) { // shown or hidden on release, unless dragged to the other side
		s.railDrag = railDrag{id: id}
		s.railDrag.hold.press(m, moveDragThreshold)
		return true
	}
	s.toggleTool(id, fx)
	return true
}

// toolBar is a window's vertical bar of tool buttons at the left (or
// right) edge: the side's tools at the top, the bottom panel's on the left
// bar's foot, each highlighted while it shows.
func (s *State) toolBar(left bool) layout.Node {
	button := func(t tool) layout.Node {
		b := s.railButton(toolPrefix+t.id, t.icon, s.tip(t.label, t.cmd), t.open(s)).(layout.Row)
		if t.badge != nil {
			if text, color := t.badge(s); text != "" {
				b.Children = []layout.Node{
					layout.Icon{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Name: t.icon, Style: layout.TextStyle{Color: color}},
					layout.Label{NodeBase: layout.NodeBase{NoPadding: true}, Text: text, Style: layout.TextStyle{Role: layout.TextMeta, Color: color}},
				}
				b.Tooltip += " (" + text + ")"
			}
		}
		return b
	}
	var top, foot []layout.Node
	for _, t := range tools {
		switch {
		case s.sideOf(t) == sideLeft && left, s.sideOf(t) == sideRight && !left:
			top = append(top, button(t))
		case t.side == sideBottom && left:
			foot = append(foot, button(t))
		}
	}
	if left { // the gear, as in IntelliJ and VS Code
		foot = append(foot, s.railButton(idOpenSettings, layout.IconGear, s.tip("Settings", mSettings), s.settingsShown()))
	}
	kids := slices.Concat(top, []layout.Node{layout.NewSpacer()}, foot)
	id := idRailRight
	if left {
		id = idRailLeft
	}
	var box layout.Box
	if d := s.railDrag; d.over && s.dragTarget(left) { // where a dragged button would land
		box = layout.Box{Fill: layout.FillSelection, Round: true}
	}
	return layout.Col{
		NodeBase: layout.NodeBase{ID: id, W: layout.Points(toolBarPoints), H: layout.Grow(1), PadBottom: 1, Gap: 1, Box: box},
		Align:    layout.AlignCenter,
		Children: kids,
	}
}

// railButton is a side bar's button: a bare icon, on the panes' own
// surface while its pane or page shows.
func (s *State) railButton(id string, icon layout.IconName, tip string, on bool) layout.Node {
	fill := layout.FillNone
	if on {
		fill = s.paneFill()
	}
	return layout.Row{
		NodeBase: layout.NodeBase{ID: id, W: layout.ControlSize(), H: layout.ControlSize(), Tooltip: tip, Box: layout.Box{Fill: fill, Round: true, Interactive: true}},
		Align:    layout.AlignCenter,
		Children: []layout.Node{layout.Icon{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Name: icon, Style: subtle}},
	}
}

// toolBarPoints is a side bar's width in a window: its buttons with a
// few points to either side, so the panes start close to the window's
// edges.
const toolBarPoints = 34
