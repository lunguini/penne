package app

import (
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
// open and close. A side shows one tool at a time; adding a tool is an
// entry here (and its view where the side draws it).
type tool struct {
	id     string
	label  string
	keys   string // the shortcut, for the tooltip
	icon   layout.IconName
	side   toolSide
	open   func(s *State) bool                      // whether it shows now
	toggle func(s *State, fx flatte.Effects[State]) // shows or hides it
}

// byMenu is a tool toggled by its menu command.
func byMenu(cmd string) func(*State, flatte.Effects[State]) {
	return func(s *State, fx flatte.Effects[State]) { s.menu(cmd, fx) }
}

var tools = []tool{
	{id: "files", label: "Files", keys: "⌘B", icon: layout.IconFolder, side: sideLeft, toggle: byMenu(mToggleFiles), open: func(s *State) bool { return !s.hideTree }},
	{id: "agents", label: "Agents", keys: "⌥⌘B", icon: layout.IconSparkle, side: sideRight, toggle: byMenu(mToggleAgents), open: func(s *State) bool { return !s.hideSessions }},
	{id: "terminal", label: "Terminal", keys: "⌘J", icon: layout.IconTerminal, side: sideBottom, toggle: byMenu(mToggleTerm), open: func(s *State) bool { return s.terms.open }},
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
	if !t.open(s) {
		for _, o := range tools {
			if o.side == t.side && o.id != t.id && o.open(s) {
				o.toggle(s, fx)
			}
		}
	}
	t.toggle(s, fx)
}

// toolClick handles a press on a side bar button.
func (s *State) toolClick(target string, fx flatte.Effects[State]) bool {
	id, ok := strings.CutPrefix(target, toolPrefix)
	if !ok {
		return false
	}
	s.toggleTool(id, fx)
	return true
}

// toolBar is a window's vertical bar of tool buttons at the left (or
// right) edge: the side's tools at the top, the bottom panel's on the left
// bar's foot, each highlighted while it shows.
func (s *State) toolBar(left bool) layout.Node {
	button := func(t tool) layout.Node {
		return railButton(toolPrefix+t.id, t.icon, t.label+"  "+t.keys, t.open(s))
	}
	var top, foot []layout.Node
	for _, t := range tools {
		switch {
		case t.side == sideLeft && left, t.side == sideRight && !left:
			top = append(top, button(t))
		case t.side == sideBottom && left:
			foot = append(foot, button(t))
		}
	}
	if left { // the gear, as in IntelliJ and VS Code
		foot = append(foot, railButton(idOpenSettings, layout.IconGear, "Settings  ⌘,", s.settingsShown()))
	}
	kids := append(top, layout.NewSpacer())
	kids = append(kids, foot...)
	return layout.Col{
		NodeBase: layout.NodeBase{W: layout.Points(toolBarPoints), H: layout.Grow(1), PadTop: 1, PadBottom: 1, Gap: 1},
		Align:    layout.AlignCenter,
		Children: kids,
	}
}

// railButton is a side bar's button: an icon on white glass (FillGlass),
// so it reads the same whatever the window's translucency shows behind
// it. While its pane or page shows, the icon turns accent and the
// toggled-on wash (FillPressed) deepens the glass — never a blue fill,
// which the blur tinted.
func railButton(id string, icon layout.IconName, tip string, on bool) layout.Node {
	st, wash := subtle, layout.FillNone
	if on {
		st, wash = layout.TextStyle{Color: layout.ColorAccent}, layout.FillPressed
	}
	button := layout.Row{
		NodeBase: layout.NodeBase{ID: id, W: layout.Grow(1), H: layout.Grow(1), Tooltip: tip, Box: layout.Box{Fill: wash, Round: true, Interactive: true}},
		Align:    layout.AlignCenter,
		Children: []layout.Node{layout.Icon{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Name: icon, Style: st}},
	}
	// Interactive without an ID: no hover of its own, the control radius.
	return layout.Row{NodeBase: layout.NodeBase{W: layout.ControlSize(), H: layout.ControlSize(), Box: layout.Box{Fill: layout.FillGlass, Round: true, Interactive: true}}, Children: []layout.Node{button}}
}

// toolBarPoints is a side bar's width in a window.
const toolBarPoints = 40
