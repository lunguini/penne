package app

import (
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
)

// Layout IDs of the window chrome: the title bar's toolbar and the terminal
// panel's tabs and buttons.
const (
	idGoToFile     = "tb.goto"
	idToggleFiles  = "tb.files"
	idToggleTerm   = "tb.terminal"
	idToggleAgents = "tb.agents"
	termTabPrefix  = "termtab:"
	termXPrefix    = "termx:"
	idTermNew      = "term.new"
	idTermHide     = "term.hide"
)

// toolButton is a toolbar toggle: an icon in a window, a short word in a
// terminal, highlighted while its pane shows.
func toolButton(id string, icon layout.IconName, word string, on, g bool) layout.Node {
	box := layout.Box{Selected: on, Round: true, Interactive: true}
	if g {
		// A window shows the state in the icon (bright on, dim off) rather
		// than a filled block, as Zed's and Xcode's toolbars do.
		st := subtle
		if on {
			st = layout.TextStyle{}
		}
		box.Selected = false
		return layout.Row{NodeBase: layout.NodeBase{ID: id, W: layout.ControlSize(), H: layout.ControlSize(), Box: box}, Align: layout.AlignCenter,
			Children: []layout.Node{layout.Icon{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Name: icon, Style: st}}}
	}
	st := subtle
	if on {
		st = strong
	}
	return layout.Label{NodeBase: layout.NodeBase{ID: id, PadLeft: 1, PadRight: 1, Box: box}, Text: word, Style: st}
}

// titleToolbar is the title bar's pane toggles in a terminal (a window
// has the side tool bars instead, so it shows none).
func (s *State) titleToolbar(g bool) layout.Node {
	if g {
		return layout.NewSpacer()
	}
	return s.toolbar(g)
}

// toolbar is the pane toggles as words.
func (s *State) toolbar(g bool) layout.Node {
	kids := []layout.Node{
		toolButton(idToggleFiles, layout.IconSidebarLeft, "Files", !s.hideTree, g),
		toolButton(idToggleTerm, layout.IconPanelBottom, "Terminal", s.terms.open, g),
	}
	if s.wide { // the agents pane only fits a wide frame
		kids = append(kids, toolButton(idToggleAgents, layout.IconSidebarRight, "Agents", !s.hideSessions, g))
	}
	return layout.Row{NodeBase: layout.NodeBase{Gap: 1}, Align: layout.AlignCenter, Children: kids}
}

// goToFileButton is the centered "Go to file" field look-alike that opens
// quick open.
func (s *State) goToFileButton(g bool) layout.Node {
	box := layout.Box{Fill: layout.FillField, Round: true, Interactive: true, Border: layout.BorderRounded}
	kids := []layout.Node{}
	h, w, chord, gap := layout.Fixed(1), 20, "^P", 0 // a terminal has no ⌘
	if g {
		w, chord, gap = 34, "⌘P", 1
		h = layout.ControlSize()
		// A 14pt icon with a step's gap before the text, as kit icons sit.
		kids = append(kids, layout.Icon{NodeBase: layout.NodeBase{W: layout.Points(14)}, Name: layout.IconSearch, Text: "⌕ ", Style: subtle})
		box.Border = layout.BorderNone
	} else {
		box = layout.Box{Interactive: true}
	}
	kids = append(kids,
		layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: "Go to file…", Style: subtle, Truncate: true},
		layout.Label{Text: chord, Style: subtle},
	)
	return layout.Row{NodeBase: layout.NodeBase{ID: idGoToFile, W: layout.Fixed(w), H: h, PadLeft: 1, PadRight: 1, Gap: gap, Box: box}, Align: layout.AlignCenter, Children: kids}
}

// chromeClick handles a press on the toolbar or the terminal panel's tabs
// and buttons; it reports whether the press was theirs.
func (s *State) chromeClick(target string, fx flatte.Effects[State]) bool {
	switch {
	case target == idGoToFile:
		s.menu(mGoToFile, fx)
	case target == idToggleFiles:
		s.menu(mToggleFiles, fx)
	case target == idToggleTerm:
		s.menu(mToggleTerm, fx)
	case target == idToggleAgents:
		s.menu(mToggleAgents, fx)
	case target == idTermNew:
		s.menu(mNewTerm, fx)
	case target == idTermHide:
		s.hideTerminal()
	case strings.HasPrefix(target, termXPrefix):
		if i, err := strconv.Atoi(strings.TrimPrefix(target, termXPrefix)); err == nil {
			s.requestCloseTerminal(i, fx)
		}
	case strings.HasPrefix(target, termTabPrefix):
		if i, err := strconv.Atoi(strings.TrimPrefix(target, termTabPrefix)); err == nil && i < len(s.terms.list) {
			s.terms.cur = i
			s.focus.Select(int(PaneTerminal))
		}
	default:
		return false
	}
	return true
}

// termTabs is the terminal panel's tab strip: each terminal a tab (click to
// show it, ✕ to close it), then + for a new one.
func (s *State) termTabs(g bool) []layout.Node {
	t := &s.terms
	var tabs []layout.Node
	for i, tm := range t.list {
		st := subtle
		if i == t.cur {
			st = strong
		}
		name := tm.name()
		if tm.exited && tm.err == nil {
			name += " (exited)"
		}
		close := layout.Icon{NodeBase: layout.NodeBase{ID: termXPrefix + strconv.Itoa(i), W: layout.Fixed(2), Box: layout.Box{Round: true, Interactive: true}}, Name: layout.IconClose, Text: "✕ ", Style: subtle}
		tabs = append(tabs, layout.Row{
			NodeBase: layout.NodeBase{ID: termTabPrefix + strconv.Itoa(i), PadLeft: 1, Gap: 1, Box: layout.Box{Selected: i == t.cur, Round: true, Interactive: true}},
			Align:    layout.AlignCenter,
			Children: []layout.Node{layout.Label{Text: name, Style: st, Truncate: true}, close},
		})
	}
	plus := layout.Icon{NodeBase: layout.NodeBase{ID: idTermNew, W: layout.Fixed(2), Box: layout.Box{Round: true, Interactive: true}}, Name: layout.IconPlus, Text: "+ ", Style: subtle}
	return append(tabs, plus)
}
