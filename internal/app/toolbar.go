package app

import (
	"slices"
	"strconv"

	"github.com/charmbracelet/x/ansi"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
)

const (
	idGoToFile     = "tb.goto"
	idToggleFiles  = "tb.files"
	idToggleTerm   = "tb.terminal"
	idToggleAgents = "tb.agents"
	idTermNew      = "term.new"
	idTermHide     = "term.hide"
	idTermSplit    = "term.split"
)

func toolButton(id string, icon layout.IconName, word string, on, g bool) layout.Node {
	box := layout.Box{Selected: on, Round: true, Interactive: true}
	if g {
		st := subtle
		if on {
			st = layout.TextStyle{}
		}
		box.Selected = false
		return layout.Row{NodeBase: layout.NodeBase{ID: id, W: titleControl(), H: titleControl(), Box: box}, Align: layout.AlignCenter,
			Children: []layout.Node{layout.Icon{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Name: icon, Style: st}}}
	}
	st := subtle
	if on {
		st = strong
	}
	return layout.Label{NodeBase: layout.NodeBase{ID: id, PadLeft: 1, PadRight: 1, Box: box}, Text: word, Style: st}
}

// titleButton is a window title bar's quiet button: an icon and a label
// (then extra, a chevron say), the hover wash showing it is one, pressed
// while what it opens is open.
func titleButton(id string, icon layout.IconName, label, tip string, pressed bool, extra ...layout.Node) layout.Node {
	box := layout.Box{Round: true, Interactive: true}
	if pressed {
		box.Fill = layout.FillPressed
	}
	return layout.Row{
		NodeBase: layout.NodeBase{ID: id, H: titleControl(), PadLeft: 1, PadRight: 1, Gap: 1, Tooltip: tip, Box: box},
		Align:    layout.AlignCenter,
		Children: slices.Concat([]layout.Node{kit.Icon(icon, layout.ColorSecondary)}, titleLabel(label), extra),
	}
}

// titleIcon is a title bar's button that is only an icon: off, dimmed, its
// tooltip still there; pressed while what it opens is open.
func titleIcon(id string, icon layout.IconName, label, tip string, off, pressed bool) layout.Row {
	box, style := layout.Box{Round: true, Interactive: !off}, subtle
	if pressed {
		box.Fill = layout.FillPressed
	}
	if off {
		style = layout.TextStyle{Color: layout.ColorDisabled}
	}
	return layout.Row{NodeBase: layout.NodeBase{ID: id, W: titleControl(), H: titleControl(), Tooltip: tip, Box: box, Access: layout.Access{Label: label}}, Align: layout.AlignCenter,
		Children: []layout.Node{layout.Icon{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Name: icon, Style: style}}}
}

// keepEnd has button's label keep its last n bytes when it is cut.
func keepEnd(button layout.Node, label string, n int) layout.Node {
	row, ok := button.(layout.Row)
	if !ok {
		return button
	}
	row.Children = slices.Clone(row.Children)
	for i, child := range row.Children {
		if l, ok := child.(layout.Label); ok && l.Text == label {
			l.KeepEnd = n
			row.Children[i] = l
		}
	}
	return row
}

// titleLabel is a title button's label, if it has one.
func titleLabel(label string) []layout.Node {
	if label == "" {
		return nil
	}
	return []layout.Node{layout.Label{Text: label, Style: body, Truncate: true}}
}

func (s *State) titleToolbar(g bool) layout.Node {
	if g {
		return layout.NewSpacer()
	}
	return s.toolbar(g)
}

func (s *State) toolbar(g bool) layout.Node {
	kids := []layout.Node{
		toolButton(idToggleFiles, s.sideIcon("files"), s.filesTitle(), s.toolOn(toolFiles), g),
		toolButton(idToggleTerm, layout.IconPanelBottom, "Terminal", s.terms.open, g),
	}
	if s.wide {
		word := "Agents"
		if n, _ := s.waitingBadge(); n != "" {
			word += " (" + n + ")"
		}
		kids = append(kids, toolButton(idToggleAgents, s.sideIcon("agents"), word, s.toolOn(toolAgents), g))
	}
	return layout.Row{NodeBase: layout.NodeBase{Gap: 1}, Align: layout.AlignCenter, Children: kids}
}

func (s *State) goToFileButton(g bool) layout.Node {
	box := layout.Box{Fill: layout.FillGlass, Round: true, Interactive: true}
	kids := []layout.Node{}
	chord := s.chord(mGoToFile)
	h, w, gap := layout.Fixed(1), 19+ansi.StringWidth(chord), 1
	if g {
		w = 34
		if tap := s.tapChord(mGoToFile); tap != "" && s.focused() != PaneTerminal { // IntelliJ's hint: Search Everywhere is ⇧⇧; a terminal keeps it (tapped)
			chord = tap
		}
		h = titleControl()
		kids = append(kids, kit.Icon(layout.IconSearch, layout.ColorSecondary))
	} else {
		box = layout.Box{Interactive: true}
	}
	kids = append(kids,
		layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: "Search anything…", Style: subtle, Truncate: true},
		layout.Label{Text: chord, Style: subtle},
	)
	return layout.Row{NodeBase: layout.NodeBase{ID: idGoToFile, W: layout.Fixed(w), H: h, PadLeft: 1, PadRight: 1, Gap: gap, Box: box}, Align: layout.AlignCenter, Children: kids}
}

func (s *State) chromeClick(target string, fx flatte.Effects[State]) bool {
	p, base, other := paneOf(target)
	if !other {
		p = s.pane
	}
	switch base {
	case idLightPromote:
		s.menu(mOpenAsProject, fx)
	case idGoToFile:
		s.menu(mGoToFile, fx)
	case idBranchButton:
		s.openBranches(fx)
	case idWorkListButton:
		s.toggleWorkList()
	case idSpaceButton:
		s.openSwitcher(fx)
	case idToggleFiles:
		s.toggleTool(toolFiles, fx)
	case idToggleTerm:
		s.toggleTool("terminal", fx)
	case idToggleAgents:
		s.toggleTool(toolAgents, fx)
	case idAddFolder:
		s.menu(mAddFolder, fx)
	case idTreeOpened:
		s.menu(mSelectOpened, fx)
	case idTreeExpand:
		s.menu(mExpandFolder, fx)
	case idTreeCollapse:
		s.menu(mCollapseAll, fx)
	case idGoBack, idGoForward:
		s.pressHistory(base, fx)
	case idTreeNarrow:
		s.setNarrow(!s.agents.narrow)
	case idTreeShowAll:
		s.setNarrow(false)
	case idTermNew:
		s.newTerminalHereAt(p, fx)
	case idTermSplit:
		s.splitTerminal(s.terminalAtPane(p), dropRight, fx)
	case idTermHide:
		s.hideTerminal()
	default:
		return false
	}
	return true
}

func (s *State) termTabName(tm *terminal) string {
	if tm.exited && tm.err == nil {
		return s.termName(tm) + " (exited)"
	}
	return s.termName(tm)
}

func (s *State) termNumber(tm *terminal) layout.Node {
	tone := kit.ToneNeutral
	if s.terms.open && tm == s.terms.current() {
		tone = kit.ToneInfo
	}
	n := strconv.Itoa(slices.Index(s.terms.list, tm) + 1)
	chip := kit.Badge{Text: n, Tone: tone}.Layout().(layout.Label)
	if s.terminalHidden(tm) { // an agent row's: the number without its chip
		chip.Box.Fill, chip.Style.Color = layout.FillNone, layout.ColorDisabled
	}
	if tm == s.terms.pointed {
		chip.Box.Fill, chip.Style.Color = layout.FillAccent, layout.ColorOnAccent
	}
	return chip
}
