package app

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/agent"
)

// The panel that goes through the agents waiting for the user, one at a
// time, longest waiting first (Next Waiting Agent, from anywhere): what
// each asks, in full, and the answer to a permission where the agent takes
// one from Penne (agent/hold.go).
//
// An answer needs the user to have seen the request and meant this one: the
// panel opens only on the user's command, answers only the request it
// shows, takes no answer in a request's first moment on screen (a click or
// key on its way to something else), and has no default button and no key
// that answers: the keyboard goes to a button first.
const (
	idWaiting         = "waiting"
	idWaitingAnchor   = "waiting.anchor"
	idWaitingView     = "waiting.view"
	idWaitingContent  = "waiting.content"
	idWaitingReason   = "waiting.reason"
	idWaitingAllow    = "waiting.allow"
	idWaitingDeny     = "waiting.deny"
	idWaitingTerminal = "waiting.terminal"
	idWaitingPrev     = "waiting.prev"
	idWaitingNext     = "waiting.next"
	agentAskPrefix    = "agent.ask:" // a session's "Asks: …" line, which opens the panel on it

	waitingColumns = 84
	waitingPoints  = 720
	waitingRows    = 16                     // the most lines of a request shown at once
	armAfter       = 700 * time.Millisecond // how long a request shows before it takes an answer
	maxSays        = 200                    // longer words of the agent's go with the rest, which scrolls
)

// waitingPanel is the panel's state. Which request it shows is held by
// identity: another of the same session never takes its place unnoticed.
type waitingPanel struct {
	open   bool
	win    *State // the window whose session it is
	sess   *agent.Session
	req    *agent.Request // nil: what the session waits for is not known, or is no permission
	rows   []waitingRow
	cols   int // what rows are wrapped to
	armed  bool
	arm    pause
	focus  string // the control with the keyboard ("": none)
	reason flatui.TextField
	scroll glide
}

// waitingRow is a row of a request: a line of it, or the rest of one too
// long for the row above.
type waitingRow struct {
	agent.RequestLine
	rest bool
}

// waitingOn is one thing the user is waited on for.
type waitingOn struct {
	win  *State
	sess *agent.Session
	req  *agent.Request
}

func (w waitingOn) since() time.Time {
	if w.req != nil {
		return w.req.At
	}
	return w.sess.Changed
}

// waitingOnUser is all agents wait on the user for, in every window,
// longest waiting first: each permission asked, else the session.
func (s *State) waitingOnUser() []waitingOn {
	var out []waitingOn
	add := func(w *State) {
		for _, sess := range w.agents.sessions.Ordered() {
			switch {
			case !sess.State.NeedsUser():
			case len(sess.Requests) == 0:
				out = append(out, waitingOn{w, sess, nil})
			default:
				for _, r := range sess.Requests {
					out = append(out, waitingOn{w, sess, r})
				}
			}
		}
	}
	add(s)
	for _, w := range s.shared().each() {
		if w.s != s {
			add(w.s)
		}
	}
	slices.SortStableFunc(out, func(a, b waitingOn) int { return a.since().Compare(b.since()) })
	return out
}

// waitingBadge is the Agents button's count of them.
func (s *State) waitingBadge() (string, layout.TextColor) {
	if n := len(s.waitingOnUser()); n > 0 {
		return strconv.Itoa(n), layout.ColorWarning
	}
	return "", 0
}

// nextWaiting opens the panel on who waits longest, or steps it on by d.
func (s *State) nextWaiting(d int, fx flatte.Effects[State]) {
	all := s.waitingOnUser()
	if len(all) == 0 {
		s.closeWaiting()
		s.notice = "No agent is waiting for you"
		return
	}
	i := 0
	if at := s.waitingIndex(all); at >= 0 {
		i = (at + d + len(all)) % len(all)
	}
	s.showWaiting(all[i], fx)
}

// waitingIndex is the shown entry's place in all (-1: the panel is closed,
// or what it shows waits no more).
func (s *State) waitingIndex(all []waitingOn) int {
	p := &s.waiting
	return slices.IndexFunc(all, func(w waitingOn) bool { return p.open && w.sess == p.sess && w.req == p.req })
}

// askOf opens the panel on session id's request (its "Asks" line).
func (s *State) askOf(id string, fx flatte.Effects[State]) {
	for _, w := range s.waitingOnUser() {
		if w.win == s && w.sess.ID == id {
			s.showWaiting(w, fx)
			return
		}
	}
}

func (s *State) showWaiting(w waitingOn, fx flatte.Effects[State]) {
	p := &s.waiting
	if p.open && p.sess == w.sess && p.req == w.req {
		return // the only one: it stays as it is, with the reason being typed
	}
	if !p.open {
		s.closeOverlay()
	}
	s.stepAway()
	*p = waitingPanel{open: true, win: w.win, sess: w.sess, req: w.req}
	p.reason.Value = s.shared().denyReasons[w.req]
	p.reason.Cursor = len(p.reason.Value)
	s.wrapWaiting()
	p.arm.start(fx, "agents.arm", armAfter, "", func(s *State) { s.waiting.armed = true })
}

func (s *State) closeWaiting() {
	s.stepAway()
	s.waiting = waitingPanel{}
}

// stepAway ends the shown request's time on screen. The reason typed for
// denying it is kept until it is answered, for any window's panel.
func (s *State) stepAway() {
	p, h := &s.waiting, s.shared()
	p.arm.stop()
	s.cancelFieldPaste(&p.reason)
	if p.reason.Value != "" || h.denyReasons[p.req] != "" {
		if h.denyReasons == nil {
			h.denyReasons = map[*agent.Request]string{}
		}
		h.denyReasons[p.req] = p.reason.Value
	}
	maps.DeleteFunc(h.denyReasons, func(r *agent.Request, reason string) bool { return reason == "" || !r.Answerable() })
}

// followWaiting shows a permission the session on show has come to ask.
// One already on show stays, even once it is over: nothing else slips in
// under the pointer.
func (s *State) followWaiting(fx flatte.Effects[State]) {
	if p := &s.waiting; p.open && p.req == nil && len(p.sess.Requests) > 0 {
		s.showWaiting(waitingOn{p.win, p.sess, p.sess.Requests[0]}, fx)
	}
}

// waitingChanged has every window's panel follow this window's sessions.
func (s *State) waitingChanged() {
	for _, w := range s.shared().each() {
		w.s.followWaiting(w.fx)
	}
}

// waitingTextCols is how many columns a request's lines are wrapped to: the
// panel's, less its insets, a line's mark and the scroll bar, which are wider
// in a window.
func waitingTextCols(frameW int, g bool) int {
	insets := 8
	if g {
		insets = 13
	}
	return max(min(waitingColumns, frameW-8)-insets, 12)
}

// wrapWaiting wraps the request's lines to the frame: none is cut, however
// long.
func (s *State) wrapWaiting() {
	p := &s.waiting
	cols := waitingTextCols(s.frameW, s.line > 0)
	if !p.open || p.req == nil || p.cols == cols {
		return
	}
	p.cols, p.rows = cols, nil
	add := func(mark rune, text string) {
		for i, part := range wrapWhole(text, cols) {
			p.rows = append(p.rows, waitingRow{agent.RequestLine{Mark: mark, Text: part}, i > 0})
		}
	}
	for _, l := range p.req.Lines {
		add(l.Mark, l.Text)
	}
	fields := p.req.Fields
	if len([]rune(p.req.Says)) > maxSays {
		fields = append(slices.Clone(fields), agent.RequestField{Name: "The agent says", Value: p.req.Says})
	}
	for i, f := range fields {
		if i == 0 && len(p.rows) > 0 {
			add(0, "")
		}
		if strings.Contains(f.Value, "\n") {
			add(0, f.Name+":")
			for _, l := range strings.Split(f.Value, "\n") {
				add(0, "  "+l)
			}
			continue
		}
		add(0, f.Name+": "+f.Value)
	}
}

// wrapWhole is text in rows of at most cols columns, broken after a space
// where there is one near the end: put together again they are text.
func wrapWhole(text string, cols int) []string {
	var out []string
	for ansi.StringWidth(text) > cols {
		row, _, _ := strings.Cut(ansi.Hardwrap(text, cols, true), "\n")
		if i := strings.LastIndexByte(row, ' '); i > len(row)/2 {
			row = row[:i+1]
		}
		if row == "" || !strings.HasPrefix(text, row) {
			break // nothing fits: the row is cut by the panel's edge, not lost here
		}
		out, text = append(out, row), text[len(row):]
	}
	return append(out, text)
}

// waitingAnswer gives the shown request the user's answer, and goes on to
// the next one waiting.
func (s *State) waitingAnswer(allow bool, fx flatte.Effects[State]) {
	p := &s.waiting
	if !p.armed || !p.req.Answerable() {
		return
	}
	d := agent.Decision{Allow: allow}
	said := "Allowed once"
	if !allow {
		d.Reason, said = p.reason.Value, "Denied"
	}
	if !p.sess.Decide(p.req, d, s.agents.clock) {
		s.notice = "Not sent: the agent no longer waits for this answer"
		return
	}
	title := quoteTitle(p.sess)
	if all := s.waitingOnUser(); len(all) > 0 {
		s.showWaiting(all[0], fx)
	} else {
		s.closeWaiting()
	}
	s.notice = said + ": " + title
}

// waitingTerminal goes to the terminal of the session on show.
func (s *State) waitingTerminal(fx flatte.Effects[State]) {
	p := s.waiting
	if !s.canGoTo(p.win) {
		return
	}
	s.closeWaiting()
	if p.win != s { // in its own workspace, which comes forward
		w := s.shell.windowOf(p.win)
		s, fx = w.s, w.fx
		s.comeForward()
	}
	s.showSession(p.sess, fx)
}

// canGoTo reports whether the workspace win can be shown from here: it is
// this one, or a tab or window of the same Penne.
func (s *State) canGoTo(win *State) bool {
	return win == s || s.shell != nil && s.shell.windowOf(win) != nil
}

// waitingStops are the controls Tab goes through.
func (s *State) waitingStops() []string {
	var out []string
	if s.waiting.req.Answerable() {
		out = append(out, idWaitingAllow, idWaitingDeny, idWaitingReason)
	}
	if s.canGoTo(s.waiting.win) {
		out = append(out, idWaitingTerminal)
	}
	return out
}

func (s *State) waitingPress(id string, fx flatte.Effects[State]) {
	switch id {
	case idWaitingAllow, idWaitingDeny:
		s.waitingAnswer(id == idWaitingAllow, fx)
	case idWaitingTerminal:
		if s.waiting.armed {
			s.waitingTerminal(fx)
		}
	case idWaitingPrev:
		s.nextWaiting(-1, fx)
	case idWaitingNext:
		s.nextWaiting(1, fx)
	}
}

func (s *State) waitingKey(k flatte.KeyEvent, fx flatte.Effects[State]) {
	p := &s.waiting
	stops := s.waitingStops()
	if !slices.Contains(stops, p.focus) {
		p.focus = "" // its control is gone: the key was not meant for what took its place
	}
	typing := p.focus == idWaitingReason
	view, content := s.glideLines(idWaitingView, idWaitingContent)
	scroll := func(by float64) {
		p.scroll.at = s.clampGlide(p.scroll.at+by, idWaitingView, idWaitingContent)
	}
	switch {
	case s.is(k, mNextWaiting):
		s.nextWaiting(1, fx)
	case k.Key == flatte.KeyEscape && k.Mod == 0:
		s.closeWaiting()
	case k.Key == flatte.KeyTab && len(stops) > 0 && (k.Mod == 0 || k.Mod == flatte.ModShift):
		p.focus = nextStop(stops, p.focus, k.Mod == flatte.ModShift)
	case typing && k.Key == flatte.KeyEnter:
		p.focus = idWaitingDeny // the reason is for that; Enter there sends it
	case typing:
		s.inputEvent(k, fx)
	case k.Mod != 0:
	case k.Key == flatte.KeyEnter, k.Key == flatte.KeyCharacter && k.Rune == ' ':
		s.waitingPress(p.focus, fx)
	case k.Key == flatte.KeyLeft:
		s.nextWaiting(-1, fx)
	case k.Key == flatte.KeyRight:
		s.nextWaiting(1, fx)
	case k.Key == flatte.KeyUp:
		scroll(-1)
	case k.Key == flatte.KeyDown:
		scroll(1)
	case k.Key == flatte.KeyPageUp:
		scroll(1 - view)
	case k.Key == flatte.KeyPageDown:
		scroll(view - 1)
	case k.Key == flatte.KeyHome:
		scroll(-content)
	case k.Key == flatte.KeyEnd:
		scroll(content)
	}
}

func (s *State) waitingMouse(m flatte.MouseEvent, fx flatte.Effects[State]) {
	p := &s.waiting
	switch {
	case isWheel(m.Button):
		s.glideList(&p.scroll, m, idWaitingView, idWaitingContent, idWaitingContent, idWaiting)
	case m.Target == idWaitingReason:
		if m.Action == flatte.MousePress {
			p.focus = idWaitingReason
		}
		s.inputEvent(m, fx)
	case m.Button != flatte.MouseLeft || m.Action != flatte.MousePress:
	case strings.HasPrefix(m.Target, idWaiting):
		s.waitingPress(m.Target, fx)
	default:
		s.closeWaiting()
	}
}

// waitingView draws the panel.
func (s *State) waitingView(frameW int, g bool) layout.Node {
	p := &s.waiting
	sess, r := p.sess, p.req
	all := s.waitingOnUser()
	at := s.waitingIndex(all)
	header := []layout.Node{
		agentIcon(sess.Agent),
		layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: sessionTitle(sess), Style: strong, Truncate: true},
	}
	if len(all) > 1 || at < 0 && len(all) > 0 {
		count := strconv.Itoa(len(all)) + " waiting"
		if at >= 0 {
			count = fmt.Sprintf("%d of %d", at+1, len(all))
		}
		header = append(header,
			layout.Label{Text: count, Style: subtle},
			kit.Action{ID: idWaitingPrev, Icon: layout.IconChevronLeft, Glyph: "‹", Tooltip: "Previous"}.Layout(),
			kit.Action{ID: idWaitingNext, Icon: layout.IconChevronRight, Glyph: "›", Tooltip: s.tip("Next", mNextWaiting)}.Layout())
	}

	about := []string{sess.State.String()}
	cwd := sess.Cwd
	if r != nil {
		about, cwd = []string{r.Tool}, r.Cwd
		if r.Subagent != "" {
			who := "a subagent"
			if i := slices.IndexFunc(sess.Subagents, func(a agent.Subagent) bool { return a.ID == r.Subagent }); i >= 0 && sess.Subagents[i].Type != "" {
				who = "its subagent " + agent.Reveal(sess.Subagents[i].Type)
			}
			about = append(about, "from "+who)
		}
	}
	if cwd != "" {
		about = append(about, "in "+s.tildePath(cwd))
	}
	if p.win != s {
		about = append(about, "window "+filepath.Base(p.win.rootAbs()))
	}
	if t := ago(s.agents.clock.Sub(waitingOn{p.win, sess, r}.since())); t != "" {
		about = append(about, t)
	}
	wrapped := func(text string, st layout.TextStyle) layout.Node {
		return layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: text, Style: st, Wrap: true}
	}
	kids := []layout.Node{wrapped(strings.Join(about, " · "), subtle)}
	if r != nil {
		if r.Subject != "" {
			kids = append(kids, wrapped(s.tildePath(r.Subject), layout.TextStyle{Role: layout.TextCode}))
		}
		if r.Note != "" {
			kids = append(kids, wrapped(r.Note, subtle))
		}
		if r.Says != "" && len([]rune(r.Says)) <= maxSays {
			kids = append(kids, wrapped("The agent says: “"+r.Says+"”", subtle))
		}
		if len(p.rows) > 0 {
			kids = append(kids, s.waitingRequest()...)
		}
	}

	var buttons []layout.Node
	button := func(id, label string, plain bool) {
		buttons = append(buttons, layout.Button{NodeBase: layout.NodeBase{ID: id}, Label: label, Plain: plain, Focused: p.focus == id})
	}
	status := ""
	switch {
	case r.Answerable():
		in := p.reason.Layout(idWaitingReason, p.focus == idWaitingReason)
		in.W, in.Placeholder = layout.Grow(1), "Reason, told to the agent if you deny"
		kids = append(kids, in)
	case r != nil && at < 0:
		status = "No longer waiting: it was answered elsewhere, or withdrawn."
	case r != nil:
		status = "Answer this one in its terminal."
	case sess.State == agent.NeedsPermission:
		status = "Asks for a permission Penne did not see. Its terminal shows it."
	case sess.State != agent.NeedsInput:
		status = "No longer waiting."
	}
	if status != "" {
		kids = append(kids, wrapped(status, layout.TextStyle{Color: layout.ColorWarning}))
	}
	if s.canGoTo(p.win) {
		button(idWaitingTerminal, "Open Terminal", true)
	}
	buttons = append(buttons, layout.NewSpacer())
	if r.Answerable() {
		button(idWaitingDeny, "Deny", false)
		button(idWaitingAllow, "Allow Once", false)
	}
	kids = append(kids, layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 1}, Align: layout.AlignCenter, Children: buttons})
	return kit.Popover{ID: idWaiting, Anchor: idWaitingAnchor, Width: waitingWidth(frameW, g), Header: header, Inset: true,
		Children: []layout.Node{layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 1, PadBottom: 1}, Children: kids}}}.Layout()
}

func waitingWidth(frameW int, g bool) layout.Size {
	return panelWidth(frameW, g, waitingColumns, waitingPoints)
}

// waitingRequest is the request's lines, only those in view drawn, and
// where in them the view is when they do not all fit.
func (s *State) waitingRequest() []layout.Node {
	p := &s.waiting
	rows := min(len(p.rows), waitingRows, max(s.frameH-16, 4))
	top := min(max(int(p.scroll.at), 0), len(p.rows)-rows)
	end := min(top+rows+2, len(p.rows))
	lines := []layout.Node{s.listSpacer(top, 1)}
	for _, l := range p.rows[top:end] {
		st := layout.TextStyle{Role: layout.TextCode}
		// The gutter tells a line that goes on from a new one, which in a
		// command is another command.
		mark := l.Mark
		switch {
		case l.rest:
			mark = '↪'
		case mark == 0:
			mark = ' '
		}
		text := string(mark) + " " + l.Text
		switch l.Mark {
		case '+':
			st.Color = layout.ColorSuccess
		case '-':
			st.Color = layout.ColorDanger
		}
		lines = append(lines, layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Fixed(1)}, Text: text, Style: st})
	}
	lines = append(lines, s.listSpacer(len(p.rows)-end, 1))
	out := []layout.Node{s.scrolled(layout.Scroll{
		NodeBase: layout.NodeBase{ID: idWaitingView, W: layout.Grow(1), H: layout.Fixed(rows)},
		Child:    layout.Col{NodeBase: layout.NodeBase{ID: idWaitingContent, W: layout.Grow(1)}, Children: lines},
	}, p.scroll)}
	if rows < len(p.rows) {
		where, st := fmt.Sprintf("Lines %d–%d of %d", top+1, top+rows, len(p.rows)), subtle
		if top+rows < len(p.rows) {
			where, st = where+": scroll for the rest", layout.TextStyle{Color: layout.ColorWarning}
		}
		out = append(out, layout.Label{Text: where, Style: st})
	}
	return out
}

// answeredInTerminal leaves the permissions asked in tm to its dialog: what
// the user types there may answer them, and Penne cannot see whether it did.
func (s *State) answeredInTerminal(tm *terminal) {
	for _, sess := range s.agents.sessions {
		if s.terminalOf(sess) != tm {
			continue
		}
		for _, r := range sess.Requests {
			r.HandBack()
		}
	}
}
