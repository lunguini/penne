package app

import (
	"strconv"
	"strings"
	"time"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/restore"
)

// A session's review goes in rounds: the user sends comments, or asks for
// something else, and the agent answers with more changes. A round begins as
// a look at every file of the page at once, opened or not (fileLook), so
// what is new since then is told as what is new since a look is
// (reviewnew.go), a file the page did not have being new whole. The page
// puts the files with something new first. While the agent works its order
// stays: files are only added to it.

// roundMarks is the most changes a round is kept of; past them the review
// goes on without.
const roundMarks = 10000

// inRound reports a session's review in a later round.
func (s *State) inRound(review string) bool {
	_, ok := s.agents.rounds[review]
	return ok
}

// roundSince says since when a change is new in review.
func (s *State) roundSince(review string) string {
	switch r, ok := s.agents.rounds[review]; {
	case !ok:
		return "since you last looked"
	case r.Sent:
		return "since your comments"
	}
	return "since your last request"
}

// lastAsk is when the user last asked session for something (zero: never).
func (s *State) lastAsk(session string) time.Time {
	if sess := s.agents.sessions[session]; sess != nil && len(sess.Asks) > 0 {
		return sess.Asks[len(sess.Asks)-1].At
	}
	return time.Time{}
}

// followAsks begins a round when session reported a request after was, but
// for the one that is the comments just typed into its prompt.
func (s *State) followAsks(session string, was time.Time, fx flatte.Effects[State]) {
	at := s.lastAsk(session)
	if !at.After(was) {
		return
	}
	if r, ok := s.agents.rounds[session]; ok && r.Typed {
		r.Typed = false
		s.agents.rounds[session] = r
		return
	}
	s.startRound(session, restore.Round{At: at}, fx)
}

// startRound begins the round r of session's review, from the changes its
// page knows now. With the page closed they are read first; a review nobody
// began has no rounds.
func (s *State) startRound(session string, r restore.Round, fx flatte.Effects[State]) {
	if restore.IsBranchReview(session) {
		return
	}
	var pages []*changeList
	for _, cl := range s.changes {
		if cl.reviewID() == session && cl.loaded && cl.reviews != nil {
			pages = append(pages, cl)
		}
	}
	if len(pages) > 0 {
		s.beginRound(session, r, pages, false)
		return
	}
	sess := s.agents.sessions[session]
	if sess == nil || !s.reviewBegun(session) {
		return
	}
	top := s.reviewTop(sess)
	if top == "" {
		return
	}
	want := s.sessionPage(sess, top)
	cl := s.changes[want.key()]
	if cl == nil {
		cl = &want
		s.changes[cl.key()] = cl
		s.loadChanges(cl, fx)
	}
	if cl.reviewID() == session {
		cl.round = &r
	}
}

// reviewBegun reports a session whose review the user has done something in.
func (s *State) reviewBegun(session string) bool {
	if all, _ := s.commentCount(session); all > 0 || s.inRound(session) {
		return true
	}
	of := session + "\x00"
	for key := range s.agents.looks {
		if strings.HasPrefix(key, of) {
			return true
		}
	}
	for key, marks := range s.agents.accepted {
		if strings.HasPrefix(key, of) && len(marks) > 0 {
			return true
		}
	}
	return false
}

// roundRead begins the round cl was read for, if one waits for it, and
// forgets a list read for that alone, which it reports.
func (s *State) roundRead(cl *changeList, fx flatte.Effects[State]) (dropped bool) {
	r := cl.round
	if r == nil {
		return false
	}
	cl.round = nil
	if cl.reviews != nil && cl.err == nil {
		s.beginRound(cl.reviewID(), *r, []*changeList{cl}, true)
	}
	tab := changesTab(cl.key())
	if s.tabbed(tab) {
		return false
	}
	s.dropChanges(tab, fx)
	return true
}

// beginRound has everything pages list be seen, as of r. just: they were read
// for it, so after it.
func (s *State) beginRound(session string, r restore.Round, pages []*changeList, just bool) {
	looks, marks := map[string]*fileLook{}, 0
	for _, cl := range pages {
		for i, row := range cl.rows {
			key := acceptedKey(session, row.path)
			l := &fileLook{} // listed, and what it has is not known: nothing of it is called new
			if was := s.agents.looks[key]; was != nil {
				l.had = was.seen()
			}
			if now := cl.reviewOf(i); now != nil && (!just || now.stamp.ModTime <= r.At.UnixNano()) { // else the agent wrote it already
				l.see(now.keys)
			}
			for _, dv := range s.diffs { // it may know better
				if dv.review == session && dv.path == row.path && dv.rev == cl.reviewRev() && dv.computed && !just {
					l.see(dv.hunkKeys())
				}
			}
			marks += len(l.had)
			looks[key] = l
		}
	}
	s.forgetLooks(session)
	if len(looks) > 0 && marks <= roundMarks {
		if s.agents.looks == nil {
			s.agents.looks = map[string]*fileLook{}
		}
		for key, l := range looks {
			s.agents.looks[key] = l
		}
		if s.agents.rounds == nil {
			s.agents.rounds = map[string]restore.Round{}
		}
		s.agents.rounds[session] = r
	}
	for _, cl := range s.changes {
		if cl.reviewID() == session {
			cl.lead, cl.anew = nil, true // the user acted
			s.arrange(cl)
			cl.anew = false
		}
	}
}

// forgetLooks drops what was seen in session's review, and its round.
func (s *State) forgetLooks(session string) {
	of := session + "\x00"
	for key := range s.agents.looks {
		if strings.HasPrefix(key, of) {
			delete(s.agents.looks, key)
		}
	}
	for key := range s.agents.shownNew {
		if strings.HasPrefix(key, of) {
			delete(s.agents.shownNew, key)
		}
	}
	delete(s.agents.rounds, session)
}

// atWork reports a session whose turn goes on.
func (s *State) atWork(session string) bool {
	sess := s.agents.sessions[session]
	return sess != nil && (sess.State == agent.Working || sess.State.NeedsUser())
}

// arrange puts cl's rows in order: of a review in a round, the files with
// something new first, but while the agent works each where it is.
func (s *State) arrange(cl *changeList) {
	id := cl.reviewID()
	if !s.inRound(id) || cl.branch != nil {
		cl.held, cl.lead = false, nil
		cl.arrange()
		return
	}
	cl.held = s.atWork(id) && !cl.anew
	if !cl.held {
		for i, r := range cl.rows {
			if t := s.freshIn(cl, i); !r.more && t.left() > 0 {
				if cl.lead == nil {
					cl.lead = map[string]bool{}
				}
				cl.lead[r.path] = true // for the round: what is done with stays where it was done
			}
		}
	}
	cl.arrange()
}

// followWork has session's pages follow it to work, or to its rest.
func (s *State) followWork(session string) {
	if !s.inRound(session) {
		return
	}
	for _, cl := range s.changes {
		if cl.reviewID() == session && cl.held != s.atWork(session) {
			s.keepPagePlace(cl, func() { s.arrange(cl) })
		}
	}
}

// freshIn counts row i's changes that the round brought, not accepted.
func (s *State) freshIn(cl *changeList, i int) (t tally) {
	id, path := cl.reviewID(), cl.rows[i].path
	r := cl.reviewOf(i)
	if r == nil || r.uncompared() || cl.branch != nil || !s.inRound(id) {
		return t
	}
	isNew := s.newInAt(cl, i, id, path) // its row is known: not looked for again
	if isNew == nil {
		return t
	}
	acc := s.agents.accepted[acceptedKey(id, path)]
	for k, key := range r.keys {
		switch {
		case acc[key] || !isNew(key):
		case r.proven(k):
			t.mechanical++
		default:
			t.judge++
		}
	}
	return t
}

// roundLeft is what the round brought and what was left before it, for the
// page's heading, and in fewer words ("": nothing new).
func (s *State) roundLeft(cl *changeList) (says, short string) {
	fresh, all := 0, 0
	for i := range cl.rows {
		if cl.rows[i].more && !cl.moreOpen {
			continue
		}
		t, _ := s.leftIn(cl, i)
		all += t.left()
		t = s.freshIn(cl, i)
		fresh += t.left()
	}
	if fresh == 0 {
		return "", ""
	}
	n := strconv.Itoa(fresh) + " new"
	says, short = n+" "+s.roundSince(cl.reviewID()), n
	if rest := strconv.Itoa(all - fresh); rest != "0" {
		says, short = says+", "+rest+" left from before", short+", "+rest+" left"
	}
	return says, short
}
