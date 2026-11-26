package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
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
		toolButton(idToggleFiles, layout.IconSidebarLeft, s.filesTitle(), !s.hideTree, g),
		toolButton(idToggleTerm, layout.IconPanelBottom, "Terminal", s.terms.open, g),
	}
	if s.wide { // the agents pane only fits a wide frame
		kids = append(kids, toolButton(idToggleAgents, layout.IconSidebarRight, "Agents", !s.hideSessions, g))
	}
	return layout.Row{NodeBase: layout.NodeBase{Gap: 1}, Align: layout.AlignCenter, Children: kids}
}

// goToFileButton is the centered "Go to file" field look-alike that opens
// quick open, on the glass surface like the side bars' buttons (the title
// bar is translucent).
func (s *State) goToFileButton(g bool) layout.Node {
	box := layout.Box{Fill: layout.FillGlass, Round: true, Interactive: true, Border: layout.BorderRounded}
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
	case target == idBranchButton:
		s.openBranches(fx)
	case target == idToggleFiles:
		s.menu(mToggleFiles, fx)
	case target == idToggleTerm:
		s.menu(mToggleTerm, fx)
	case target == idToggleAgents:
		s.menu(mToggleAgents, fx)
	case target == idAddFolder:
		s.menu(mAddFolder, fx)
	case target == idTermNew:
		s.menu(mNewTerm, fx)
	case target == idTermSplit:
		s.splitTerminal(s.terms.current(), dropRight, fx)
	case target == idTermHide:
		s.hideTerminal()
	case strings.HasPrefix(target, termXPrefix):
		if i, err := strconv.Atoi(strings.TrimPrefix(target, termXPrefix)); err == nil {
			s.pointerCloseTerm(i, func() { s.requestCloseTerminal(i, fx) })
		}
	case strings.HasPrefix(target, termTabPrefix):
		if i, err := strconv.Atoi(strings.TrimPrefix(target, termTabPrefix)); err == nil && i < len(s.terms.list) {
			s.terms.show(s.terms.list[i])
			s.focus.Select(int(PaneTerminal))
		}
	default:
		return false
	}
	return true
}

// idTermTabs is a terminal pane's tab strip.
const idTermTabs = "term.tabs"

// termTabID is tm's tab.
func (s *State) termTabID(tm *terminal) string {
	return termTabPrefix + strconv.Itoa(slices.Index(s.terms.list, tm))
}

// termTabs is terminal pane p's tab strip (kit.Tabs): each terminal a tab
// with its number (click to show it, its close action to close it), then +
// for a new one.
func (s *State) termTabs(p int, active, g bool) layout.Node {
	t := &s.terms
	strip := kit.Tabs{ID: tid(p, idTermTabs), Active: -1, Scroll: true, Unfocused: !active, Ground: paneBox.Fill, Plain: g}
	if p < len(t.panes) {
		strip.Offset = t.panes[p].scroll.off
	}
	var hold *tabHold
	if p < len(t.panes) && t.panes[p].scroll.hold.of(len(t.in(p))) {
		hold = t.panes[p].scroll.hold
		strip.Held = hold.cols
	}
	for k, i := range t.in(p) {
		tm := t.list[i]
		if tm == t.shownIn(p) {
			strip.Active = len(strip.Tabs)
		}
		tab := kit.Tab{ID: s.termTabID(tm), Label: s.termTabName(tm), Leading: []layout.Node{s.termNumber(tm)}, Close: termXPrefix + strconv.Itoa(i)}
		if hold != nil {
			tab.W = s.tabW(hold.widths[k])
		}
		strip.Tabs = append(strip.Tabs, tab)
	}
	strip.Fill = s.termTabsCrowded(p)
	strip.Trailing = []layout.Node{kit.Action{ID: tid(p, idTermNew), Icon: layout.IconPlus, Glyph: "+", Tooltip: "New terminal"}.Layout()}
	row := strip.Layout().(layout.Row)
	if t.pointed != nil && t.pointed == t.shownIn(p) {
		row.Box.Fill = layout.FillInfoTint
	}
	return row
}

func (s *State) termTabName(tm *terminal) string {
	if tm.exited && tm.err == nil {
		return s.termName(tm) + " (exited)"
	}
	return s.termName(tm)
}

// termTabsCrowded reports more tabs in terminal pane p than fit at their
// names' width (as they were drawn, while held).
func (s *State) termTabsCrowded(p int) bool {
	t := &s.terms
	in := t.in(p)
	if p < len(t.panes) {
		if h := t.panes[p].scroll.hold; h.of(len(in)) {
			return h.crowded
		}
	}
	need := 0
	for _, i := range in {
		need += len([]rune(s.termTabName(t.list[i]))) + termTabOverhead
	}
	w := s.rects[tid(p, idTermTabs)+".view"].W
	return w > 0 && need > w
}

// termTabOverhead is a terminal tab's cells besides its name: its number,
// padding and gaps, and its close action.
const termTabOverhead = 11

// termNumber is the chip that ties a terminal's tab to the agent running in
// it: its place among the tabs, in color for the one shown, strongest right
// after an agent was clicked.
func (s *State) termNumber(tm *terminal) layout.Node {
	t := &s.terms
	tone := kit.ToneNeutral
	if t.open && tm == t.current() {
		tone = kit.ToneInfo
	}
	chip := kit.Badge{Text: strconv.Itoa(slices.Index(t.list, tm) + 1), Tone: tone}.Layout().(layout.Label)
	if tm == t.pointed {
		chip.Box.Fill, chip.Style.Color = layout.FillAccent, layout.ColorOnAccent
	}
	return chip
}
