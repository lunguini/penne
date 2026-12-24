package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/restore"
)

// What the user wrote in reviews is kept until they remove it.

// noted is a workspace with a comment not sent on session a.
func noted(body string) restore.Workspace {
	return restore.Workspace{Sessions: []agent.Session{{ID: "a", Goal: "g"}}, Comments: []restore.Comment{{ID: "1", Session: "a", Body: body}}}
}

// The rest of the workspace's state is gone: removed from the list, or a
// damaged file set aside.
func TestCommentsOfAForgottenWorkspaceComeBack(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	if err := restore.Save(dir, root, noted("not sent yet")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(restore.StoreFile(dir)); err != nil {
		t.Fatal(err)
	}
	s := launch(t, root, stateAt(dir)).State()
	if len(s.agents.comments) != 1 || s.agents.sessions["a"] == nil || !s.toolOn(toolFiles) {
		t.Fatalf("%+v, %+v", s.agents.comments, s.agents.sessions)
	}
}

// A workspace no folder or file opens again takes its comments with it, and
// says so.
func TestRemovingAWorkspaceWithComments(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	id := restore.NewID()
	w := noted("not sent yet")
	w.Name = "Both"
	if err := new(restore.Checkpoint).Save(dir, id, root, w); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root, stateAt(dir))
	d.Send(flatte.MenuEvent{ID: mSwitchWorkspace})
	d.Settle()
	row := slices.IndexFunc(d.State().switcherChoices(), func(i restore.Info) bool { return i.ID == id })
	for i, button := range []int{1, 0} {
		pick(t, d, spaceRowPrefix+strconv.Itoa(row), "Remove from List")
		asked := quitAlert(t, d)
		if asked == nil || !strings.HasPrefix(asked.Message, "1 comment not sent") {
			t.Fatalf("asked %+v (notice %q)", asked, d.State().notice)
		}
		d.Answer(flatte.DialogResult{Button: button})
		d.Settle()
		if left := restore.Unsent(dir, id); left != 1-i {
			t.Fatalf("answer %d: %d left", button, left)
		}
	}
}

// Sessions with comments stay on the list: past newer ones, ended with
// nothing else to show, or first seen outside the workspace.
func TestCommentsKeepTheirSession(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	d := launch(t, root, stateAt(dir))
	s := d.State()
	now := time.Now()
	for i := range 21 {
		id := fmt.Sprintf("s%02d", i)
		s.agents.sessions[id] = &agent.Session{ID: id, State: agent.Done, Goal: "g", Root: s.rootAbs(), Last: now.Add(time.Duration(i) * time.Minute), Files: []string{"x"}}
	}
	s.agents.sessions["empty"] = &agent.Session{ID: "empty", State: agent.Open, Listed: true}
	s.agents.comments = []restore.Comment{{ID: "1", Session: "s00", Body: "not sent yet"}, {ID: "2", Session: "empty", Body: "nor this"}}
	s.commentsChanged("s00")
	s.commentsChanged("empty")
	s.agents.sessions.Observe(nil, s.rootAbs(), now)
	if sess := s.agents.sessions["empty"]; sess == nil || sess.State != agent.Done {
		t.Fatalf("the session went with its end: %+v", sess)
	}
	if !s.keepState() {
		t.Fatal(s.notice)
	}
	s = launch(t, root, stateAt(dir)).State()
	if len(s.agents.comments) != 2 || s.agents.sessions["s00"] == nil || s.agents.sessions["empty"] == nil || len(s.agents.sessions) != 22 {
		t.Fatalf("%d sessions, comments %+v", len(s.agents.sessions), s.agents.comments)
	}
}

// draftAt types text on the change that shows line, and closes the box with
// end.
func draftAt(t *testing.T, d *flatest.Driver[State], line, text string, end flatte.KeyEvent) {
	t.Helper()
	clickText(t, d, line, 0, 0, flatte.MouseLeft, 1)
	d.Send(flatte.MenuEvent{ID: mComment})
	if !d.State().commentBox.open {
		t.Fatalf("no box on %s", line)
	}
	typeText(d, text)
	d.Send(end)
	d.Settle()
}

// boxOn is what the comment box opens with on the change that shows line.
func boxOn(t *testing.T, d *flatest.Driver[State], line string) string {
	t.Helper()
	clickText(t, d, line, 0, 0, flatte.MouseLeft, 1)
	d.Send(flatte.MenuEvent{ID: mComment})
	return d.State().commentBox.text.Value()
}

// What was typed and not kept is a draft where it was typed, however many
// there are and wherever its lines go, until it is kept, emptied or deleted.
func TestCommentDrafts(t *testing.T) {
	t.Parallel()
	d, root, dv := reviewing(t)
	s := d.State()
	escape := key(flatte.KeyEscape)
	draftAt(t, d, "EIGHT", "a long thought", escape)
	draftAt(t, d, "TWO", "another", escape)
	if frame := frameText(d.Frame()); !strings.Contains(frame, "Draft · a long thought") || !strings.Contains(frame, "Draft · another") {
		t.Fatalf("not shown:\n%s", frame)
	}
	if all, unsent := s.commentCount("a"); all != 2 || unsent != 0 {
		t.Fatalf("%d, %d to send", all, unsent)
	}
	text := readFile(t, root, "a.txt")
	rewrite(t, d, root, "a.txt", strings.Replace(text, "seven\n", "seven\nmore\n", 1))
	if got := boxOn(t, d, "EIGHT"); got != "a long thought" {
		t.Fatalf("the box has %q", got)
	}
	d.Send(flatte.MenuEvent{ID: mComment}) // kept: it is the comment now
	if got := s.agents.comments; len(got) != 2 || got[0].Body != "a long thought" || got[0].Draft != "" {
		t.Fatalf("kept %+v", got)
	}

	// An edit not saved leaves the comment as it was, for sending too.
	s.editComment(s.agents.comments[0].ID)
	typeText(d, " more")
	d.Send(escape)
	if c := s.agents.comments[0]; c.Body != "a long thought" || c.Draft != "a long thought more" || commentState(&c) != "edit not saved" {
		t.Fatalf("edited %+v", c)
	}
	s.editComment(s.agents.comments[0].ID)
	if got := s.commentBox.text.Value(); got != "a long thought more" {
		t.Fatalf("the edit is lost: %q", got)
	}
	s.commentBox.text.SetValue("a long thought")
	d.Send(escape)
	if c := s.agents.comments[0]; c.Draft != "" {
		t.Fatalf("no edit, yet %+v", c)
	}

	// Emptied, a draft is gone.
	if got := boxOn(t, d, "TWO"); got != "another" {
		t.Fatalf("the box has %q", got)
	}
	s.commentBox.text.SetValue(" ")
	d.Send(escape)
	if len(s.agents.comments) != 1 || len(dv.remarks) != 1 {
		t.Fatalf("left %+v", s.agents.comments)
	}
}

// Penne quits, or dies after its last save, while a comment is typed.
func TestCommentTypedAtQuit(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	d, root := reviewPage(t, reviewFiles, reviewEdits, stateAt(dir))
	d.Send(flatte.MenuEvent{ID: mComment})
	typeText(d, "a long thought")
	d.Advance(autosaveEvery)
	d.Settle()
	kept := func() []restore.Comment { return launch(t, root, stateAt(dir)).State().agents.comments }
	if got := kept(); len(got) != 1 || got[0].Draft != "a long thought" {
		t.Fatalf("after a crash %+v", got)
	}
	if s := d.State(); !s.commentBox.open || len(s.agents.comments) != 0 {
		t.Fatal("saving changed what is shown")
	}
	typeText(d, "!")
	d.Send(flatte.QuitRequest{})
	d.Settle()
	if !d.Quit() {
		t.Fatal("did not quit")
	}
	if got := kept(); len(got) != 1 || got[0].Draft != "a long thought!" {
		t.Fatalf("after quitting %+v", got)
	}
}

// A message the user changed is kept as they left it: past other comments, a
// restart, or its comments' deletion, until it is sent or begun anew.
func TestAChangedMessageIsKept(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	d, root := reviewPage(t, reviewFiles, reviewEdits, stateAt(dir))
	s := d.State()
	open := func() string {
		d.Send(flatte.MenuEvent{ID: mSendComments})
		waitFor(t, d, "the message", func(s *State) bool { return s.send.open })
		return s.send.text.Value()
	}
	note := func(text string) {
		d.Send(flatte.MenuEvent{ID: mComment})
		typeText(d, text)
		d.Send(flatte.MenuEvent{ID: mComment})
	}
	note("first")
	open()
	d.Send(key(flatte.KeyEscape))
	if len(s.agents.messages) != 0 {
		t.Fatalf("one nobody changed is kept: %+v", s.agents.messages)
	}
	open()
	typeText(d, "Hello. ")
	want := "Hello. Review comment:\n\nfirst"
	if !s.keepState() { // while it is typed
		t.Fatal(s.notice)
	}
	if got := launch(t, root, stateAt(dir)).State().messageOf("a"); got == nil || got.Text != want {
		t.Fatalf("after a restart %+v", got)
	}
	d.Send(key(flatte.KeyEscape))
	note("second")
	if got := open(); got != want {
		t.Fatalf("the message is %q", got)
	}
	if frame := frameText(d.Frame()); s.send.left != 1 || !strings.Contains(frame, "Start Over") {
		t.Fatalf("%d not in it:\n%s", s.send.left, frame)
	}
	d.Send(key(flatte.KeyEscape))

	for len(s.agents.comments) > 0 {
		s.removeComment(s.agents.comments[0].ID)
	}
	clickText(t, d, "Send Message…", 0, 0, flatte.MouseLeft, 1)
	waitFor(t, d, "the message", func(s *State) bool { return s.send.open })
	if got := s.send.text.Value(); got != want {
		t.Fatalf("with its comments deleted %q", got)
	}
	d.Send(key(flatte.KeyEscape))
	note("third")
	open()
	clickText(t, d, "Start Over", 0, 0, flatte.MouseLeft, 1)
	if got := s.send.text.Value(); got != "Review comment:\n\nthird" {
		t.Fatalf("begun anew %q", got)
	}
	d.Send(key(flatte.KeyEscape))
	if len(s.agents.messages) != 0 {
		t.Fatalf("left %+v", s.agents.messages)
	}
}

// Taking a session off the list, by its menu or its ✕, asks about what was
// written on it, once and with how much; then it is gone from the diff too.
func TestForgettingASessionWithComments(t *testing.T) {
	t.Parallel()
	d, _, dv := reviewing(t)
	s := d.State()
	noteOn(t, d, "EIGHT", "use a constant")
	noteOn(t, d, "TWO", "why shout?")
	s.agents.sessions["a"].State = agent.Done
	d.Send(flatte.MenuEvent{ID: actForget + actSep + "a"})
	if asked := quitAlert(t, d); asked == nil || asked.Message != "2 comments not sent go with it." {
		t.Fatalf("asked %+v", asked)
	}
	d.Answer(flatte.DialogResult{Button: 1})
	if len(s.agents.comments) != 2 || s.agents.sessions["a"] == nil {
		t.Fatal("cancelled, and gone")
	}
	s.agents.comments[0].Sent = true
	d.Frame()
	clickTarget(t, d, agentForgetPrefix+"a")
	if asked := quitAlert(t, d); asked == nil || asked.Message != "1 comment not sent goes with it." {
		t.Fatalf("asked %+v", asked)
	}
	d.Answer(flatte.DialogResult{Button: 0})
	if len(s.agents.comments) != 0 || len(dv.remarks) != 0 || s.agents.sessions["a"] != nil {
		t.Fatalf("left %+v, %+v", s.agents.comments, dv.remarks)
	}

	s.agents.sessions["b"] = &agent.Session{ID: "b", State: agent.Done}
	d.Send(flatte.MenuEvent{ID: actForget + actSep + "b"})
	if s.agents.sessions["b"] != nil || quitAlert(t, d) != nil {
		t.Fatal("asked about nothing")
	}
}

// A removed worktree takes the comments on its files, which its question
// says; those on the session's other work stay.
func TestCommentsOfARemovedWorktree(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t, map[string]string{"a.txt": "a\n"}, nil)
	tree := filepath.Join(realPath(t.TempDir()), "wt")
	gitIn(t, root, "worktree", "add", "-q", "-b", "work", tree)
	d := launch(t, root)
	d.Resize(160, 50)
	s := d.State()
	s.agents.sessions["a"] = &agent.Session{ID: "a", State: agent.Done, Goal: "g", Cwd: tree, Places: []agent.Place{{Top: tree}, {Top: realPath(root)}}}
	s.agents.comments = []restore.Comment{
		{ID: "1", Session: "a", Path: filepath.Join(tree, "b.txt"), Body: "there"},
		{ID: "2", Session: "a", Path: "a.txt", Body: "here"},
		{ID: "3", Session: "a", Body: "all of it"},
	}
	s.commentsChanged("a")
	d.Send(flatte.MenuEvent{ID: actReviewAgent + actSep + "a\x00" + tree})
	waitFor(t, d, "the worktree's changes", func(s *State) bool { cl := s.shownChanges(); return cl != nil && cl.loaded })
	d.Frame()
	clickTarget(t, d, idChangesCleanup)
	waitFor(t, d, "the question", func(*State) bool { _, ok := d.Dialog(); return ok })
	if asked := quitAlert(t, d); !strings.HasSuffix(asked.Message, "\n\n1 comment not sent goes with it.") {
		t.Fatalf("asked %q", asked.Message)
	}
	d.Answer(flatte.DialogResult{Button: 0})
	waitFor(t, d, "its removal", func(s *State) bool { return len(s.agents.comments) == 2 })
	if s.comment("1") != nil {
		t.Fatalf("left %+v", s.agents.comments)
	}
}

// What Penne types never answers or runs anything: not while the agent is
// starting, nor several lines, or a tab, where they are keys.
func TestTypingForTheUserIsRefused(t *testing.T) {
	t.Parallel()
	d, _, _ := reviewing(t)
	s := d.State()
	noteOn(t, d, "EIGHT", "use a constant")
	tm, q := reviewTerminal(t, d)
	tm.feed([]byte("\x1b[?2004h")) // the shell's prompt takes pastes too
	sess := s.agents.sessions["a"]
	s.agents.installed = true
	sess.State = agent.Starting // as resumeSession leaves it
	d.Send(flatte.MenuEvent{ID: mSendComments})
	waitFor(t, d, "the message", func(s *State) bool { return s.send.open })
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModSuper})
	if status, _ := s.sendStatus(); s.agents.comments[0].Sent || status != "It is starting: wait for its prompt." {
		t.Fatalf("sent %v, %q", s.agents.comments[0].Sent, status)
	}
	d.Send(key(flatte.KeyEscape))
	typed := func(text string) bool {
		return s.typeToAgent(sess, func(string, bool) string { return text }, flatte.Effects[State]{})
	}
	if typed("x") || !strings.HasSuffix(s.notice, "is starting: wait for its prompt") {
		t.Fatalf("notice %q", s.notice)
	}
	sess.State = agent.Idle
	tm.feed([]byte("\x1b[?2004l"))
	for _, text := range []string{"a\nb", "a\r"} {
		if typed(text) {
			t.Fatalf("typed %q as keys", text)
		}
	}
	if !typed("a\tb.") {
		t.Fatal(s.notice)
	}
	if got := readQueue(q, "."); got != "a b." {
		t.Fatalf("typed %q", got)
	}
}

// A session in zmx says it can be opened only when it can, and drawing it
// says nothing else.
func TestSessionInZmxWithoutZmx(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.terms.zmxMissingSaid = false
	sess := &agent.Session{ID: "a", Goal: "g", State: agent.Idle, Zmx: "work"}
	s.agents.sessions = agent.Sessions{"a": sess}
	for path, want := range map[string]string{"": "runs outside Penne", "/bin/zmx": "click to open it"} {
		s.deps.zmxPath = func() string { return path }
		row := s.agentRow(sess, false).(layout.Col)
		if !strings.Contains(row.Tooltip, want) || s.canAttach(sess) != (path != "") || s.notice != "" {
			t.Errorf("zmx %q: tooltip %q, notice %q", path, row.Tooltip, s.notice)
		}
	}
}

// In a sentence a session is called as in its row, on one line, else by its
// agent.
func TestQuoteTitle(t *testing.T) {
	t.Parallel()
	if got := quoteTitle(&agent.Session{}); got != "Claude Code" {
		t.Errorf("no title: %q", got)
	}
	for title, want := range map[string]string{"": "“x”", "Fix\nit": "“Fix it”", strings.Repeat("a", 80): "“" + strings.Repeat("a", 59) + "…”"} {
		if got := quoteTitle(&agent.Session{Name: title, Cwd: "/x"}); got != want {
			t.Errorf("%q: %q, want %q", title, got, want)
		}
	}
}

// The review of a session taken off the list stays open: a comment written
// there brings the session back, which keeps it.
func TestCommentOnAForgottenSession(t *testing.T) {
	t.Parallel()
	d, _, _ := reviewing(t)
	s := d.State()
	s.agents.sessions["a"].State = agent.Done
	d.Send(flatte.MenuEvent{ID: actForget + actSep + "a"})
	if s.agents.sessions["a"] != nil {
		t.Fatal("not forgotten")
	}
	noteOn(t, d, "EIGHT", "one more thing")
	if w := s.snapshot(); len(w.Comments) != 1 || len(w.Sessions) != 1 {
		t.Fatalf("not kept: %+v, %+v", w.Comments, w.Sessions)
	}
}
