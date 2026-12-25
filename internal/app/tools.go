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
	cmd    string // its menu command (summonTool), and the tooltip's chord
	icon   layout.IconName
	home   railGroup
	pane   Pane                                     // where the keyboard is while the tool has it
	focus  func(s *State, fx flatte.Effects[State]) // gives it the keyboard once open (nil: pane is all there is to it)
	open   func(s *State) bool                      // whether it shows now, for a tool toolsShown does not keep
	toggle func(s *State, fx flatte.Effects[State]) // shows or hides it: its button (its command is summonTool)
	// badge is a count on its button ("" none) and the count's color.
	badge func(s *State) (string, layout.TextColor)
}

// flips is a tool that only shows or hides.
func flips(id string) func(*State, flatte.Effects[State]) {
	return func(s *State, _ flatte.Effects[State]) {
		s.flipTool(id)
		s.leaveHidden()
	}
}

// The tools whose open or closed state is toolsShown's.
const (
	toolFiles    = "files"
	toolAgents   = "agents"
	toolSearch   = "search"
	toolProblems = "problems"
	toolCommit   = "commit"
	toolOutline  = "outline"
)

// toolsShown is which tool windows are open, by tool id: the one place
// that says so (a tool that keeps its own, the terminal and the Git Log,
// has an open func instead). New starts with
// Files open; Agents opens with the first session (showFirstSession).
type toolsShown map[string]bool

// toolOn reports whether tool id is open.
func (s *State) toolOn(id string) bool { return s.toolsOn[id] }

// setTool opens or closes tool id.
func (s *State) setTool(id string, on bool) {
	if s.toolsOn == nil {
		s.toolsOn = toolsShown{}
	}
	s.toolsOn[id] = on
	if id == toolAgents {
		s.agents.awaited = false
	}
}

// flipTool opens tool id when closed, and closes it when open.
func (s *State) flipTool(id string) { s.setTool(id, !s.toolOn(id)) }

// isOpen reports whether t shows now.
func (t tool) isOpen(s *State) bool {
	if t.open != nil {
		return t.open(s)
	}
	return s.toolOn(t.id)
}

var tools = []tool{
	{id: toolFiles, label: "Files", cmd: mToggleFiles, icon: layout.IconFolder, home: groupLeftTop, pane: PaneTree, toggle: flips(toolFiles)},
	{id: toolAgents, label: "Agents", cmd: mToggleAgents, icon: layout.IconSparkle, home: groupRightTop, pane: PaneSessions, toggle: flips(toolAgents), badge: (*State).waitingBadge},
	{id: toolSearch, label: "Find in Files", cmd: mSearchPane, icon: layout.IconSearch, home: groupLeftTop, pane: PaneSearch, focus: (*State).openSearch, toggle: toggleSearch},
	{id: toolProblems, label: "Problems", cmd: mToggleProblems, icon: layout.IconWarning, home: groupLeftTop, pane: PaneProblems, toggle: (*State).toggleProblems, badge: (*State).problemsBadge},
	{id: toolCommit, label: "Commit", cmd: mCommit, icon: layout.IconGit, home: groupLeftTop, pane: PaneCommit, focus: (*State).openCommit, toggle: toggleCommit},
	{id: toolOutline, label: "Outline", cmd: mToggleOutline, icon: layout.IconOutline, home: groupRightTop, pane: PaneOutline, toggle: flips(toolOutline)},
	{id: "terminal", label: "Terminal", cmd: mToggleTerm, icon: layout.IconTerminal, home: groupLeftBottom, pane: PaneTerminal, focus: (*State).focusTerminal, toggle: (*State).toggleTerminal, open: func(s *State) bool { return s.terms.open }},
	{id: "log", label: "Git Log", cmd: mGitLog, icon: layout.IconBranch, home: groupLeftBottom, pane: PaneGitLog, toggle: toggleGitLog, open: func(s *State) bool { return s.gitLog.open }},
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
	if !s.toolOn(toolSearch) {
		s.openSearch(fx)
		return
	}
	s.setTool(toolSearch, false)
	s.leaveHidden()
}

// toolPrefix starts a side bar button's ID.
const toolPrefix = "tool:"

// toggleTool shows tool id (hiding the other tools on its side) or, when it
// shows, hides it: a side bar's or the title bar's button.
func (s *State) toggleTool(id string, fx flatte.Effects[State]) {
	if t, ok := s.toolFor(id); ok && s.commandHere(t.cmd) {
		s.notice = ""
		s.rememberQuickCommand(t.cmd)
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
		b := s.railButton(toolPrefix+t.id, t.icon, s.tip(t.label, t.cmd), t.isOpen(s)).(layout.Row)
		if t.badge != nil {
			if text, color := t.badge(s); text != "" {
				b.Children = []layout.Node{
					layout.Icon{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Name: t.icon, Style: layout.TextStyle{Color: color}},
					layout.Label{NodeBase: layout.NodeBase{NoPadding: true}, Text: badgeText(text), Style: layout.TextStyle{Role: layout.TextMeta, Color: color, Size: badgeSize(text)}},
					layout.Col{NodeBase: layout.NodeBase{W: layout.Points(badgeInset), NoPadding: true}},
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

// badgeInset keeps a count off its button's edge, which is the window's at
// the right bar.
const badgeInset = 3

// badgeText is a count as its button shows it; the tooltip has it whole.
func badgeText(count string) string {
	if len(count) > 2 {
		return "99+"
	}
	return count
}

// badgeSize is a badge's type size in points, the same at every text size:
// the bar and its buttons do not grow with the text.
func badgeSize(count string) float64 {
	if len(count) > 2 {
		return 9
	}
	return 11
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
