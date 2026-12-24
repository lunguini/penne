package app

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/anchor"
	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/restore"
)

// Comments on an agent session's changes are kept with its review: written
// on lines of its diff (commentbox.go), shown under them and on the review's
// page, found again by content as the file changes (internal/anchor), and
// given to an agent all at once (commentsend.go). State.agents.comments
// holds them; each review diff keeps where its own are (diffView.remarks),
// each page their order (changeList.noted).

const (
	changeCommentPrefix = "changes.comment:" // a comment's row on the page
	commentDone         = ".done"            // and the button of one that was sent
	idRemarkDone        = "diff.done:"       // the same in the diff, by its place among diffView.remarks
	idChangesSend       = "changes.send"

	maxCode     = 40  // how many commented lines are kept as text
	maxCodeLine = 400 // and how much of each, in bytes
	remarkRows  = 8   // the most rows a comment takes in the diff
	// remarkWide is the widest a comment's lines get in the diff, and
	// remarkLead what is before them.
	remarkWide, remarkLead = 100, 5
)

// remark is a comment where a review diff shows it.
type remark struct {
	id    string
	old   bool
	at    anchor.Span
	state string // commentState
	text  string
	open  bool // sent to a session, and the user has not said it is done
}

// chosenLines are lines of one side of a review diff picked by their
// numbers, from the first pressed to the last.
type chosenLines struct {
	old      bool
	from, to int
}

func (c chosenLines) span() (line, n int) {
	line = min(c.from, c.to)
	return line, max(c.from, c.to) - line + 1
}

// commentLanding is a comment a diff was opened for (edit: to open it too).
type commentLanding struct {
	id   string
	edit bool
}

// comment is the comment id, nil when there is none: of use until the
// comments change.
func (s *State) comment(id string) *restore.Comment {
	if i := slices.IndexFunc(s.agents.comments, func(c restore.Comment) bool { return c.ID == id }); i >= 0 {
		return &s.agents.comments[i]
	}
	return nil
}

func newCommentID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// draftIn is comments with text typed for c, one of them or (Draft alone,
// until it is kept) a new one: typing nothing, or what it says already, is no
// draft. It leaves comments as they are.
func draftIn(comments []restore.Comment, c restore.Comment, text string) []restore.Comment {
	if text = agent.PlainCode(text); strings.TrimSpace(text) == "" {
		text = ""
	}
	i := slices.IndexFunc(comments, func(k restore.Comment) bool { return k.ID == c.ID })
	switch {
	case i < 0 && text == "":
		return comments
	case i < 0: // new, or deleted in the meantime
		c.Body, c.Draft, c.Sent, c.SentGone = "", text, false, false
		return append(slices.Clip(comments), c)
	case text == "" && comments[i].Body == "":
		return slices.Delete(slices.Clone(comments), i, i+1)
	case text == comments[i].Body:
		text = ""
	}
	out := slices.Clone(comments)
	out[i].Draft = text
	return out
}

// commentText is what there is of a comment to show.
func commentText(c *restore.Comment) string { return cmp.Or(c.Body, c.Draft) }

// draftOn is the draft for lines about of a file ("": the whole review) in
// session's review, where the text has them now ("": none).
func (s *State) draftOn(session, path string, about chosenLines) string {
	line, n := about.span()
	found := ""
	for i := range s.agents.comments {
		c := &s.agents.comments[i]
		if c.Body != "" || c.Session != session || c.Path != path || c.Old != about.old || c.Now.State == anchor.Gone {
			continue
		}
		if path == "" || c.Now.Line == line && c.Now.N == n {
			return c.ID
		}
		if c.Now.Line >= line && c.Now.Line+c.Now.N <= line+n { // the change around them grew
			found = c.ID
		}
	}
	return found
}

// keptComments are the comments on sessions, to keep with the workspace,
// the one being written among them as far as it is typed.
func (s *State) keptComments(sessions []agent.Session) []restore.Comment {
	var out []restore.Comment
	comments := s.agents.comments
	if b := &s.commentBox; b.open {
		comments = draftIn(comments, b.c, b.typed())
	}
	for _, c := range comments {
		if s.keepsReview(c.Session, sessions) {
			out = append(out, c)
		}
	}
	return out
}

// restoreComments adds the comments kept with the workspace, and the
// messages. One this window had from an earlier visit may have been changed
// in another since.
func (s *State) restoreComments(w restore.Workspace) {
	for _, c := range w.Comments {
		if had := s.comment(c.ID); had != nil {
			*had = c
		} else {
			s.agents.comments = append(s.agents.comments, c)
		}
		s.holdNoted(c.Session)
	}
	for _, m := range w.Messages {
		s.agents.messages = append(slices.DeleteFunc(s.agents.messages, func(k restore.Message) bool { return k.ID == m.ID }), m)
		s.holdNoted(m.Session)
	}
}

// commentState says what there is to know of a comment besides its words.
func commentState(c *restore.Comment) string {
	switch {
	case c.Body == "":
		return "draft"
	case c.Draft != "":
		return "edit not saved"
	case c.Sent && c.Fate != anchor.Untold:
		return [...]string{anchor.Same: "sent", anchor.Beside: "changed beside it since sent", anchor.Altered: "changed since sent", anchor.Removed: "text gone since sent"}[c.Fate]
	case c.Path == "" || c.Now.State == anchor.Here:
		if c.Sent {
			return "sent"
		}
		return ""
	case c.Now.State == anchor.Changed && c.Sent:
		return "changed since sent"
	case c.Now.State == anchor.Changed:
		return "lines changed"
	case c.Sent && !c.SentGone:
		return "text gone since sent"
	case c.Sent:
		return "sent, text gone"
	}
	return "text gone"
}

// answered reports a comment that is with the session it is about, to be seen
// what became of it and then done with.
func answered(c *restore.Comment) bool { return c.Sent && !restore.IsBranchReview(c.Session) }

// commentAnswer is what became of the place of a sent comment, for its row on
// the page: of the place only, as whether that answers it is the user's to
// say. busy: the session works still.
func commentAnswer(c *restore.Comment, busy bool) string {
	switch {
	case c.Draft != "" || c.Path != "" && c.Fate == anchor.Untold:
		return commentState(c)
	case c.Path == "":
		return ""
	case c.Fate == anchor.Same && busy:
		return "nothing changed yet"
	}
	return [...]string{anchor.Same: "nothing changed here", anchor.Beside: "changed beside it", anchor.Altered: "changed", anchor.Removed: "gone"}[c.Fate]
}

// commentPlace names where a comment is, its file called name.
func commentPlace(c *restore.Comment, name string) string {
	switch {
	case c.Path == "":
		return "Whole review"
	case c.Now.State == anchor.Gone:
		return name
	case c.Old:
		return name + ", old " + linesName(c.Now.Line, c.Now.N)
	}
	return name + ":" + lineSpan(c.Now.Line, c.Now.N)
}

// lineSpan is n lines from line (from 0) as numbers.
func lineSpan(line, n int) string {
	if n <= 1 {
		return strconv.Itoa(line + 1)
	}
	return strconv.Itoa(line+1) + "–" + strconv.Itoa(line+n)
}

func linesName(line, n int) string { return pluralWord(n, "line ", "lines ") + lineSpan(line, n) }

// side is a side of dv read to find comments in.
func (dv *diffView) side(old bool) *anchor.Text {
	i, lines := 1, dv.work
	if old {
		i, lines = 0, dv.base.Lines
	}
	if dv.texts[i] == nil { // it became a review after it was compared
		dv.texts[i] = anchor.Read(lines)
	}
	return dv.texts[i]
}

// trace is n lines at line of a side of dv, to tell later what became of
// them: of old lines, what stands in their stead.
func (dv *diffView) trace(old bool, line, n int) anchor.Trace {
	if !old {
		return dv.side(false).Trace(line, n)
	}
	for _, h := range dv.hunks() {
		if from, to := dv.ops[h.from], dv.ops[h.to-1]; from.A0 < line+n && line < to.A1 {
			return dv.side(false).Trace(from.B0, to.B1-from.B0)
		}
	}
	return anchor.Trace{}
}

// placeComment finds c in side, the text its lines are of, and tells from
// work, the file as it is now, what became of its place since it was sent.
func placeComment(c *restore.Comment, side, work *anchor.Text) {
	c.Now, c.At = side.Find(c.At)
	c.Fate = anchor.Untold
	if !answered(c) || c.SentGone {
		return
	}
	fate, at := work.Fate(c.Then)
	switch {
	case c.Old:
	case fate == anchor.Removed && c.Now.State == anchor.Here: // it moved
		fate = anchor.Altered
	case fate == anchor.Altered && c.Now.State == anchor.Gone:
		c.Now = at
	case fate == anchor.Untold && c.Now.State == anchor.Here:
		fate = anchor.Same
	case fate == anchor.Untold && c.Now.State == anchor.Changed:
		fate = anchor.Altered
	}
	c.Fate = fate
}

// placeComments finds the comments on dv's file in it.
func (s *State) placeComments(dv *diffView) {
	if !dv.reviewing() || !dv.computed {
		return
	}
	had, shown := len(dv.remarks) > 0, s.onShow(dv)
	dv.remarks = nil
	for i := range s.agents.comments {
		c := &s.agents.comments[i]
		if c.Session != dv.review || c.Path != dv.path {
			continue
		}
		if !shown { // it does not follow the file: what the page read of it stands
			c = new(*c)
		}
		placeComment(c, dv.side(c.Old), dv.side(false))
		if !c.Sent && c.Now.State != anchor.Gone {
			c.Then = dv.trace(c.Old, c.Now.Line, c.Now.N)
		}
		dv.remarks = append(dv.remarks, remark{id: c.ID, old: c.Old, at: c.Now, state: commentState(c), text: commentText(c), open: answered(c)})
	}
	if had || len(dv.remarks) > 0 {
		slices.SortStableFunc(dv.remarks, func(a, b remark) int { return cmp.Compare(a.at.Line, b.at.Line) })
		dv.noted++
		s.listComments(dv.review)
	}
}

// keepsReview reports a review whose marks and comments are kept with the
// workspace: of a branch, or of one of sessions.
func (s *State) keepsReview(id string, sessions []agent.Session) bool {
	return restore.IsBranchReview(id) || slices.ContainsFunc(sessions, func(k agent.Session) bool { return k.ID == id })
}

// holdNoted keeps session on the list while there are comments on it, or one
// is being written: one seen elsewhere first is this workspace's from then
// on, which keeps it, and one taken off the list whose review is still open
// is there again.
func (s *State) holdNoted(session string) {
	if restore.IsBranchReview(session) {
		return // no session: keepsReview keeps what is written on it
	}
	all, _ := s.commentCount(session)
	noted := all > 0 || s.messageOf(session) != nil || s.commentBox.open && s.commentBox.c.Session == session
	sess := s.agents.sessions[session]
	if sess == nil && noted {
		sess = &agent.Session{ID: session, State: agent.Done, Last: s.deps.now()}
		s.agents.sessions[session] = sess
	}
	if sess == nil {
		return
	}
	if sess.Noted = noted; noted {
		sess.Root = s.rootAbs()
	}
}

// commentsChanged has everything that shows session's comments follow them.
func (s *State) commentsChanged(session string) {
	s.holdNoted(session)
	for _, dv := range s.diffs {
		if dv.review == session && dv.computed {
			s.keepDiffPlace(dv, s.diffViewSpecs(dv)[0].sideBySide, func() { s.placeComments(dv) })
			s.clampDiff(dv)
		}
	}
	s.listComments(session)
}

// onShow reports a pane showing dv, which then follows the file, and what is
// typed.
func (s *State) onShow(dv *diffView) bool {
	return slices.ContainsFunc(s.visibleDiffSpecs(), func(view diffViewSpec) bool {
		key, ok := diffOf(view.tab)
		return ok && s.diffs[key] == dv
	})
}

// placeListed finds session's comments on the file at path in its sides as
// a list read them. A diff on show knows better.
func (s *State) placeListed(session, path string, texts [2]*anchor.Text) {
	for _, dv := range s.diffs {
		if dv.review == session && dv.path == path && dv.computed && s.onShow(dv) {
			return
		}
	}
	for i := range s.agents.comments {
		c := &s.agents.comments[i]
		if t := texts[sideIndex(c.Old)]; c.Session == session && c.Path == path && t != nil && texts[1] != nil {
			placeComment(c, t, texts[1])
		}
	}
}

func sideIndex(old bool) int {
	if old {
		return 0
	}
	return 1
}

// commentPaths are the files session has comments on.
func (s *State) commentPaths(session string) map[string]bool {
	out := map[string]bool{}
	for _, c := range s.agents.comments {
		if c.Session == session && c.Path != "" {
			out[c.Path] = true
		}
	}
	return out
}

// reviewPageOf is an open list of session's changes, or nil.
func (s *State) reviewPageOf(session string) *changeList {
	for _, cl := range s.changes {
		if cl.reviewID() == session && cl.loaded {
			return cl
		}
	}
	return nil
}

// commentsOf are session's comments in its page's order: on the whole
// review, then by file as the page (cl; nil: none is open) lists them, then
// by line.
func (s *State) commentsOf(session string, cl *changeList) []restore.Comment {
	var out []restore.Comment
	for _, c := range s.agents.comments {
		if c.Session == session {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return nil
	}
	rank := map[string]int{"": -1}
	if cl != nil {
		add := func(path string) {
			if _, ok := rank[path]; !ok {
				rank[path] = len(rank)
			}
		}
		for _, it := range slices.Concat(cl.items, cl.mechanical) {
			if it.path != "" {
				add(it.path)
			}
		}
		for _, r := range cl.rows {
			add(r.path)
		}
	}
	of := func(path string) int {
		if n, ok := rank[path]; ok {
			return n
		}
		return math.MaxInt
	}
	slices.SortStableFunc(out, func(a, b restore.Comment) int {
		return cmp.Or(cmp.Compare(of(a.Path), of(b.Path)), strings.Compare(a.Path, b.Path), cmp.Compare(a.Now.Line, b.Now.Line))
	})
	return out
}

// listComments puts session's comments on its open pages, in their order.
func (s *State) listComments(session string) {
	for _, cl := range s.changes {
		if cl.reviewID() != session {
			continue
		}
		comments := s.commentsOf(session, cl)
		if len(comments) == 0 && len(cl.noted) == 0 {
			continue
		}
		cl.noted, cl.sent = nil, 0
		for _, sent := range []bool{true, false} { // those the agent has go above the files
			for i := range comments {
				if answered(&comments[i]) == sent {
					cl.noted = append(cl.noted, comments[i].ID)
				}
			}
			if sent {
				cl.sent = len(cl.noted)
			}
		}
		s.arrange(cl)
	}
}

// commentCount is how many comments session has, and how many of them are
// to send: neither sent nor a draft.
func (s *State) commentCount(session string) (all, unsent int) {
	for _, c := range s.agents.comments {
		if session != "" && c.Session == session {
			all++
			if !c.Sent && c.Body != "" {
				unsent++
			}
		}
	}
	return all, unsent
}

// commentRow is a comment's row on the page.
func (s *State) commentRow(id string, cl *changeList, c *restore.Comment, selected, focused bool) layout.Node {
	name := c.Path // as the files above it are named, below their repository's top
	if i := slices.IndexFunc(cl.rows, func(r changeRow) bool { return r.path == c.Path }); i >= 0 {
		name = cl.rows[i].Path
	} else if rel, ok := within(cl.set.Top, c.Path); ok && filepath.IsAbs(c.Path) {
		name = rel
	}
	first, _, _ := strings.Cut(commentText(c), "\n")
	if answered(c) {
		return s.answerRow(id, c, commentPlace(c, name), first, selected, focused)
	}
	row := kit.ListRow{ID: id, Title: commentPlace(c, name), Detail: first, Selected: selected, Active: focused, Tooltip: commentText(c)}
	if state := commentState(c); state != "" {
		row.Trailing = []layout.Node{layout.Label{Text: state, Style: subtle}}
	}
	return row.Layout()
}

// answerRow is the row of a comment the agent has: what became of its place,
// and the way to be done with it.
func (s *State) answerRow(id string, c *restore.Comment, place, first string, selected, focused bool) layout.Node {
	says := layout.Label{Text: commentAnswer(c, s.atWork(c.Session)), Style: subtle}
	if c.Fate >= anchor.Beside {
		says.Style = layout.TextStyle{Color: layout.ColorInfo}
	}
	row := kit.ListRow{ID: id, Title: place, Detail: first, Selected: selected, Active: focused, Tooltip: commentText(c),
		Trailing: []layout.Node{says, kit.Action{ID: id + commentDone, Icon: layout.IconCheck, Glyph: "✓", Tooltip: "Done"}.Layout()}}
	if says.Text == "" {
		row.Trailing = row.Trailing[1:]
	}
	short := row
	short.Title = place[strings.LastIndexAny(place, `/\`)+1:]
	bare := short // what became of it is the row's news: the tooltip has the words
	bare.Detail = ""
	return layout.Fit{Preferred: row.Layout(), Measure: row.Natural(), Fallback: layout.Fit{Preferred: short.Layout(), Measure: short.Natural(), Fallback: bare.Layout()}}
}

// sendButton is the page heading's way to the comments: to send those not
// sent yet, else to where they are listed. nil: there is no need.
func (s *State) sendButton(v paneView, cl *changeList, like layout.Button) layout.Node {
	all, unsent := s.commentCount(cl.reviewID())
	if all == cl.sent && s.messageOf(cl.reviewID()) == nil { // none, or they are the page's first rows
		return nil
	}
	like.ID, like.Label = v.id(idChangesSend), strconv.Itoa(all)+pluralWord(all, " comment", " comments")
	if unsent == 0 && s.messageOf(cl.reviewID()) != nil {
		like.Label = "Send Message…"
		return like
	}
	if unsent == 0 {
		like.Tooltip = "Show the comments"
		return like
	}
	short := like
	like.Label = "Send " + strconv.Itoa(unsent) + pluralWord(unsent, " Comment…", " Comments…")
	like.Tooltip = s.tip("Look at them together, then type them into the agent's prompt", mSendComments)
	if cl.branch != nil {
		like.Tooltip = s.tip("Look at them together, then copy them or give them to an agent", mSendComments)
	}
	short.Label, short.Tooltip = "Send "+strconv.Itoa(unsent)+"…", like.Label
	short.Access.Label = like.Label
	return layout.Fit{Preferred: like, Fallback: short}
}

// remarkCols is how wide comments wrap in dv's rows (0: it has none).
func (s *State) remarkCols(dv *diffView, sideBySide bool) int {
	if len(dv.remarks) == 0 {
		return 0
	}
	w := s.editorBody.W
	if sideBySide {
		w = (w - 1) / 2
	}
	return min(max(w-remarkLead, 16), remarkWide)
}

// withRemarks puts dv's comments into rows, each under the last of its
// lines (or the fold that hides it), wrapped to cols.
func (dv *diffView) withRemarks(rows []diff.Row, cols int) []diff.Row {
	under := map[int][]int{} // row → the comments under it
	for k, m := range dv.remarks {
		if m.at.State == anchor.Gone {
			continue
		}
		at, last := -1, m.at.Line+m.at.N-1
		for i, r := range rows {
			n := r.B
			if m.old {
				n = r.A
			}
			if n > last {
				break
			}
			if n >= 0 {
				at = i
			}
		}
		if at >= 0 {
			under[at] = append(under[at], k)
		}
	}
	if len(under) == 0 {
		return rows
	}
	out := make([]diff.Row, 0, len(rows)+remarkRows*len(under))
	for i, r := range rows {
		out = append(out, r)
		for _, k := range under[i] {
			m := dv.remarks[k]
			lines := strings.Split(ansi.Wrap(m.label()+agent.PlainText(m.text, 0), cols, ""), "\n")
			if len(lines) > remarkRows {
				lines = lines[:remarkRows]
				lines[remarkRows-1] = ansi.Truncate(lines[remarkRows-1], cols-2, "") + " …"
			}
			for n, line := range lines {
				out = append(out, diff.Row{Kind: diff.Remark, A: -1, B: -1, N: n, Text: line, JumpB: !m.old, Mark: k})
			}
		}
	}
	return out
}

// label is what stands before a comment's words in the diff.
func (m remark) label() string {
	if m.state == "" {
		return ""
	}
	return strings.ToUpper(m.state[:1]) + m.state[1:] + " · "
}

// remarked reports line i of a side as one a comment is on.
func (dv *diffView) remarked(right bool, i int) bool {
	return i >= 0 && slices.ContainsFunc(dv.remarks, func(m remark) bool {
		return m.at.State != anchor.Gone && m.old != right && i >= m.at.Line && i < m.at.Line+m.at.N
	})
}

// chose reports line i of a side among the lines picked by number.
func (dv *diffView) chose(right bool, i int) bool {
	if dv.chosen == nil || dv.chosen.old == right {
		return false
	}
	line, n := dv.chosen.span()
	return i >= line && i < line+n
}

// rowLine is the line of a side that row r shows (-1: none).
func rowLine(r diff.Row, old bool) int {
	switch {
	case r.Kind == diff.Same, r.Kind == diff.Changed:
	case r.Kind == diff.Removed && old, r.Kind == diff.Added && !old:
	default:
		return -1
	}
	if old {
		return r.A
	}
	return r.B
}

// chooseAt picks the line whose number is at (x, y) in a review diff's
// body, or (extend) all up to it. False: no number is there.
func (s *State) chooseAt(dv *diffView, x, y float64, extend, dragging bool) bool {
	if !dv.reviewing() || !dv.computed {
		return false
	}
	rows := s.diffRows(dv)
	i := int(math.Floor(dv.pos + y))
	if i < 0 || i >= len(rows) {
		return false
	}
	r, col := rows[i], int(math.Floor(x))
	gw, w := dv.numberWidth(), max(s.editorBody.W, 20)
	old := r.Kind == diff.Removed
	if s.sideBySide() {
		half := (w - 1) / 2
		if old = col <= half; !old {
			col -= half + 1
		}
		if !dragging && col >= gw+3 {
			return false
		}
		if old && r.Kind == diff.Same {
			old = false // the same line, as it is now
		}
	} else if !dragging && col >= 2*gw+5 {
		return false
	}
	if extend && dv.chosen != nil {
		old = dv.chosen.old
	}
	line := rowLine(r, old)
	if line < 0 {
		return extend
	}
	s.choose(dv, old, line, extend)
	return true
}

// choose picks line of a side, or (extend) all from the first picked to it.
func (s *State) choose(dv *diffView, old bool, line int, extend bool) {
	if extend && dv.chosen != nil {
		dv.chosen.to = line
		return
	}
	dv.clearPicks() // one thing at a time is picked
	dv.remark = ""
	dv.chosen = &chosenLines{old, line, line}
}

// numberWidth is how many digits dv's line numbers take.
func (dv *diffView) numberWidth() int {
	return max(len(strconv.Itoa(max(len(dv.base.Lines), len(dv.work)))), 3)
}

// chosenKey picks lines of a review with the keyboard: ⇧↓ and ⇧↑ begin and
// extend, the arrows alone then move the pick, Esc drops it.
func (s *State) chosenKey(dv *diffView, k flatte.KeyEvent) bool {
	if !dv.reviewing() || !dv.computed {
		return false
	}
	switch {
	case k.Key == flatte.KeyEscape && k.Mod == 0 && (dv.chosen != nil || dv.remark != ""):
		dv.chosen, dv.remark = nil, ""
		return true
	case (k.Key == flatte.KeyDelete || k.Key == flatte.KeyBackspace) && k.Mod == 0 && dv.remark != "":
		if c := s.comment(dv.remark); c != nil && answered(c) {
			s.removeComment(c.ID)
			return true
		}
		return false
	case k.Key != flatte.KeyUp && k.Key != flatte.KeyDown, k.Mod&^flatte.ModShift != 0, k.Mod == 0 && dv.chosen == nil:
		return false
	}
	rows, extend := s.diffRows(dv), k.Mod == flatte.ModShift
	if dv.chosen == nil {
		for i := max(int(math.Ceil(dv.pos)), 0); i < len(rows); i++ {
			r := rows[i]
			picked := r.Kind != diff.Same && (dv.pickA[r.A] || dv.pickB[r.B])
			if old := r.Kind == diff.Removed; rowLine(r, old) >= 0 && (picked || dv.pickCount() == 0) {
				s.choose(dv, old, rowLine(r, old), false)
				s.showDiffRow(dv, i)
				break
			}
		}
		return true
	}
	at := slices.IndexFunc(rows, func(r diff.Row) bool { return rowLine(r, dv.chosen.old) == dv.chosen.to })
	d := 1
	if k.Key == flatte.KeyUp {
		d = -1
	}
	for i := at + d; at >= 0 && i >= 0 && i < len(rows); i += d {
		old := dv.chosen.old
		if !extend {
			old = rows[i].Kind == diff.Removed
		}
		if line := rowLine(rows[i], old); line >= 0 {
			s.choose(dv, old, line, extend)
			s.showDiffRow(dv, i)
			break
		}
	}
	return true
}

// showDiffRow scrolls dv as little as shows row i.
func (s *State) showDiffRow(dv *diffView, i int) {
	dv.pos = revealSpan(dv.pos, float64(i), float64(i+1), float64(max(s.editorRows, 1)), true)
	s.clampDiff(dv)
}

// aboutLines are the lines a comment on what is picked in dv is on: those
// chosen, else the picked changes' (their new lines, or the old ones when
// they only remove).
func (dv *diffView) aboutLines() (c chosenLines, ok bool) {
	if dv.chosen != nil {
		return *dv.chosen, true
	}
	as, bs := []int(nil), []int(nil)
	for _, h := range dv.hunks() {
		if dv.hunkPicked(h) {
			a, b := opLines(dv.ops[h.from:h.to])
			as, bs = append(as, a...), append(bs, b...)
		}
	}
	switch {
	case len(bs) > 0:
		return chosenLines{false, bs[0], bs[len(bs)-1]}, true
	case len(as) > 0:
		return chosenLines{true, as[0], as[len(as)-1]}, true
	}
	return c, false
}

// anchorComment puts c on n lines at line of t.
func anchorComment(c *restore.Comment, t *anchor.Text, line, n int) {
	c.At, c.Now, c.Fate = t.At(line, n), anchor.Span{Line: line, N: n}, anchor.Untold
	c.Code = nil
	for _, l := range t.Lines(line, line+min(n, maxCode)) {
		if len(l) > maxCodeLine {
			l = strings.ToValidUTF8(l[:maxCodeLine], "") + "…"
		}
		c.Code = append(c.Code, l)
	}
}

// removeComment deletes a comment, or is done with one that was sent, which
// Undo brings back.
func (s *State) removeComment(id string) {
	c := s.comment(id)
	if c == nil {
		return
	}
	s.notice = "Comment deleted"
	switch {
	case c.Body == "":
		s.notice = "Draft deleted"
	case c.Sent:
		s.canUndo(reviewMark{key: acceptedKey(c.Session, c.Path), comment: new(*c)})
		s.notice = "Comment done" + s.undoHint()
	}
	s.dropComments(func(c restore.Comment) bool { return c.ID == id })
}

// dropComments deletes the comments gone reports, wherever they show.
func (s *State) dropComments(gone func(restore.Comment) bool) {
	var on []string
	s.agents.comments = slices.DeleteFunc(s.agents.comments, func(c restore.Comment) bool {
		if !gone(c) {
			return false
		}
		if !slices.Contains(on, c.Session) {
			on = append(on, c.Session)
		}
		return true
	})
	for _, session := range on {
		s.commentsChanged(session)
	}
}

// writtenIn is what the user wrote on session: all of it, or (top) what goes
// with the working tree there, which is all when it worked in no other. It
// is how many of it are not sent, and what deletes it.
func (s *State) writtenIn(session, top string) (unsent int, drop func(*State)) {
	all := true
	if sess := s.agents.sessions[session]; sess != nil && top != "" {
		all = !slices.ContainsFunc(sess.Places, func(p agent.Place) bool { return realPath(p.Top) != realPath(top) })
	}
	var comments []restore.Comment
	for _, c := range s.agents.comments {
		if _, in := within(top, onDisk(s.rootAbs(), c.Path)); c.Session == session && (all || c.Path != "" && in) {
			comments = append(comments, c)
		}
	}
	var messages []restore.Message
	for _, m := range s.agents.messages {
		if all && m.Session == session {
			messages = append(messages, m)
		}
	}
	return restore.CountUnsent(comments, messages), func(s *State) {
		s.agents.messages = slices.DeleteFunc(s.agents.messages, func(m restore.Message) bool { return slices.Contains(messages, m) })
		s.dropComments(func(c restore.Comment) bool {
			return slices.ContainsFunc(comments, func(k restore.Comment) bool { return k.ID == c.ID })
		})
	}
}

// forgetSession takes an ended session off the list, with what the user
// wrote on it.
func (s *State) forgetSession(sess *agent.Session, fx flatte.Effects[State]) {
	unsent, drop := s.writtenIn(sess.ID, "")
	s.confirmUnsent("Remove "+quoteTitle(sess)+" from the list?", "Remove", unsent, func(s *State) {
		delete(s.agents.sessions, sess.ID)
		drop(s)
		s.forgetReviewOf(sess.ID)
		s.dropOpinions(sess.ID)
		s.followTouches()
	}, fx)
}

// confirmUnsent does what takes n comments not sent with it, asking first
// (title) when there are any.
func (s *State) confirmUnsent(title, button string, n int, do func(*State), fx flatte.Effects[State]) {
	if n == 0 {
		do(s)
		return
	}
	flatte.Alert(fx, "comments.unsent", flatte.AlertDialog{
		Title:   title,
		Message: unsentGo(n),
		Buttons: []string{button, "Cancel"},
	}, func(s *State, choice int, err error) {
		switch {
		case err != nil: // no dialogs on this host: never drop them silently
			s.notice = strings.TrimSuffix(unsentGo(n), ".") + ": send or delete " + pluralWord(n, "it", "them") + " first"
		case choice == 0:
			do(s)
		}
	})
}

func unsentGo(n int) string {
	return strconv.Itoa(n) + pluralWord(n, " comment not sent goes with it.", " comments not sent go with it.")
}

// reviewSession is the session whose review is shown ("": none).
func (s *State) reviewSession() string {
	if dv := s.shownDiff(); dv != nil {
		if dv.reviewing() {
			return dv.review
		}
		return ""
	}
	if cl := s.shownChanges(); cl != nil {
		return cl.reviewID()
	}
	return ""
}

// stepComment goes to the next (d 1) or previous (-1) comment of the review
// shown, across files, round at the end.
func (s *State) stepComment(d int, fx flatte.Effects[State]) {
	session := s.reviewSession()
	all := s.commentsOf(session, s.reviewPageOf(session))
	if len(all) == 0 {
		s.notice = "No comments on this review"
		return
	}
	// From the comment shown last, else from the place in view: at is the
	// first comment not before it.
	at, on := 0, false
	if dv := s.shownDiff(); dv != nil {
		if i := slices.IndexFunc(all, func(c restore.Comment) bool { return c.ID == dv.remark }); i >= 0 {
			at, on = i, true
		} else {
			top := s.diffPlace(dv).line - 1
			for i, c := range all {
				if c.Path == dv.path && c.Now.Line < top {
					at = i + 1
				} else if c.Path == dv.path {
					at = i
					break
				}
			}
		}
	} else if it, ok := s.shownChanges().selected(); ok && it.comment != "" {
		at, on = slices.IndexFunc(all, func(c restore.Comment) bool { return c.ID == it.comment }), true
	}
	if on || d < 0 {
		at += d
	}
	s.showComment(all[(at+len(all))%len(all)].ID, false, fx)
}

// showComment goes to where a comment is: its lines in the diff, or its row
// on the page for one on the whole review. edit opens it when it has no
// place to show.
func (s *State) showComment(id string, edit bool, fx flatte.Effects[State]) {
	c := s.comment(id)
	if c == nil {
		return
	}
	cl := s.reviewPageOf(c.Session)
	if c.Path == "" {
		if !edit && cl != nil {
			s.openTab(changesTab(cl.key()), true, fx)
			cl.selectComment(id)
			s.revealChange(cl)
			return
		}
		s.editComment(id)
		return
	}
	shown := s.shownDiff()
	var rev string
	switch {
	case shown != nil && shown.review == c.Session:
		rev = shown.rev
	case cl != nil:
		rev = cl.reviewRev()
	default:
		return
	}
	if shown == nil || shown.path != c.Path || shown.rev != rev {
		s.openDiffTab(c.Path, rev, true, edit, fx) // stepping leaves no tab behind for every file
	}
	if dv := s.diffs[diffKey(c.Path, rev)]; dv != nil {
		dv.review = c.Session
		dv.landing = &commentLanding{id, edit}
		s.landComment(dv)
	}
}

// landComment shows the comment dv was opened for, once it is compared.
func (s *State) landComment(dv *diffView) {
	to := dv.landing
	if to == nil || dv.loading || !dv.computed {
		return
	}
	dv.landing = nil
	i := slices.IndexFunc(dv.remarks, func(m remark) bool { return m.id == to.id })
	if i < 0 {
		return
	}
	m := dv.remarks[i]
	dv.clearPicks()
	dv.chosen, dv.remark = nil, m.id
	for _, r := range s.diffRows(dv) {
		n := r.B
		if m.old {
			n = r.A
		}
		if r.Kind == diff.Fold && n <= m.at.Line && m.at.Line < n+r.N && m.at.State != anchor.Gone {
			s.openFold(dv, r)
			break
		}
	}
	s.jumpToDiffLine(dv, m.at.Line, !m.old)
	if m.at.State == anchor.Gone || len(s.diffRows(dv)) == 0 {
		if to.edit {
			s.editComment(m.id)
			return
		}
		first, _, _ := strings.Cut(m.text, "\n")
		s.notice = "“" + ansi.Truncate(first, 40, "…") + "” is about text that is gone; " + s.chord(mComment) + " opens it"
	}
}

// remarkNodes are the ticks of the comments in view that the agent has.
func (v paneView) remarkNodes(dv *diffView, g bool) []layout.Node {
	if !slices.ContainsFunc(dv.remarks, func(m remark) bool { return m.open }) || dv.loading || dv.err != nil || !dv.computed {
		return nil
	}
	var out []layout.Node
	width := max(v.body.W, 20)
	rows, top := v.state.viewDiffRows(dv), int(dv.pos)
	for k := top; k < min(top+max(v.rows, 1)+1, len(rows)); k++ {
		r := rows[k]
		if r.Kind != diff.Remark || r.N != 0 || !dv.remarks[r.Mark].open {
			continue
		}
		x := 0
		if r.JumpB && v.state.sideBySideAt(v.body.W) {
			x = (width-1)/2 + 1
		}
		y := float64(k) - dv.pos
		if n := v.markNode(idRemarkDone+strconv.Itoa(r.Mark), x, y, y+1, "Done", layout.AccessButton, g); n != nil {
			out = append(out, n)
		}
	}
	return out
}

// remarkMouse is a press on such a tick; the wheel over one is the diff's.
func (s *State) remarkMouse(m *flatte.MouseEvent) bool {
	i, ok := rowOf(m.Target, idRemarkDone)
	if !ok {
		return false
	}
	dv := s.shownDiff()
	if m.Button == flatte.MouseLeft && m.Action == flatte.MousePress && dv != nil && i < len(dv.remarks) {
		s.focus.Select(int(PaneEditor))
		s.removeComment(dv.remarks[i].id)
		return true
	}
	m.Target, m.TargetRect = idEditorBody, s.editorBody
	return false
}
