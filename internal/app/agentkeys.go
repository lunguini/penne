package app

import (
	"slices"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"

	"github.com/lunguini/penne/internal/agent"
)

// listedSessions is shownSessions in the order of the pane's rows: this
// workspace's, then those under Elsewhere.
func (s *State) listedSessions() (here, elsewhere []*agent.Session) {
	for _, sess := range s.shownSessions() {
		if sess.Root == "" {
			elsewhere = append(elsewhere, sess)
		} else {
			here = append(here, sess)
		}
	}
	return here, elsewhere
}

// pickedSession is the session whose row the Agents pane marks: the one
// Files follows, else the shown terminal's (nil: neither).
func (s *State) pickedSession() *agent.Session {
	if sess := s.selectedSession(); sess != nil {
		return sess
	}
	if s.terms.open {
		return s.currentSession()
	}
	return nil
}

// agentsPage is how many sessions Page Up and Page Down go by: about a pane's.
const agentsPage = 5

// agentsKey is the Agents pane's own keys: the arrows, Home and End select a
// session, Enter does what a press on its row does.
func (s *State) agentsKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	if s.focused() != PaneSessions || k.Mod != 0 {
		return false
	}
	here, elsewhere := s.listedSessions()
	rows := slices.Concat(here, elsewhere)
	if len(rows) == 0 {
		return false
	}
	at := slices.Index(rows, s.pickedSession())
	if k.Key == flatte.KeyEnter {
		if at >= 0 {
			s.selectAgent(rows[at].ID)
			s.showSession(rows[at], fx)
		}
		return true
	}
	var list flatui.List // the selection is the session itself: rows come and go
	list.SetCount(len(rows))
	list.SetHeight(agentsPage)
	list.Select(max(at, 0))
	if !list.Handle(idAgentsView, k) {
		return false
	}
	if at < 0 && k.Key == flatte.KeyDown {
		at = 0 // nothing was picked: the first
	} else {
		at = list.Cursor()
	}
	s.selectAgent(rows[at].ID)
	if top, bottom, ok := s.spanIn(idAgentsContent, agentPrefix+rows[at].ID); ok {
		view, _ := s.glideLines(idAgentsView, idAgentsContent)
		s.agents.scroll.at = s.clampGlide(revealSpan(s.agents.scroll.at, top, bottom, view, s.line <= 0), idAgentsView, idAgentsContent)
	}
	return true
}

// sessionToReview is the session Review Session opens, and the working tree
// of its to open: the focused terminal's, else the one picked in Agents,
// else the last to be ready with changes. nil: why says what is missing.
func (s *State) sessionToReview() (sess *agent.Session, top, why string) {
	if s.focused() == PaneTerminal {
		sess = s.currentSession()
	}
	if sess == nil {
		sess = s.selectedSession()
	}
	if sess == nil && s.focused() == PaneSessions {
		sess = s.pickedSession()
	}
	if sess != nil {
		if top = s.reviewTop(sess); top == "" {
			return nil, "", quoteTitle(sess) + " has changed no files"
		}
		return sess, top, ""
	}
	for _, c := range s.shownSessions() {
		if c.State != agent.Idle || sess != nil && !c.Changed.After(sess.Changed) {
			continue
		}
		if t := s.reviewTop(c); t != "" {
			sess, top = c, t
		}
	}
	if sess == nil {
		return nil, "", "No agent session is ready with changes to review"
	}
	return sess, top, ""
}

// reviewTop is the working tree of sess's whose changes to review first: one
// with files the session changed, else one that offers a review ("": none).
func (s *State) reviewTop(sess *agent.Session) string {
	first := ""
	for i, p := range s.sessionPlaces(sess) {
		if s.reviewTip(sess, i, p) == "" {
			continue
		}
		if p.Files > 0 {
			return p.Top
		}
		if first == "" {
			first = p.Top
		}
	}
	return first
}

// reviewPicked is Review Session.
func (s *State) reviewPicked(fx flatte.Effects[State]) {
	sess, top, why := s.sessionToReview()
	if sess == nil {
		s.notice = why
		return
	}
	s.openSessionChanges(sess.ID, top, fx)
}
