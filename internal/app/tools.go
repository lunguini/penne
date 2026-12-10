package app

import (
	"slices"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
)

// tool is a tool window, as in IntelliJ: a pane's content the side bars
// open and close. Its button sits in one of the bars' four groups (home,
// until the user moves it: moveToolTo), which says where it opens: a top
// group's tools stack in that side's column, a bottom group's share the
// bottom area. Adding a tool is an entry here (and its view in toolPane).
type tool struct {
	id     string
	label  string
	cmd    string // its menu command: the toggle, and the tooltip's chord
	icon   layout.IconName
	home   railGroup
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
	{id: "files", label: "Files", cmd: mToggleFiles, icon: layout.IconFolder, home: groupLeftTop, toggle: byMenu(mToggleFiles), open: func(s *State) bool { return !s.hideTree }},
	{id: "agents", label: "Agents", cmd: mToggleAgents, icon: layout.IconSparkle, home: groupRightTop, toggle: byMenu(mToggleAgents), open: func(s *State) bool { return !s.hideSessions }},
	{id: "search", label: "Find in Files", cmd: mSearchPane, icon: layout.IconSearch, home: groupLeftTop, toggle: toggleSearch, open: func(s *State) bool { return !s.hideSearch }},
	{id: "problems", label: "Problems", cmd: mToggleProblems, icon: layout.IconWarning, home: groupLeftTop, toggle: byMenu(mToggleProblems), open: func(s *State) bool { return !s.hideProblems }, badge: (*State).problemsBadge},
	{id: "commit", label: "Commit", cmd: mCommit, icon: layout.IconGit, home: groupLeftTop, toggle: toggleCommit, open: (*State).commitShown},
	{id: "outline", label: "Outline", cmd: mToggleOutline, icon: layout.IconOutline, home: groupRightTop, toggle: byMenu(mToggleOutline), open: func(s *State) bool { return !s.hideOutline }},
	{id: "terminal", label: "Terminal", cmd: mToggleTerm, icon: layout.IconTerminal, home: groupLeftBottom, toggle: byMenu(mToggleTerm), open: func(s *State) bool { return s.terms.open }},
	{id: "log", label: "Git Log", cmd: mGitLog, icon: layout.IconBranch, home: groupLeftBottom, toggle: toggleGitLog, open: func(s *State) bool { return s.gitLog.open }},
}

// toolTable is tools, read through a function set at initialisation: the
// tools' toggles reach code that reads the table (the layout a saved
// workspace restores), which a direct read would make an initialisation
// cycle.
var toolTable func() []tool

func init() { toolTable = func() []tool { return tools } }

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
	if t, ok := s.toolFor(id); ok {
		t.toggle(s, fx) // a side shows its open tools stacked
	}
}

// toolClick handles a press on a side bar button.
func (s *State) toolClick(m flatte.MouseEvent) bool {
	target := m.Target
	id, ok := strings.CutPrefix(target, toolPrefix)
	if !ok {
		return false
	}
	if _, ok := s.toolFor(id); !ok {
		return false
	}
	// Shown or hidden on release, unless dragged to another group or place.
	s.railDrag = railDrag{id: id, x: m.X, y: m.Y}
	s.railDrag.hold.press(m, moveDragThreshold)
	return true
}

// toolBar is a window's vertical bar of tool buttons at the left (or
// right) edge: its top group, then its bottom group at the foot (the gear
// last on the left), each button highlighted while its tool shows. While a
// button is dragged it leaves its place, and an accent line shows where it
// would land.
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
	top, foot := groupLeftTop, groupLeftBottom
	if !left {
		top, foot = groupRightTop, groupRightBottom
	}
	group := func(g railGroup) []layout.Node {
		var kids []layout.Node
		for i, id := range s.railOthers(g) {
			if s.railDrag.lands(g, i) {
				kids = append(kids, railInsertLine())
			}
			if t, ok := s.toolFor(id); ok {
				kids = append(kids, button(t))
			}
		}
		if s.railDrag.lands(g, len(s.railOthers(g))) {
			kids = append(kids, railInsertLine())
		}
		return kids
	}
	bottom := group(foot)
	if left { // the gear, as in IntelliJ and VS Code
		bottom = append(bottom, s.railButton(idOpenSettings, layout.IconGear, s.tip("Settings", mSettings), s.settingsShown()))
	}
	kids := slices.Concat(group(top), []layout.Node{layout.NewSpacer()}, bottom)
	id := idRailRight
	if left {
		id = idRailLeft
	}
	return layout.Col{
		NodeBase: layout.NodeBase{ID: id, W: layout.Points(toolBarPoints), H: layout.Grow(1), PadBottom: 1, Gap: 1},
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
