package app

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/anchor"
	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/restore"
)

// Writing a comment on a review: a small editor under the lines it is on
// (under the title bar for one on the whole review). ⌘↩ keeps it, as it
// commits in the Commit pane; closing it any other way keeps what was typed
// as a draft, shown with the comments but not sent.

const (
	idComment       = "comment"
	idCommentAnchor = "comment.anchor"
	idCommentMark   = "comment.mark"
	idCommentText   = "comment.text"
	idCommentKeep   = "comment.keep"
	idCommentRemove = "comment.remove"

	commentColumns = 72
	commentPoints  = 560
	commentLines   = 4
	commentCode    = 5 // the most lines of code it shows
)

type commentBox struct {
	open  bool
	c     restore.Comment // the comment, as it was when opened
	text  flatui.Textarea
	focus string // the control with the keyboard
	start string // what it began with, which is no draft until something is typed
}

// typed is what the user has written in it.
func (b *commentBox) typed() string {
	if text := b.text.Value(); text != b.start {
		return text
	}
	return ""
}

// commentHere is the command: it comments on what is picked in the review
// shown, opens the comment stepped to, or keeps the one being written.
func (s *State) commentHere(fx flatte.Effects[State]) {
	if s.commentBox.open {
		s.keepComment()
		return
	}
	if cl := s.shownChanges(); cl != nil && cl.isReview() {
		if it, ok := cl.selected(); ok && it.comment != "" && cl.brief.at == "" {
			s.editComment(it.comment)
			return
		}
		if review, id, ok := s.needleHere(); ok {
			s.needleAction(actNeedleComment, review+"\x00"+id, fx)
			return
		}
		s.commentOn(restore.Comment{Session: cl.reviewID()}, chosenLines{})
		return
	}
	dv := s.shownDiff()
	if dv == nil || !dv.reviewing() || !dv.computed {
		return
	}
	about, ok := dv.aboutLines()
	if !ok && dv.remark != "" && s.comment(dv.remark) != nil {
		s.editComment(dv.remark)
		return
	}
	if !ok { // the change in view, as Next Unreviewed Change finds it
		if len(dv.hunks()) == 0 {
			s.notice = "No changes to comment on"
			return
		}
		at, _ := dv.reviewAt(s)
		s.showReviewHunk(dv, at)
		about, _ = dv.aboutLines()
	}
	s.commentOn(newCommentOn(dv, about), about)
}

// newCommentOn is a comment on lines about of dv, to be written.
func newCommentOn(dv *diffView, about chosenLines) restore.Comment {
	c := restore.Comment{Session: dv.review, Path: dv.path, Old: about.old}
	line, n := about.span()
	anchorComment(&c, dv.side(about.old), line, n)
	c.Then = dv.trace(about.old, line, n)
	return c
}

// commentOn begins the comment c on the lines about, or goes on with the
// draft there.
func (s *State) commentOn(c restore.Comment, about chosenLines) {
	if id := s.draftOn(c.Session, c.Path, about); id != "" {
		s.editComment(id)
		return
	}
	c.ID = newCommentID()
	s.openCommentBox(c)
}

// editComment opens a comment to read, change, delete or be done with it.
func (s *State) editComment(id string) {
	if c := s.comment(id); c != nil {
		s.pickComment(c)
		s.openCommentBox(*c)
	}
}

// pickComment makes c the one the diff that shows it is at.
func (s *State) pickComment(c *restore.Comment) {
	if dv := s.shownDiff(); dv != nil && dv.review == c.Session && dv.path == c.Path {
		dv.clearPicks()
		dv.chosen, dv.remark = nil, c.ID
	}
}

func (s *State) openCommentBox(c restore.Comment) {
	s.closeOverlay()
	s.commentBox = commentBox{open: true, c: c, focus: idCommentText}
	s.holdNoted(c.Session)
	b := &s.commentBox
	b.text.SetSoftWrap(true)
	text := cmp.Or(c.Draft, c.Body)
	b.text.SetValue(text)
	b.text.MoveTo(len(text))
	if dv := s.shownDiff(); dv != nil && c.Path != "" { // room for it under the lines
		if i := s.commentRowAt(dv, c); i >= 0 {
			if over := float64(i+commentLines+6) - dv.pos - float64(s.editorRows); over > 0 {
				dv.pos = min(dv.pos+over, float64(i))
				s.clampDiff(dv)
			}
		}
	}
}

// closeCommentBox closes it, what was typed and not kept becoming a draft.
func (s *State) closeCommentBox() {
	b := &s.commentBox
	c, text := b.c, b.typed()
	s.dropCommentBox()
	s.agents.comments = draftIn(s.agents.comments, c, text)
	s.commentsChanged(c.Session)
	if now := s.comment(c.ID); now != nil && now.Draft != "" {
		s.pickComment(now)
		s.notice = "Draft kept, not sent"
	}
}

func (s *State) dropCommentBox() {
	s.cancelAreaPaste(&s.commentBox.text)
	s.commentBox = commentBox{}
}

// keepComment keeps what was written. A sent comment written again is one
// to send again, on the lines that are there now.
func (s *State) keepComment() {
	b := &s.commentBox
	text := strings.TrimSpace(agent.PlainCode(b.text.Value()))
	now := s.comment(b.c.ID)
	if text == "" {
		if now == nil || now.Body == "" {
			s.closeCommentBox()
		}
		return
	}
	c := b.c
	s.dropCommentBox()
	if now == nil { // new, or deleted in the meantime
		c.Body, c.Draft, c.Sent, c.SentGone = text, "", false, false
		s.agents.comments = append(s.agents.comments, c)
	} else {
		if now.Body != text {
			now.Body, now.Sent, now.SentGone = text, false, false
			if dv := s.shownDiff(); dv != nil && dv.reviewing() && dv.computed && dv.path == c.Path && now.Now.State == anchor.Changed {
				anchorComment(now, dv.side(now.Old), now.Now.Line, now.Now.N)
			}
		}
		now.Draft = ""
	}
	s.pickComment(&c)
	s.commentsChanged(c.Session)
}

// commentStops are the controls Tab goes through.
func (s *State) commentStops() []string {
	stops := []string{idCommentText}
	if s.comment(s.commentBox.c.ID) != nil {
		stops = append(stops, idCommentRemove)
	}
	return append(stops, idCommentKeep)
}

func (s *State) commentPress(id string) {
	switch id {
	case idCommentKeep:
		s.keepComment()
	case idCommentRemove:
		id := s.commentBox.c.ID
		s.dropCommentBox()
		s.removeComment(id)
	}
}

func (s *State) commentKey(k flatte.KeyEvent, fx flatte.Effects[State]) {
	b := &s.commentBox
	switch {
	case s.is(k, mComment), s.applies(k):
		s.keepComment()
	case k.Key == flatte.KeyEscape && k.Mod == 0:
		s.closeCommentBox()
	case k.Key == flatte.KeyTab && (k.Mod == 0 || k.Mod == flatte.ModShift):
		b.focus = nextStop(s.commentStops(), b.focus, k.Mod == flatte.ModShift)
	case b.focus == idCommentText:
		s.areaEvent(idCommentText, &b.text, k, fx)
	case k.Mod == 0 && (k.Key == flatte.KeyEnter || k.Key == flatte.KeyCharacter && k.Rune == ' '):
		s.commentPress(b.focus)
	}
}

// nextStop is the stop after at among stops, or before it.
func nextStop(stops []string, at string, back bool) string {
	i, d := slices.Index(stops, at), 1
	if back {
		i, d = max(i, 0), -1
	}
	return stops[(i+d+len(stops))%len(stops)]
}

func (s *State) commentMouse(m flatte.MouseEvent, fx flatte.Effects[State]) {
	b := &s.commentBox
	switch {
	case m.Target == idCommentText:
		if m.Action == flatte.MousePress && !isWheel(m.Button) {
			b.focus = idCommentText
		}
		s.areaEvent(idCommentText, &b.text, m, fx)
	case m.Button != flatte.MouseLeft || m.Action != flatte.MousePress:
	case m.Target == idComment || strings.HasPrefix(m.Target, idComment+"."):
		s.commentPress(m.Target)
	default:
		s.closeCommentBox()
	}
}

// commentRowAt is the row of dv that the comment c is under, before its own
// words (-1: none).
func (s *State) commentRowAt(dv *diffView, c restore.Comment) int {
	if c.Now.State == anchor.Gone {
		return -1
	}
	at := -1
	for i, r := range s.viewDiffRows(dv) {
		n := r.B
		if c.Old {
			n = r.A
		}
		if n > c.Now.Line+c.Now.N-1 {
			break
		}
		if n >= 0 && r.Kind != diff.Note {
			at = i
		}
	}
	return at
}

func commentWidth(frameW int, g bool) layout.Size {
	return panelWidth(frameW, g, commentColumns, commentPoints)
}

// commentView draws it.
func (s *State) commentView(kids []layout.Node, frameW int, g bool) []layout.Node {
	b := &s.commentBox
	c := &b.c
	anchorID := idCommentAnchor
	if dv := s.shownDiff(); dv != nil && c.Path != "" {
		if i := s.commentRowAt(dv, *c); i >= 0 {
			if y := float64(i) - dv.pos; y >= 0 && y < float64(max(s.editorRows, 1)) {
				anchorID = idCommentMark
				x := 0
				if s.sideBySide() && !c.Old {
					x = (max(s.editorBody.W, 20)-1)/2 + 1
				}
				kids = append(kids, s.paneView(s.pane).pointAnchor(idCommentMark, float64(x), math.Floor(y)))
			}
		}
	}
	if anchorID == idCommentAnchor {
		kids = slices.Insert(kids, 1, pickerAnchor(idCommentAnchor, commentWidth(frameW, g)))
	}

	header := []layout.Node{layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: commentPlace(c, baseName(c.Path)), Style: subtle, Truncate: true}}
	if state := commentState(c); state != "" && c.Draft == "" && c.Body != "" { // of a draft it has the words
		header = append(header, layout.Label{Text: state, Style: subtle})
	}
	var body []layout.Node
	if c.Path != "" && c.Now.State != anchor.Here { // what it was about, as it is not there to see
		lines := c.Code[:min(len(c.Code), commentCode)]
		for _, l := range lines {
			body = append(body, layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: agent.PlainText(l, 0), Style: layout.TextStyle{Role: layout.TextCode, Color: layout.ColorSecondary}, Truncate: true})
		}
		if more := c.At.N - len(lines); more > 0 {
			body = append(body, layout.Label{Text: strconv.Itoa(more) + " more " + pluralWord(more, "line", "lines"), Style: subtle})
		}
	}
	in := b.text.Layout(idCommentText, b.focus == idCommentText)
	in.W, in.H, in.Placeholder = layout.Grow(1), layout.Fixed(commentLines), "Comment"
	body = append(body, in)

	button := func(id, label, tip string, plain bool) layout.Node {
		return layout.Button{NodeBase: layout.NodeBase{ID: id, Tooltip: tip}, Label: label, Plain: plain, Focused: b.focus == id}
	}
	buttons := []layout.Node{}
	keep := "Add Comment"
	if s.comment(c.ID) != nil {
		if c.Body != "" {
			keep = "Save"
		}
		label := "Delete"
		if c.Sent {
			label = "Done"
		}
		buttons = append(buttons, button(idCommentRemove, label, "", true))
	}
	buttons = append(buttons, layout.NewSpacer(), button(idCommentKeep, keep, keep+"  "+applyKeys(g), false))
	body = append(body, layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 1}, Align: layout.AlignCenter, Children: buttons})
	return append(kids, kit.Popover{ID: idComment, Anchor: anchorID, Width: commentWidth(frameW, g), Header: header, Inset: true,
		Children: []layout.Node{layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 1, PadBottom: 1}, Children: body}}}.Layout())
}

// commandTip is label with a chord with ⌘, which a terminal cannot send.
func commandTip(g bool, label, chord string) string {
	if !g {
		return label
	}
	return label + "  " + chord
}

// applyKeys is the chord that applies what a box or a list holds (primary).
func applyKeys(g bool) string {
	if g {
		return "⌘↩"
	}
	return "⌥↩"
}

// applies reports the chord of applyKeys: Enter with ⌘ or ⌃, or with ⌥ in a
// terminal, which sends the others as Enter alone.
func (s *State) applies(k flatte.KeyEvent) bool {
	return k.Key == flatte.KeyEnter && (primary(k) || !s.inWindow() && k.Mod == flatte.ModAlt)
}
