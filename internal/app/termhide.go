package app

import (
	"slices"
	"strconv"

	"github.com/lunguini/penne/internal/agent"
)

// A hidden terminal is one in terms.list that no pane has a tab for: its
// shell runs on (and is saved and attached again on relaunch like any
// other), it is out of the tabs, and showing it gives it a tab again. Agent
// terminals use it to stay out of the way until their session is clicked.

// terminalHidden reports a terminal with no tab.
func (s *State) terminalHidden(tm *terminal) bool { return s.terminalPane(tm) < 0 }

// untab removes tm's tab from its pane; a pane left with no tabs goes (the
// last pane stays, empty). It returns the pane the tab was in (-1: none)
// and whether that was the active pane.
func (s *State) untab(tm *terminal) (int, bool) {
	p := s.terminalPane(tm)
	wasActive := p == s.pane
	if p < 0 {
		return p, false
	}
	pane := &s.panes[p]
	at := slices.IndexFunc(pane.tabs, func(tab paneTab) bool { return tab.terminal == tm })
	pane.tabs = slices.Delete(pane.tabs, at, at+1)
	if pane.hidden == tm {
		pane.hidden = nil
	}
	switch {
	case len(pane.tabs) > 0:
		if pane.shown == at {
			pane.shown = min(at, len(pane.tabs)-1)
		} else if pane.shown > at {
			pane.shown--
		}
	case len(s.panes) > 1:
		order := s.splits.leaves()
		pos := slices.Index(order, p)
		next := order[max(pos-1, 0)]
		if next == p && len(order) > 1 {
			next = order[1]
		}
		s.removePane(p)
		if next > p {
			next--
		}
		if wasActive {
			s.pane = next
		}
	default:
		pane.shown = -1
	}
	return p, wasActive
}

// activateAfterUntab focuses what the active pane shows now that a
// terminal's tab left it.
func (s *State) activateAfterUntab() {
	if s.pane < 0 || s.pane >= len(s.panes) {
		return
	}
	if active := s.panes[s.pane].terminal(); active != nil {
		s.showTerminal(active)
		return
	}
	s.lastEditorView = s.panes[s.pane].viewID
	s.lastEditorPath = s.panes[s.pane].shownPath()
	s.focus.Select(int(PaneEditor))
}

// hideTab hides tm, its shell running on: the pane shows its next tab, or
// goes with its last, and the panel closes when no terminal is left in view.
func (s *State) hideTab(tm *terminal) {
	if tm == nil || s.terminalHidden(tm) {
		return
	}
	p, wasActive := s.untab(tm)
	if t := &s.terms; t.pointed == tm { // nothing to point at
		t.pointing.Cancel()
		t.pointed, t.pointing = nil, nil
	}
	if s.terms.current() == tm { // keys and menus go to a terminal in view
		next := s.terminalAtPane(p)
		if next == nil || s.terminalHidden(next) {
			next = s.firstShownTerminal()
		}
		if next != nil {
			s.terms.cur = slices.Index(s.terms.list, next)
		}
	}
	if s.firstShownTerminal() == nil {
		if wasActive {
			s.activateAfterUntab()
		}
		s.hideTerminal()
		return
	}
	if wasActive {
		s.activateAfterUntab()
	}
}

// firstShownTerminal is the first terminal with a tab (nil: none).
func (s *State) firstShownTerminal() *terminal {
	for _, tm := range s.terms.list {
		if !s.terminalHidden(tm) {
			return tm
		}
	}
	return nil
}

// placeTerminal gives hidden tm a tab in the terminal panes (a new pane
// when there is none), shown there when show says. It reports false when
// no pane can take it (the panes are full).
func (s *State) placeTerminal(tm *terminal, show bool) bool {
	if !s.terminalHidden(tm) {
		return true
	}
	p := s.ensureTerminalLeaf()
	if p < 0 {
		return false
	}
	s.panes[p].tabs = append(s.panes[p].tabs, paneTab{terminal: tm})
	if show || s.panes[p].shown < 0 {
		s.panes[p].shown = len(s.panes[p].tabs) - 1
	}
	return true
}

// hiddenTerminals is how many terminals are hidden.
func (s *State) hiddenTerminals() int {
	n := 0
	for _, tm := range s.terms.list {
		if s.terminalHidden(tm) {
			n++
		}
	}
	return n
}

// showHiddenTerminals gives every hidden terminal its tab back (Terminal ▸
// Show Hidden Terminals), and shows the first.
func (s *State) showHiddenTerminals() {
	var first *terminal
	for _, tm := range s.terms.list {
		if s.terminalHidden(tm) && s.placeTerminal(tm, first == nil) && first == nil {
			first = tm
		}
	}
	if first != nil {
		s.terms.open = true
		s.showTerminal(first)
	}
}

// returnTerminal gives terminal id its tab back, in the background, when
// it is hidden and runs no live session: a hidden terminal is an agent's,
// and once the agent is over nothing else would bring it back.
func (s *State) returnTerminal(id string) {
	for _, tm := range s.terms.list {
		if strconv.Itoa(tm.id) == id && s.terminalHidden(tm) && s.sessionIn(tm) == nil {
			s.placeTerminal(tm, false)
		}
	}
}

// returnEnded returns the terminals of the sessions that ended since live
// (live sessions' terminals, by session ID) was taken.
func (s *State) returnEnded(live map[string]string) {
	for id, term := range live {
		if sess := s.agents.sessions[id]; sess == nil || sess.State == agent.Done {
			s.returnTerminal(term)
		}
	}
}

// liveTerminals is each live session's terminal, by session ID.
func (s *State) liveTerminals() map[string]string {
	live := map[string]string{}
	for id, sess := range s.agents.sessions {
		if sess.State != agent.Done && sess.Terminal != "" {
			live[id] = sess.Terminal
		}
	}
	return live
}

// followAgentTerminals hides, when Settings ▸ Agents ▸ Agent terminals on
// demand is on, each agent's terminal that is in view but not in front:
// another tab of its pane shows. Clicking the session brings it back.
func (s *State) followAgentTerminals() {
	if !s.settings.cfg.Agents.TerminalsOnDemand || !s.terms.open {
		return
	}
	var behind []*terminal
	for i := range s.panes {
		p := &s.panes[i]
		for j, tab := range p.tabs {
			if tab.terminal != nil && j != p.shown && s.sessionIn(tab.terminal) != nil {
				behind = append(behind, tab.terminal)
			}
		}
	}
	for _, tm := range behind {
		s.hideTab(tm)
	}
}
