package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/anchor"
	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/syntax"
)

// Sending a review's comments: the ones not sent yet go as one message into
// an agent's prompt, as Send to Agent types a reference, with Enter left to
// the user. The sheet shows the message itself, to change or copy; what it
// says of the session follows it while the sheet is open.

const (
	idSend         = "send"
	idSendAnchor   = "send.anchor"
	idSendText     = "send.text"
	idSendGo       = "send.go"
	idSendCopy     = "send.copy"
	idSendAnew     = "send.anew"
	idSendResume   = "send.resume"
	idSendAnswer   = "send.answer"
	idSendTerminal = "send.terminal"
	idSendPrev     = "send.prev"
	idSendNext     = "send.next"

	sendColumns = 92
	sendPoints  = 780
	sendLines   = 16
)

// sendCopied is the message of a branch's review that goes to no session: it
// is Markdown, to paste wherever the branch is discussed.
const sendCopied = "\x00copied"

// reviewOfCommits reports a review of a branch as it is in a commit: what the
// disk has is something else.
func (s *State) reviewOfCommits(id string) bool {
	if !restore.IsBranchReview(id) {
		return false
	}
	if cl := s.reviewPageOf(id); cl != nil {
		return cl.fixed()
	}
	dv := s.shownDiff()
	if dv == nil || dv.review != id {
		return true
	}
	_, _, pair := revPair(dv.rev)
	return pair
}

// sendSheet is the sheet's state. A message the user changed is there again
// until it is sent (agentState.messages).
type sendSheet struct {
	open   bool
	id     string // the message
	review string // the session the comments are on
	to     string // the one they go to
	items  []messageItem
	text   flatui.Textarea
	made   string // text as Penne wrote it,
	madeTo string // for this session
	left   int    // how many comments the message begun earlier does not have
	focus  string
}

// messageItem is a comment as the message says it: where it is in the file on
// disk, which is what an agent reads.
type messageItem struct {
	c       restore.Comment
	file    *anchor.Text // the file (nil: not read)
	missing bool         // there is no file
	place   string       // how the message says where it is ("": the whole review)
}

// messageOf is the message of session's comments the user began, or nil.
func (s *State) messageOf(session string) *restore.Message {
	if i := slices.IndexFunc(s.agents.messages, func(m restore.Message) bool { return m.Session == session }); i >= 0 {
		return &s.agents.messages[i]
	}
	return nil
}

// hasToSend reports comments of session to send, or a message begun.
func (s *State) hasToSend(session string) bool {
	_, unsent := s.commentCount(session)
	return unsent > 0 || s.messageOf(session) != nil
}

// messagesNow is the messages with the open sheet's, as far as it is the
// user's own.
func (s *State) messagesNow() []restore.Message {
	b := &s.send
	if !b.open {
		return s.agents.messages
	}
	var out []restore.Message
	if b.edited() {
		out = append(out, restore.Message{ID: b.id, Session: b.review, To: b.madeTo, Text: b.text.Value()})
	}
	for _, m := range s.agents.messages {
		if m.ID != b.id {
			out = append(out, m)
		}
	}
	return out
}

// edited reports a message the user changed, and did not empty.
func (b *sendSheet) edited() bool {
	text := b.text.Value()
	return text != b.made && strings.TrimSpace(text) != ""
}

// keptMessages are the messages on sessions, to keep with the workspace.
func (s *State) keptMessages(sessions []agent.Session) []restore.Message {
	var out []restore.Message
	for _, m := range s.messagesNow() {
		if s.keepsReview(m.Session, sessions) {
			out = append(out, m)
		}
	}
	return out
}

// openSend shows the message of the comments not sent on the review shown.
func (s *State) openSend(fx flatte.Effects[State]) {
	session := s.reviewSession()
	if session == "" {
		return
	}
	var items []messageItem
	for _, c := range s.commentsOf(session, s.reviewPageOf(session)) {
		if !c.Sent && c.Body != "" {
			items = append(items, messageItem{c: c})
		}
	}
	if len(items) == 0 && s.messageOf(session) == nil {
		s.notice = "No comments to send"
		return
	}
	root, onDisk := s.root, !s.reviewOfCommits(session)
	flatte.Latest(fx, "review.send",
		func(context.Context) ([]messageItem, error) {
			read := map[string]messageItem{}
			for i := range items {
				it := &items[i]
				if it.c.Path == "" || !onDisk { // the disk has another version of a branch not checked out
					continue
				}
				got, ok := read[it.c.Path]
				if !ok {
					f, err := readIn(root, it.c.Path)
					if got.missing = errors.Is(err, fs.ErrNotExist); err == nil || got.missing {
						got.file = anchor.Read(f.Lines)
					}
					read[it.c.Path] = got
				}
				if it.file, it.missing = got.file, got.missing; it.file != nil && !it.c.Old {
					it.c.Now, it.c.At = it.file.Find(it.c.At)
				}
			}
			return items, nil
		},
		func(s *State, items []messageItem, _ error) {
			if s.root != root || s.reviewSession() != session {
				return
			}
			s.closeOverlay()
			s.send = sendSheet{open: true, id: newCommentID(), review: session, to: session, items: items, focus: idSendText}
			if restore.IsBranchReview(session) {
				s.send.to = sendCopied
			}
			b, m := &s.send, s.messageOf(session)
			b.text.SetSoftWrap(true)
			if m != nil && slices.Contains(s.sendTo(), m.To) {
				b.to = m.To
			}
			s.composeSend()
			if m != nil { // as the user left it
				b.id, b.madeTo = m.ID, m.To
				b.text.SetValue(m.Text)
				for _, it := range b.items {
					if !it.said(m.Text, b.made) {
						b.left++
					}
				}
			}
		})
}

func (s *State) closeSend() {
	s.cancelAreaPaste(&s.send.text)
	s.agents.messages = s.messagesNow()
	s.send.open = false
	s.holdNoted(s.send.review)
}

// composeSend writes the message for the session it goes to.
func (s *State) composeSend() {
	b := &s.send
	kind, cwd := agent.Claude, ""
	if b.to == sendCopied {
		kind, cwd = "", s.rootAbs()
	}
	if sess := s.agents.sessions[b.to]; sess != nil {
		kind, cwd = sess.Agent, sess.Cwd
	}
	b.made, b.madeTo, b.left = s.commentsMessage(b.items, kind, cwd), b.to, 0
	b.text.SetValue(b.made)
}

// commentsMessage is items as one message for an agent of kind in cwd; each
// keeps the place it is given there.
func (s *State) commentsMessage(items []messageItem, kind agent.Kind, cwd string) string {
	var out strings.Builder
	if review := s.send.review; restore.IsBranchReview(review) {
		out.WriteString(pluralWord(len(items), "Review comment on ", "Review comments on ") + "`" + branchReviewName(review) + "`:")
	} else {
		out.WriteString(pluralWord(len(items), "Review comment:", "Review comments:"))
	}
	for i := range items {
		it := &items[i]
		out.WriteString("\n\n")
		if len(items) > 1 {
			out.WriteString(strconv.Itoa(i+1) + ". ")
		}
		if it.c.Path != "" {
			it.place = s.commentedAt(*it, kind, cwd)
			out.WriteString(it.place + "\n")
		}
		out.WriteString(it.c.Body)
	}
	return agent.PlainCode(out.String())
}

// commentedAt is the place it is about: a reference as Send to Agent types
// it, with the code where the file does not have it at that place, or may
// not by the time the agent reads it.
func (s *State) commentedAt(it messageItem, kind agent.Kind, cwd string) string {
	c := &it.c
	ref := agentRef{path: onDisk(s.rootAbs(), c.Path), missing: it.missing || s.reviewOfCommits(c.Session)}
	busy := false
	if sess := s.agents.sessions[c.Session]; sess != nil {
		busy = sess.State == agent.Working
	}
	why := ""
	switch {
	case c.Old:
		why = ", as it was before the change:"
	case c.Now.State == anchor.Gone:
		why = ", about text that is not there now:"
	default:
		ref.from, ref.to = c.Now.Line+1, c.Now.Line+c.Now.N
		switch {
		case c.Now.State == anchor.Changed:
			why = ", which said:"
		case busy || it.file == nil:
			why = ":"
		}
	}
	place := ref.place(kind, cwd)
	if s.send.to == sendCopied {
		place = "`" + place + "`"
		if why == "" { // whoever reads it has no file at hand
			why = ":"
		}
	}
	if why == "" {
		return place
	}
	lang, _ := s.languageFor(c.Path)
	if lang == syntax.PlainText {
		lang = ""
	}
	fence := "```"
	for strings.Contains(strings.Join(c.Code, "\n"), fence) {
		fence += "`"
	}
	place += why + "\n" + fence + lang + "\n" + strings.Join(c.Code, "\n") + "\n" + fence
	if more := c.At.N - len(c.Code); more > 0 {
		place += "\n(and " + strconv.Itoa(more) + " more " + pluralWord(more, "line", "lines") + ")"
	}
	return place
}

// sendTo are the sessions the message can go to: the one reviewed first,
// whatever became of it.
func (s *State) sendTo() []string {
	out := []string{s.send.review}
	if restore.IsBranchReview(s.send.review) {
		out[0] = sendCopied
	}
	for _, sess := range s.sendTargets() {
		if sess.ID != s.send.review {
			out = append(out, sess.ID)
		}
	}
	return out
}

func (s *State) stepSendTo(d int) {
	b := &s.send
	all := s.sendTo()
	b.to = all[(max(slices.Index(all, b.to), 0)+d+len(all))%len(all)]
	if b.text.Value() == b.made {
		s.composeSend()
	}
}

// sendStatus is what to know before sending now, and whether it can be.
func (s *State) sendStatus() (status string, can bool) {
	b := &s.send
	if b.to == sendCopied {
		if b.left > 0 {
			status = strconv.Itoa(b.left) + pluralWord(b.left, " comment is", " comments are") + " not in the message you began."
		}
		return status, false
	}
	sess := s.agents.sessions[b.to]
	if sess == nil {
		return "The session is not known any more.", false
	}
	tm := s.terminalOf(sess)
	switch {
	case sess.State == agent.Done:
		return "The session has ended.", false
	case tm == nil && !s.canAttach(sess):
		return "It runs in a terminal outside Penne: copy the text into it.", false
	}
	if why := s.cannotType(sess, strings.TrimSpace(agent.PlainCode(b.text.Value()))); why != "" {
		return "It " + why + ".", false
	}
	if sess.State == agent.Working {
		status = "It is working: the text waits in its prompt."
	}
	if b.left > 0 {
		status = strings.TrimSpace(status + " " + strconv.Itoa(b.left) + pluralWord(b.left, " comment is", " comments are") + " not in the message you began.")
	}
	if b.madeTo != b.to {
		status = strings.TrimSpace(status + " The paths are as another session sees them.")
	}
	return status, true
}

// sendComments types the message into the session's prompt.
func (s *State) sendComments(fx flatte.Effects[State]) {
	b := &s.send
	text := strings.TrimSpace(agent.PlainCode(b.text.Value()))
	if _, can := s.sendStatus(); !can || text == "" {
		return
	}
	sess := s.agents.sessions[b.to]
	if s.terminalOf(sess) == nil {
		s.showSession(sess, fx) // attached now: what it takes is known in a moment
		return
	}
	review, to, items := b.review, b.to, b.items
	s.closeSend()
	if !s.typeToAgent(sess, func(string, bool) string { return text }, fx) {
		return
	}
	n := 0
	for _, it := range items {
		c := s.comment(it.c.ID)
		if c == nil || c.Body != it.c.Body || !it.said(text, b.made) {
			continue
		}
		n++
		c.Sent, c.SentGone = true, it.c.Now.State == anchor.Gone
		if it.c.Now.State == anchor.Changed && it.file != nil { // from now on it is about the lines there are
			anchorComment(c, it.file, it.c.Now.Line, it.c.Now.N)
		}
		if !c.Old && it.file != nil && it.c.Now.State != anchor.Gone { // as the message says it
			c.Then = it.file.Trace(it.c.Now.Line, it.c.Now.N)
		}
		if answered(c) && !c.SentGone && len(c.Then.Lines) > 0 {
			c.Fate = anchor.Same
		}
	}
	id := s.send.id
	s.agents.messages = slices.DeleteFunc(s.agents.messages, func(m restore.Message) bool { return m.ID == id })
	s.send = sendSheet{}
	s.startRound(review, restore.Round{At: s.deps.now(), Sent: n > 0, Typed: to == review}, fx)
	s.commentsChanged(review)
	s.notice = strconv.Itoa(n) + " " + pluralWord(n, "comment", "comments") + " in the prompt of " + quoteTitle(sess) + ": press Enter there"
	if left := len(items) - n; left > 0 {
		s.notice += "; " + strconv.Itoa(left) + " not in it " + pluralWord(left, "stays", "stay") + " unsent"
	}
}

// said reports it in text, the message as the user left it (made: as it was
// written): its words are there, by themselves or under its place, or its
// place is and no other comment has the same. When only another's could be
// what is there, it is not.
func (it messageItem) said(text, made string) bool {
	in, was := entryLines(text), entryLines(made)
	kept := func(block string) bool {
		n := countLines(was, entryLines(block))
		return n > 0 && countLines(in, entryLines(block)) >= n
	}
	if kept(it.c.Body) {
		return true
	}
	if it.place == "" {
		return false
	}
	if entry := it.place + "\n" + it.c.Body; countLines(was, entryLines(entry)) == 1 && kept(entry) {
		return true
	}
	at, _, _ := strings.Cut(it.place, "\n")
	return countLines(was, entryLines(at)) == 1 && kept(at)
}

// entryLines are text's lines without an entry's number, which changes when
// another entry is taken out.
func entryLines(text string) []string {
	lines := strings.Split(agent.PlainCode(text), "\n")
	for i, l := range lines {
		if n, rest, ok := strings.Cut(l, ". "); ok && n != "" && strings.Trim(n, "0123456789") == "" {
			l = rest
		}
		lines[i] = strings.TrimSpace(l)
	}
	return lines
}

// countLines is how many times block's lines stand together in lines.
func countLines(lines, block []string) int {
	n := 0
	for i := 0; i+len(block) <= len(lines); i++ {
		if slices.Equal(lines[i:i+len(block)], block) {
			n++
		}
	}
	return n
}

func (s *State) sendStops() []string {
	stops := []string{idSendText, idSendCopy}
	if s.send.edited() && len(s.send.items) > 0 {
		stops = append(stops, idSendAnew)
	}
	if sess := s.agents.sessions[s.send.to]; sess != nil {
		switch {
		case sess.State == agent.Done && resumable(sess.ID):
			stops = append(stops, idSendResume)
		case sess.Dialog() == agent.PermissionDialog && sess.State == agent.NeedsPermission:
			stops = append(stops, idSendAnswer)
		case sess.Dialog() != agent.NoDialog && s.terminalOf(sess) != nil:
			stops = append(stops, idSendTerminal)
		}
	}
	if len(s.sendTo()) > 1 {
		stops = append(stops, idSendPrev, idSendNext)
	}
	if s.send.to == sendCopied {
		return stops
	}
	return append(stops, idSendGo)
}

func (s *State) sendPress(id string, fx flatte.Effects[State]) {
	switch id {
	case idSendGo:
		s.sendComments(fx)
	case idSendCopy:
		fx.SetClipboard(agent.PlainCode(s.send.text.Value()))
		s.notice = "Copied; the comments stay marked as not sent"
	case idSendAnew:
		s.composeSend()
		s.send.focus = idSendText
	case idSendResume:
		s.resumeSession(s.agents.sessions[s.send.to], fx)
	case idSendAnswer:
		s.askOf(s.send.to, fx)
	case idSendTerminal:
		s.closeSend()
		s.showSession(s.agents.sessions[s.send.to], fx)
	case idSendPrev:
		s.stepSendTo(-1)
	case idSendNext:
		s.stepSendTo(1)
	}
}

func (s *State) sendKey(k flatte.KeyEvent, fx flatte.Effects[State]) {
	b := &s.send
	if !slices.Contains(s.sendStops(), b.focus) {
		b.focus = idSendText // its control is gone
	}
	switch {
	case k.Key == flatte.KeyEnter && (k.Mod.Contains(flatte.ModSuper) || k.Mod.Contains(flatte.ModCtrl)):
		if b.to == sendCopied {
			s.sendPress(idSendCopy, fx)
			return
		}
		s.sendComments(fx)
	case k.Key == flatte.KeyEscape && k.Mod == 0:
		s.closeSend()
	case k.Key == flatte.KeyTab && (k.Mod == 0 || k.Mod == flatte.ModShift):
		b.focus = nextStop(s.sendStops(), b.focus, k.Mod == flatte.ModShift)
	case b.focus == idSendText:
		s.areaEvent(idSendText, &b.text, k, fx)
	case k.Mod == 0 && (k.Key == flatte.KeyEnter || k.Key == flatte.KeyCharacter && k.Rune == ' '):
		s.sendPress(b.focus, fx)
	}
}

func (s *State) sendMouse(m flatte.MouseEvent, fx flatte.Effects[State]) {
	b := &s.send
	switch {
	case m.Target == idSendText:
		if m.Action == flatte.MousePress && !isWheel(m.Button) {
			b.focus = idSendText
		}
		s.areaEvent(idSendText, &b.text, m, fx)
	case m.Button != flatte.MouseLeft || m.Action != flatte.MousePress:
	case m.Target == idSend || strings.HasPrefix(m.Target, idSend+"."):
		s.sendPress(m.Target, fx)
	default:
		s.closeSend()
	}
}

func sendWidth(frameW int, g bool) layout.Size {
	return panelWidth(frameW, g, sendColumns, sendPoints)
}

func (s *State) sendView(frameW int, g bool) layout.Node {
	b := &s.send
	sess := s.agents.sessions[b.to]
	var header []layout.Node
	title := "Unknown session"
	if b.to == sendCopied {
		title = "As Markdown"
	}
	if sess != nil {
		title = sessionTitle(sess)
		header = append(header, agentIcon(sess.Agent))
	}
	header = append(header, layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: title, Style: strong, Truncate: true})
	if all := s.sendTo(); len(all) > 1 {
		header = append(header,
			layout.Label{Text: fmt.Sprintf("%d of %d", max(slices.Index(all, b.to), 0)+1, len(all)), Style: subtle},
			kit.Action{ID: idSendPrev, Icon: layout.IconChevronLeft, Glyph: "‹", Tooltip: "Previous session", Focused: b.focus == idSendPrev}.Layout(),
			kit.Action{ID: idSendNext, Icon: layout.IconChevronRight, Glyph: "›", Tooltip: "Next session", Focused: b.focus == idSendNext}.Layout())
	}
	var body []layout.Node
	status, can := s.sendStatus()
	if status != "" {
		body = append(body, layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: status, Style: layout.TextStyle{Color: layout.ColorWarning}, Wrap: true})
	}
	in := b.text.Layout(idSendText, b.focus == idSendText)
	in.W, in.H = layout.Grow(1), layout.Fixed(min(max(strings.Count(b.text.Value(), "\n")+3, 6), sendLines, max(s.frameH-14, 5)))
	in.Access.Label = "The message"
	body = append(body, in)
	button := func(id, label, tip string, plain bool) layout.Button {
		return layout.Button{NodeBase: layout.NodeBase{ID: id, Tooltip: tip}, Label: label, Plain: plain, Focused: b.focus == id}
	}
	buttons := []layout.Node{button(idSendCopy, "Copy", "", true)}
	if b.to == sendCopied { // the one thing to do with it
		buttons = nil
	}
	for _, stop := range s.sendStops() {
		switch stop {
		case idSendAnew:
			buttons = append(buttons, button(stop, "Start Over", "Drop your changes and write it from the comments", true))
		case idSendResume:
			buttons = append(buttons, button(stop, "Resume Session", "Continue it in a new terminal, then send", true))
		case idSendTerminal:
			buttons = append(buttons, button(stop, "Open Terminal", "", true))
		case idSendAnswer:
			buttons = append(buttons, button(stop, "Show Request", "", true))
		}
	}
	send := button(idSendGo, "Type into Prompt", "You press Enter there  "+applyKeys(g), false)
	send.Disabled = !can
	if b.to == sendCopied {
		send = button(idSendCopy, "Copy", "Copy  "+applyKeys(g), false)
	}
	buttons = append(buttons, layout.NewSpacer(), send)
	body = append(body, layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 1}, Align: layout.AlignCenter, Children: buttons})
	return kit.Popover{ID: idSend, Anchor: idSendAnchor, Width: sendWidth(frameW, g), Header: header, Inset: true,
		Children: []layout.Node{layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 1, PadBottom: 1}, Children: body}}}.Layout()
}
