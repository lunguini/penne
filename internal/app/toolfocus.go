package app

import (
	"github.com/lunguini/flatte"
)

// Where the keyboard goes between the tool windows, the files and the
// terminals: a tool's command calls it and sends it away again
// (summonTool), and Escape in a window's tool returns to the editor.

// inWindow reports a window's surface, not a terminal's: lines have a
// height there.
func (s *State) inWindow() bool { return s.line > 0 }

// focusSpot is where the keyboard is: the area, and the workspace pane
// (its view) for one of a file or a terminal.
type focusSpot struct {
	pane Pane
	view int
}

func (s *State) focusSpot() focusSpot {
	at := focusSpot{pane: s.focused()}
	if (at.pane == PaneEditor || at.pane == PaneTerminal) && s.pane >= 0 && s.pane < len(s.panes) {
		at.view = s.panes[s.pane].viewID
	}
	return at
}

// noteFocus keeps where the keyboard came to each area from, however it
// moved: a tool sent away returns it there. It runs after every event.
func (s *State) noteFocus() {
	at := s.focusSpot()
	if at.pane != s.focusAt.pane {
		if s.cameFrom == nil {
			s.cameFrom = map[Pane]focusSpot{}
		}
		s.cameFrom[at.pane] = s.focusAt
	}
	s.focusAt = at
}

// summonTool is a tool's command: hidden, it shows with the keyboard in
// it; showing without the keyboard, it takes it; with it, it hides and the
// keyboard goes back to where it was. The side bars' buttons only show and
// hide (toggleTool).
func (s *State) summonTool(id string, fx flatte.Effects[State]) {
	t, ok := s.toolFor(id)
	if !ok {
		return
	}
	if !t.isOpen(s) {
		t.toggle(s, fx)
		s.focusTool(t, fx)
		return
	}
	if s.focused() != t.pane && (t.pane != PaneTerminal || !s.terminalFocused()) {
		s.focusTool(t, fx)
		return
	}
	back, known := s.cameFrom[t.pane]
	t.toggle(s, fx)
	s.returnFocus(back, known)
}

// focusTool gives t, which is open, the keyboard.
func (s *State) focusTool(t tool, fx flatte.Effects[State]) {
	switch {
	case s.focused() == t.pane: // opening it did
	case t.focus != nil:
		t.focus(s, fx)
	case s.visible(t.pane):
		s.focus.Select(int(t.pane))
	default:
		s.notice = "The window is too narrow to show " + t.label
	}
}

// focusTerminal gives the keyboard to the terminal shown last, starting
// one when there is none.
func (s *State) focusTerminal(fx flatte.Effects[State]) {
	s.terms.open = true
	if tm := s.terms.current(); tm != nil && !s.terminalHidden(tm) {
		s.showTerminal(tm)
		return
	}
	if p := s.firstTerminalPane(); p >= 0 {
		s.showTerminal(s.terminalAtPane(p))
		return
	}
	s.newTerminal(fx)
}

// returnFocus gives the keyboard back to spot when that still shows, else
// to the editor.
func (s *State) returnFocus(spot focusSpot, known bool) {
	switch {
	case !known:
	case spot.pane == PaneEditor || spot.pane == PaneTerminal:
		for i := range s.panes {
			if s.panes[i].viewID == spot.view && !s.tabHidden(s.panes[i].shownTab()) {
				s.goToPane(i)
				return
			}
		}
	case s.visible(spot.pane):
		s.focus.Select(int(spot.pane))
		return
	}
	s.focusEditor()
}

// goToPane makes workspace pane i the active one, with the keyboard.
func (s *State) goToPane(i int) {
	s.activatePane(i)
	s.activateShownTab(i)
}

// focusEditor gives the keyboard to the files: the pane last used that
// shows one, else a terminal in view.
func (s *State) focusEditor() {
	i := s.filesPane()
	if i < 0 && s.terms.open {
		i = s.pane
	}
	if i < 0 {
		s.focus.Select(int(PaneEditor))
		return
	}
	s.goToPane(i)
}

// filesPane is the pane last used of those showing a file, a page or
// nothing (-1: every pane shows a terminal).
func (s *State) filesPane() int {
	found := -1
	for i := range s.panes {
		if s.panes[i].terminal() == nil && (found < 0 || s.panes[i].viewID == s.lastEditorView) {
			found = i
		}
	}
	return found
}

// leaveTerminalPane makes room for path when the active pane shows a
// terminal, which stays in view: the pane that has the file open becomes
// active, else the one last used that shows files, else a new one over the
// terminal. A pane holding both kinds counts as what it shows, but a file
// already among its tabs shows there.
func (s *State) leaveTerminalPane(path string) {
	if s.pane < 0 || s.pane >= len(s.panes) || s.activePane().terminal() == nil {
		return
	}
	to := s.filesPane()
	if to < 0 || s.paneTabIndex(to, path) < 0 {
		has := -1
		for i := range s.panes {
			if s.paneTabIndex(i, path) >= 0 && (has < 0 || s.panes[has].terminal() != nil) {
				has = i
			}
		}
		if has >= 0 {
			to = has
		}
	}
	switch {
	case to >= 0:
		s.activatePane(to)
	case len(s.panes) < maxPanes+maxTermPanes && s.filePaneCount() < maxPanes:
		s.addPane(s.pane, paneState{shown: -1}, true, true)
	}
}

// paneTabIndex is path's tab in pane p, or -1.
func (s *State) paneTabIndex(p int, path string) int {
	for i, t := range s.panes[p].tabs {
		if t.terminal == nil && t.path == path {
			return i
		}
	}
	return -1
}
