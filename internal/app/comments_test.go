package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/anchor"
	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/term"
)

// reviewTerminal gives session a a terminal whose input goes to the
// returned queue, the review still shown and with the keyboard.
func reviewTerminal(t *testing.T, d *flatest.Driver[State]) (*terminal, *term.Queue) {
	t.Helper()
	s := d.State()
	tm, q := withTerminal(t, d)
	tm.id = 7
	s.agents.sessions["a"].Terminal = "7"
	s.activatePane(0)
	s.focus.Select(int(PaneEditor))
	d.Frame()
	return tm, q
}

// noteOn comments text on the change that shows line.
func noteOn(t *testing.T, d *flatest.Driver[State], line, text string) *restore.Comment {
	t.Helper()
	s := d.State()
	n := len(s.agents.comments)
	clickText(t, d, line, 0, 0, flatte.MouseLeft, 1)
	d.Send(flatte.MenuEvent{ID: mComment})
	typeText(d, text)
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModSuper})
	d.Settle()
	if len(s.agents.comments) != n+1 {
		t.Fatalf("no comment %q was kept:\n%s", text, frameText(d.Frame()))
	}
	return &s.agents.comments[n]
}

func backToPage(t *testing.T, d *flatest.Driver[State]) *changeList {
	t.Helper()
	s := d.State()
	cl := s.reviewPageOf("a")
	s.openTab(changesTab(cl.key()), true, flatte.Effects[State]{})
	s.focus.Select(int(PaneEditor))
	d.Frame()
	return cl
}

func rewrite(t *testing.T, d *flatest.Driver[State], root, path, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, path), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	dv := d.State().shownDiff()
	at := dv.opsVersion
	d.Advance(checkEvery)
	waitFor(t, d, "the diff of the new text", func(*State) bool { return dv.opsVersion != at })
	d.Frame()
}

// Two comments are written with the keyboard, shown under their lines,
// reworded, listed, and sent as one message without Enter.
func TestReviewCommentsFromWritingToSending(t *testing.T) {
	t.Parallel()
	d, _, dv := reviewing(t)
	s := d.State()
	tm, q := reviewTerminal(t, d)
	s.agents.sessions["a"].State = agent.Idle

	c := noteOn(t, d, "EIGHT", "use a constant")
	if c.Path != "a.txt" || c.Old || c.Now != (anchor.Span{Line: 7, N: 1}) || c.Sent {
		t.Fatalf("kept %+v", c)
	}
	first := noteOn(t, d, "TWO", "why shout?")
	if frame := frameText(d.Frame()); !strings.Contains(frame, "use a constant") || !strings.Contains(frame, "why shout?") || strings.Count(frame, "•") != 2 {
		t.Fatalf("not in the diff:\n%s", frame)
	}

	// The comment just kept is the current one: the same key opens it.
	d.Send(flatte.MenuEvent{ID: mComment})
	if !s.commentBox.open || s.commentBox.c.ID != first.ID {
		t.Fatalf("the comment did not open: %+v", s.commentBox.c)
	}
	typeText(d, " and")
	d.Send(key(flatte.KeyEnter))
	typeText(d, "why here?")
	d.Send(flatte.MenuEvent{ID: mComment}) // the menu's chord keeps it too
	if got := s.agents.comments[1].Body; got != "why shout? and\nwhy here?" {
		t.Fatalf("body %q", got)
	}

	backToPage(t, d)
	frame := frameText(d.Frame())
	for _, want := range []string{"Send 2 Comments…", "Comments", "a.txt:2", "a.txt:8", "why shout?"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("no %q on the page:\n%s", want, frame)
		}
	}
	d.Send(flatte.MenuEvent{ID: mComment}) // no line in view: the whole review
	typeText(d, "good start")
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModCtrl})

	clickText(t, d, "Send 3 Comments…", 0, 0, flatte.MouseLeft, 1)
	waitFor(t, d, "the message", func(s *State) bool { return s.send.open })
	want := "Review comments:\n\n1. good start\n\n2. @a.txt#L2\nwhy shout? and\nwhy here?\n\n3. @a.txt#L8\nuse a constant"
	if got := s.send.text.Value(); got != want {
		t.Fatalf("message %q", got)
	}
	go2 := flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModSuper}
	d.Send(go2) // no bracketed paste: a line break would be Enter
	if !s.send.open {
		t.Fatal("several lines went to a terminal that takes them as Enter")
	}
	tm.feed([]byte("\x1b[?2004h"))
	d.Send(go2)
	if got := readQueue(q, "\x1b[201~"); strings.ReplaceAll(got, "\r", "\n") != "\x1b[200~"+want+"\x1b[201~" {
		t.Fatalf("typed %q", got)
	}
	for _, c := range s.agents.comments {
		if !c.Sent {
			t.Fatalf("not marked sent: %+v", c)
		}
	}
	if s.send.open || dv.remarks[0].state != "sent" {
		t.Fatalf("after sending: %+v", dv.remarks)
	}
}

// Lines are picked by their numbers, with the pointer or the keyboard, and
// commented on, removed ones too.
func TestReviewCommentOnLines(t *testing.T) {
	t.Parallel()
	d, _, dv := reviewing(t)
	s := d.State()
	x, y := textAt(t, d, "EIGHT")
	d.Send(click(x-4, y)) // its number
	if dv.chosen == nil || *dv.chosen != (chosenLines{false, 7, 7}) || dv.pickCount() != 0 {
		t.Fatalf("chosen %+v", dv.chosen)
	}
	if !strings.Contains(frameText(d.Frame()), "Line 8 picked") {
		t.Fatalf("the strip does not say so:\n%s", frameText(d.Frame()))
	}
	drag := click(x-4, y+2)
	drag.Action = flatte.MouseMotion
	d.Send(drag)
	drag.Action = flatte.MouseRelease
	d.Send(drag)
	if line, n := dv.chosen.span(); line != 7 || n != 3 {
		t.Fatalf("dragged to %+v", dv.chosen)
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyUp, Mod: flatte.ModShift})
	d.Send(flatte.MenuEvent{ID: mComment})
	typeText(d, "both")
	d.Send(key(flatte.KeyTab))
	d.Send(key(flatte.KeyEnter)) // the button
	if got := s.agents.comments; len(got) != 1 || got[0].Now != (anchor.Span{Line: 7, N: 2}) || !slices.Equal(got[0].Code, []string{"EIGHT", "nine"}) {
		t.Fatalf("kept %+v", got)
	}

	x, y = textAt(t, d, "two")
	d.Send(click(x-4, y))
	if dv.chosen == nil || !dv.chosen.old {
		t.Fatalf("the old side: %+v", dv.chosen)
	}
	d.Send(flatte.MenuEvent{ID: mComment})
	typeText(d, "it was fine")
	d.Send(key(flatte.KeyEscape))
	if got := s.agents.comments; len(got) != 2 || got[1].Body != "" || got[1].Draft != "it was fine" {
		t.Fatalf("Esc left %+v", got)
	}
	d.Send(click(x-4, y))
	d.Send(flatte.MenuEvent{ID: mComment})
	if s.commentBox.text.Value() != "it was fine" {
		t.Fatalf("what was typed is lost: %q", s.commentBox.text.Value())
	}
	d.Send(flatte.MenuEvent{ID: mComment})
	msg := s.commentsMessage([]messageItem{{c: s.agents.comments[1]}}, agent.Claude, s.rootAbs())
	if want := "Review comment:\n\n@a.txt, as it was before the change:\n```\ntwo\n```\nit was fine"; msg != want {
		t.Fatalf("message %q", msg)
	}
}

// Comments follow their lines as the file changes; one whose lines were
// rewritten says so where they are, and one whose text is gone is listed
// with no line.
func TestReviewCommentsFollowTheFile(t *testing.T) {
	t.Parallel()
	d, root, dv := reviewing(t)
	s := d.State()
	noteOn(t, d, "EIGHT", "use a constant")
	noteOn(t, d, "TWO", "why shout?")
	s.agents.comments[0].Sent = true

	text := strings.NewReplacer("two", "TWO", "eight", "EIGHT").Replace(reviewBefore)
	rewrite(t, d, root, "a.txt", "zero\n"+text)
	if got := s.agents.comments; got[0].Now != (anchor.Span{Line: 8, N: 1}) || got[1].Now != (anchor.Span{Line: 2, N: 1}) {
		t.Fatalf("moved to %+v and %+v", got[0].Now, got[1].Now)
	}
	rewrite(t, d, root, "a.txt", "zero\n"+strings.Replace(text, "EIGHT", "VIII", 1))
	if got := s.agents.comments[0]; got.Now.State != anchor.Changed || commentState(&got) != "changed since sent" {
		t.Fatalf("rewritten: %+v", got.Now)
	}
	if frame := frameText(d.Frame()); !strings.Contains(frame, "Changed since sent · use a constant") {
		t.Fatalf("the diff does not say so:\n%s", frame)
	}
	rewrite(t, d, root, "a.txt", "zero\n")
	if got := s.agents.comments[1]; commentState(&got) != "text gone" {
		t.Fatalf("gone: %+v", got.Now)
	}
	if frame := frameText(d.Frame()); strings.Contains(frame, "why shout?") {
		t.Fatalf("a comment on a line it is not about:\n%s", frame)
	}
	if len(dv.remarks) != 2 {
		t.Fatal("a comment was dropped")
	}
	msg := s.commentsMessage([]messageItem{{c: s.agents.comments[1]}}, agent.Codex, root)
	if !strings.Contains(msg, "a.txt, about text that is not there now:\n```\nTWO\n```\nwhy shout?") {
		t.Fatalf("message %q", msg)
	}
	// Resolving is the user's.
	d.Send(flatte.MenuEvent{ID: mNextComment})
	s.editComment(s.agents.comments[0].ID)
	if !strings.Contains(frameText(d.Frame()), "Resolve") {
		t.Fatalf("no way to resolve:\n%s", frameText(d.Frame()))
	}
	clickText(t, d, "Resolve", 0, 0, flatte.MouseLeft, 1)
	if len(s.agents.comments) != 1 || s.agents.comments[0].Body != "why shout?" {
		t.Fatalf("left %+v", s.agents.comments)
	}
}

// The next comment is in another file, and round.
func TestStepComments(t *testing.T) {
	t.Parallel()
	d, _ := reviewPage(t, reviewFiles, reviewEdits)
	s := d.State()
	open := func(path string) {
		cl := backToPage(t, d)
		cl.selectPath(path)
		d.Send(key(flatte.KeyEnter))
		waitReview(t, d, path)
		d.Frame()
	}
	open("d.go")
	noteOn(t, d, "var d = 2", "on d")
	open("b.go")
	noteOn(t, d, "return 10", "on b")
	next := flatte.MenuEvent{ID: mNextComment}
	for _, want := range []string{"d.go", "b.go", "d.go"} {
		d.Send(next)
		dv := waitReview(t, d, want)
		if c := s.comment(dv.remark); c == nil || c.Path != want {
			t.Fatalf("at %s: on %+v", want, c)
		}
	}
	d.Send(flatte.MenuEvent{ID: mPrevComment})
	waitReview(t, d, "b.go")
	cl := backToPage(t, d)
	if len(cl.noted) != 2 || s.comment(cl.noted[0]).Path != "b.go" {
		t.Fatalf("not in the page's order: %v", cl.noted)
	}
	// The walk through changes takes no notice of them.
	d.Send(nextKey)
	waitFor(t, d, "a change", func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.computed && dv.pickCount() > 0 })
}

// Files that are not as usual: long, deleted, renamed, in a worktree.
func TestCommentsOnOddFiles(t *testing.T) {
	t.Parallel()
	long := numbered(6000, nil)
	files := map[string]string{"long.txt": long, "gone.txt": "a\nb\n", "old.txt": "one\ntwo\nthree\n"}
	edits := map[string]string{"long.txt": numbered(6000, map[int]string{5000: "CHANGED"}), "gone.txt": "a\nb\n", "old.txt": "one\ntwo\nTHREE\n"}
	d, root := reviewPage(t, files, edits)
	s := d.State()
	show := func(path string) {
		cl := backToPage(t, d)
		clickText(t, d, "Refresh", 0, 0, flatte.MouseLeft, 1)
		waitFor(t, d, path+" listed", func(*State) bool {
			return slices.ContainsFunc(cl.rows, func(r changeRow) bool { return r.path == path })
		})
		cl.selectPath(path)
		d.Send(key(flatte.KeyEnter))
		waitReview(t, d, path)
		d.Frame()
	}
	show("long.txt")
	noteOn(t, d, "CHANGED", "long")
	show("old.txt")
	noteOn(t, d, "THREE", "renamed")

	if err := os.Remove(filepath.Join(root, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "old.txt"), filepath.Join(root, "new.txt")); err != nil {
		t.Fatal(err)
	}
	show("gone.txt")
	d.Send(flatte.MenuEvent{ID: mComment})
	typeText(d, "keep it")
	d.Send(flatte.MenuEvent{ID: mComment})
	show("old.txt")
	states := map[string]string{}
	for _, c := range s.agents.comments {
		states[c.Body] = commentState(&c) + "/" + commentPlace(&c, c.Path)
	}
	want := map[string]string{"long": "/long.txt:5000", "renamed": "text gone/old.txt", "keep it": "/gone.txt, old lines 1–2"}
	for body, w := range want {
		if states[body] != w {
			t.Errorf("%s: %q, want %q", body, states[body], w)
		}
	}
	backToPage(t, d)
	d.Send(flatte.MenuEvent{ID: mSendComments})
	waitFor(t, d, "the message", func(s *State) bool { return s.send.open })
	msg := s.send.text.Value()
	for _, part := range []string{"@long.txt#L5000", "gone.txt, as it was before the change:\n```\na\nb\n```\nkeep it", "old.txt, about text that is not there now:\n```\nTHREE\n```\nrenamed"} {
		if !strings.Contains(msg, part) {
			t.Errorf("no %q in %q", part, msg)
		}
	}
	if strings.Contains(msg, "@gone.txt") {
		t.Errorf("mentions a file that is not there: %q", msg)
	}
}

// A finished session in a worktree of its own: its files are outside the
// workspace, and its comments can be copied, or sent once it is resumed.
func TestCommentsInAWorktree(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t, map[string]string{"a.txt": "a\n"}, nil)
	tree := filepath.Join(realPath(t.TempDir()), "wt")
	gitIn(t, root, "worktree", "add", "-q", "-b", "work", tree)
	if err := os.WriteFile(filepath.Join(tree, "b.txt"), []byte("bee\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root)
	d.Resize(160, 50)
	s := d.State()
	s.agents.sessions["a"] = &agent.Session{ID: "a", State: agent.Done, Cwd: tree}
	d.Send(flatte.MenuEvent{ID: actReviewAgent + actSep + "a\x00" + tree})
	waitFor(t, d, "the worktree's changes", func(s *State) bool { cl := s.shownChanges(); return cl != nil && cl.loaded })
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "a diff", func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.computed })
	d.Frame()
	noteOn(t, d, "bee", "a bee?")
	backToPage(t, d)
	if frame := frameText(d.Frame()); !strings.Contains(frame, "b.txt:1") || strings.Contains(frame, "wt/b.txt:1") {
		t.Fatalf("named otherwise than its file:\n%s", frame)
	}
	d.Send(flatte.MenuEvent{ID: mSendComments})
	waitFor(t, d, "the message", func(s *State) bool { return s.send.open })
	if frame := frameText(d.Frame()); !strings.Contains(frame, "The session has ended.") || !strings.Contains(frame, "Resume Session") {
		t.Fatalf("what can be done is not said:\n%s", frame)
	}
	d.Send(key(flatte.KeyTab))
	d.Send(key(flatte.KeyEnter))
	if got := d.Clipboard(); got != "Review comment:\n\n@b.txt#L1\na bee?" {
		t.Fatalf("copied %q", got)
	}
	if s.agents.comments[0].Sent {
		t.Fatal("copying is not sending")
	}
}

// What the sheet says of a session follows it, and text the user changed is
// there again when the sheet is.
func TestSendSheetFollowsTheSession(t *testing.T) {
	t.Parallel()
	d, _, _ := reviewing(t)
	s := d.State()
	noteOn(t, d, "EIGHT", "use a constant")
	open := func() {
		d.Send(flatte.MenuEvent{ID: mSendComments})
		waitFor(t, d, "the message", func(s *State) bool { return s.send.open })
	}
	open()
	if _, can := s.sendStatus(); can || !strings.Contains(frameText(d.Frame()), "outside Penne") {
		t.Fatalf("a session elsewhere:\n%s", frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyEscape))
	tm, q := reviewTerminal(t, d)
	tm.feed([]byte("\x1b[?2004h"))
	open()
	if got := s.send.text.Value(); !strings.Contains(got, "@a.txt#L8:\n```\nEIGHT\n```") {
		t.Fatalf("the agent is working, so the line may move: %q", got)
	}
	sess := s.agents.sessions["a"]
	for state, want := range map[agent.State]struct {
		says string
		can  bool
	}{
		agent.Working:         {"It is working", true},
		agent.NeedsPermission: {"asks for a permission", false},
		agent.Done:            {"has ended", false},
		agent.Idle:            {"", true},
	} {
		sess.State = state
		if status, can := s.sendStatus(); can != want.can || !strings.Contains(status, want.says) {
			t.Errorf("%v: %q, %v", state, status, can)
		}
	}
	sess.State = agent.NeedsPermission
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModSuper})
	if !s.send.open {
		t.Fatal("answered a permission")
	}
	typeText(d, "\x07 Thanks")
	d.Send(key(flatte.KeyEscape))
	open()
	if got := s.send.text.Value(); !strings.Contains(got, "Thanks") {
		t.Fatalf("the changed message is lost: %q", got)
	}
	sess.State = agent.Idle
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModSuper})
	if got := readQueue(q, "\x1b[201~"); !strings.HasPrefix(got, "\x1b[200~ThanksReview comment:") || strings.ContainsRune(got, '\x07') {
		t.Fatalf("typed %q", got)
	}
}

// Of a message the user changed, a comment was sent only when its own words
// or its own entry are in it still; when that cannot be told, it was not.
func TestSaidTellsCommentsApart(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	on := func(path, body string, line int) messageItem {
		c := restore.Comment{ID: body + path, Path: path, Body: body, Now: anchor.Span{Line: line, N: 1}}
		if line < 0 {
			c.Now.State, c.Code = anchor.Gone, []string{"x"}
		}
		return messageItem{c: c, file: anchor.Read(nil)}
	}
	items := []messageItem{on("", "good start", 0), on("a.txt", "no", 1), on("a.txt", "use a constant\nplease", 7), on("a.txt", "rename", 11), on("b.txt", "rename", 11), on("c.txt", "old one", -1), on("c.txt", "old two", -1)}
	made := s.commentsMessage(items, agent.Claude, s.rootAbs())
	cut := func(parts ...string) string {
		out := made
		for _, p := range parts {
			if !strings.Contains(out, p) {
				t.Fatalf("no %q in %q", p, out)
			}
			out = strings.Replace(out, p, "", 1)
		}
		return out
	}
	gone := ", about text that is not there now:\n```\nx\n```\n"
	for _, c := range []struct {
		name, text string
		not        []int // the items not sent
	}{
		{"as written", made, nil},
		{"a preface added", "Now, no hurry.\n" + made, nil},
		{"one of three on a file", cut("3. @a.txt#L8\nuse a constant\nplease\n\n"), []int{2}},
		{"a short one, its word used elsewhere", "There is no hurry.\n" + cut("2. @a.txt#L2\nno\n\n"), []int{1}},
		{"one of two with the same words", cut("4. @a.txt#L12\nrename\n\n"), []int{3}},
		{"reworded under its place", strings.Replace(made, "use a constant\nplease", "name it", 1), nil},
		{"the whole review's reworded", strings.Replace(made, "good start", "nice", 1), []int{0}},
		{"one of two at one place, the other renumbered", strings.Replace(cut("6. @c.txt"+gone+"old one\n\n"), "7. ", "6. ", 1), []int{5}},
		{"two at one place reworded", strings.NewReplacer("old one", "A", "old two", "B").Replace(made), []int{5, 6}},
		{"written anew", "See a.txt, b.txt and c.txt.", []int{0, 1, 2, 3, 4, 5, 6}},
	} {
		var not []int
		for i, it := range items {
			if !it.said(c.text, made) {
				not = append(not, i)
			}
		}
		if !slices.Equal(not, c.not) {
			t.Errorf("%s: not sent %v, want %v", c.name, not, c.not)
		}
	}
}

// Comments come back after a restart, and outlive their review.
func TestReviewCommentsSurviveARestart(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	d, root := reviewPage(t, reviewFiles, reviewEdits, stateAt(dir))
	s := d.State()
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "a diff", func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.computed })
	d.Send(flatte.MenuEvent{ID: mComment})
	typeText(d, "keep me")
	d.Send(flatte.MenuEvent{ID: mComment})
	s.agents.sessions["a"].Root = s.rootAbs()
	want := slices.Clone(s.agents.comments)
	if !s.keepState() {
		t.Fatal(s.notice)
	}
	s = launch(t, root, stateAt(dir)).State()
	if len(want) != 1 || len(s.agents.comments) != 1 || s.agents.comments[0].Body != "keep me" || s.agents.comments[0].At != want[0].At {
		t.Fatalf("came back as %+v, was %+v", s.agents.comments, want)
	}
	s.forgetReviewOf("a") // its marks go, not what the user wrote
	if len(s.agents.comments) != 1 {
		t.Fatal("the comment went with the review")
	}
}

// At narrow widths the heading keeps one short way to the comments, and the
// diff's comments wrap under their own side.
func TestCommentsNarrowAndWide(t *testing.T) {
	t.Parallel()
	d, _ := reviewPage(t, reviewFiles, reviewEdits)
	s := d.State()
	d.Send(key(flatte.KeyHome))
	d.Send(nextKey)
	waitReview(t, d, "b.go")
	d.Frame()
	noteOn(t, d, "return 10", "Why ten? The limit is in the settings: read it from there, so that the two cannot differ.")
	s.setTool(toolFiles, false)
	s.setTool(toolAgents, false)
	d.Resize(200, 40)
	d.Frame()
	wide := frameText(d.Frame())
	x, y := textAt(t, d, "Why ten?")
	cx, cy := textAt(t, d, "return 10")
	if !s.sideBySide() || y <= cy || x < cx-40 || x < 100 {
		t.Fatalf("not under the new side (%d, %d):\n%s", x, y, wide)
	}
	d.Resize(60, 40)
	d.Frame()
	if frame := frameText(d.Frame()); !strings.Contains(frame, "cannot differ.") {
		t.Fatalf("cut:\n%s", frame)
	}
	backToPage(t, d)
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "Send 1") || !strings.Contains(frame, "b.go:3") {
		t.Fatalf("narrow page:\n%s", frame)
	}
	clickText(t, d, "b.go:3", 0, 0, flatte.MouseLeft, 1)
	waitReview(t, d, "b.go")
	d.Send(flatte.MenuEvent{ID: mComment})
	if frame := frameText(d.Frame()); !strings.Contains(frame, "Save") || !strings.Contains(frame, "Delete") {
		t.Fatalf("narrow editor:\n%s", frame)
	}
}

// commentedReview is the design snapshot's diff: comments in it, one being
// written.
func commentedReview(t *testing.T) *State {
	t.Helper()
	d, _ := reviewPage(t, reviewFiles, reviewEdits)
	s := d.State()
	d.Send(key(flatte.KeyHome))
	d.Send(nextKey)
	waitReview(t, d, "b.go")
	d.Frame()
	noteOn(t, d, "return 10", "Why ten? The limit is in the settings: read it from there, so that the two cannot differ.")
	s.agents.comments[0].Sent = true
	s.commentsChanged("a")
	d.Frame()
	s.editComment(s.agents.comments[0].ID)
	typeText(d, " Or say why.")
	d.Send(key(flatte.KeyEscape))
	d.Frame()
	clickText(t, d, "g(1, 2)", 0, 0, flatte.MouseLeft, 1)
	d.Send(flatte.MenuEvent{ID: mComment})
	typeText(d, "Name these two")
	return s
}

// commentedPage is the design snapshot's page with its comments and the
// message they make.
func commentedPage(t *testing.T) *State {
	t.Helper()
	d, _ := reviewPage(t, reviewFiles, reviewEdits)
	s := d.State()
	tm, _ := reviewTerminal(t, d)
	tm.feed([]byte("\x1b[?2004h"))
	d.Send(key(flatte.KeyHome))
	d.Send(nextKey)
	waitReview(t, d, "b.go")
	d.Frame()
	noteOn(t, d, "return 10", "Why ten? The limit is in the settings.")
	backToPage(t, d)
	d.Send(flatte.MenuEvent{ID: mComment})
	typeText(d, "Good direction, smaller steps please")
	d.Send(flatte.MenuEvent{ID: mComment})
	d.Send(flatte.MenuEvent{ID: mSendComments})
	waitFor(t, d, "the message", func(s *State) bool { return s.send.open })
	typeText(d, "Thanks! ")
	d.Send(key(flatte.KeyEscape))
	d.Send(flatte.MenuEvent{ID: mComment})
	typeText(d, "Add a test")
	d.Send(flatte.MenuEvent{ID: mComment})
	s.commentOn(restore.Comment{Session: "a"}, chosenLines{})
	typeText(d, "Is the name right?")
	d.Send(key(flatte.KeyEscape))
	d.Send(flatte.MenuEvent{ID: mSendComments})
	waitFor(t, d, "the message", func(s *State) bool { return s.send.open })
	return s
}

// Twenty comments add nothing to speak of to a frame of a long diff.
func BenchmarkCommentedDiff(b *testing.B) {
	s := testState(b, b.TempDir())
	var lines []string
	for i := range 20_000 {
		lines = append(lines, fmt.Sprint("line ", i))
	}
	dv := &diffView{path: "a.go", rev: sessionRev("a", "HEAD"), review: "a", computed: true, work: lines}
	dv.base.Lines = slices.Clone(lines)
	s.diffs[diffKey(dv.path, dv.rev)] = dv
	for i := range 20 {
		c := restore.Comment{ID: fmt.Sprint(i), Session: "a", Path: "a.go", Body: "why?"}
		anchorComment(&c, dv.side(false), i*900, 3)
		s.agents.comments = append(s.agents.comments, c)
	}
	b.Run("place", func(b *testing.B) {
		for b.Loop() {
			s.placeComments(dv)
		}
	})
}
