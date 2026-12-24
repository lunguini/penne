package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/restore"
)

// The round fixture: the session has changed four files; none was opened.
var roundFiles = map[string]string{"a.txt": numbered(60, nil), "b.txt": numbered(60, nil), "c.txt": numbered(60, nil), "d.txt": numbered(60, nil)}

func inFirstRound(t *testing.T, options ...testOption) *liveAgent {
	t.Helper()
	a := follow(t, gitWorkspace(t, roundFiles, nil), options...)
	a.start()
	a.report("UserPromptSubmit")
	a.edit("a.txt", numbered(60, map[int]string{5: "FIVE", 30: "THIRTY"}))
	a.edit("c.txt", numbered(60, map[int]string{5: "FIVE", 30: "THIRTY"}))
	a.edit("d.txt", numbered(60, map[int]string{5: "FIVE"}))
	a.report("Stop")
	a.page()
	return a
}

// read waits for the page to have what the session wrote.
func (a *liveAgent) read() *changeList {
	a.t.Helper()
	cl := a.d.State().reviewPageOf("a")
	waitFor(a.t, a.d, "the page read again", func(s *State) bool {
		return !cl.listing && !cl.symbolsReading && cl.reviews != nil && s.notReviewed(cl, false).unread == 0
	})
	return cl
}

func (a *liveAgent) wantLeft(want string) {
	a.t.Helper()
	cl := a.read()
	if got := a.d.State().reviewLeft(cl); got != want {
		a.t.Fatalf("the heading says %q, want %q\n%s", got, want, frameText(a.d.Frame()))
	}
}

// rowsInOrder are the page's files in order, with its groups' titles.
func rowsInOrder(cl *changeList) string {
	var out []string
	for _, it := range cl.items {
		if it.group && it.head != "" {
			out = append(out, it.head+":")
		}
		if it.isFile() {
			out = append(out, strings.TrimSuffix(it.path, ".txt"))
		}
	}
	return strings.Join(out, " ")
}

func TestARequestBeginsARound(t *testing.T) {
	t.Parallel()
	a := inFirstRound(t)
	s := a.d.State()
	a.wantLeft("5 changes left")
	if s.inRound("a") {
		t.Fatal("the first round is no later one")
	}
	a.report("UserPromptSubmit", "prompt", "/compact") // no request of the user's
	if s.inRound("a") {
		t.Fatal("a command began a round")
	}
	a.report("UserPromptSubmit", "prompt", "Louder")
	a.wantLeft("5 changes left")

	// While it works what is new is marked, and each row stays where it is.
	a.edit("d.txt", numbered(60, map[int]string{5: "FIVE", 40: "FORTY"}))
	a.edit("b.txt", numbered(60, map[int]string{9: "NINE"}))
	a.wantLeft("2 new since your last request, 5 left from before")
	cl := s.reviewPageOf("a")
	if got := rowsInOrder(cl); got != "a c d b" {
		t.Fatalf("while it works: %s", got)
	}
	wantIn(t, a.d, "◆ 1 new")
	a.report("Stop")
	a.wantLeft("2 new since your last request, 5 left from before")
	if got := rowsInOrder(cl); got != "New: b d Docs: a c" {
		t.Fatalf("when it is ready: %s\n%s", got, frameText(a.d.Frame()))
	}

	// The walk goes to what is new first, then to what was left.
	a.d.Send(nextKey)
	dv := waitReview(t, a.d, "b.txt")
	dv.clearPicks()
	dv.at = 0
	wantIn(t, a.d, "◆ 1 new since your last request · 0 of 1 accepted")
	dv.pickChange(0)
	for _, k := range []flatte.KeyEvent{acceptKey, nextKey} {
		a.d.Send(k)
		want := map[flatte.KeyEvent]string{acceptKey: "d.txt FORTY", nextKey: "a.txt FIVE"}[k]
		path, line, _ := strings.Cut(want, " ")
		if got := pickedText(waitReview(t, a.d, path)); got != line {
			t.Fatalf("goes to %q, want %q", got, want)
		}
	}
	a.wantLeft("6 changes left") // d.txt was looked at and left

	// The next one: nothing is new again, and rows go back to their order.
	a.report("UserPromptSubmit", "prompt", "Quieter")
	a.wantLeft("6 changes left")
	if got := rowsInOrder(cl); got != "a b c d" {
		t.Fatalf("a new round: %s", got)
	}
}

// With the page closed a round begins from the files as they are, read for
// it; in a review nobody began it does not.
func TestARoundBeginsWithThePageClosed(t *testing.T) {
	t.Parallel()
	a := inFirstRound(t)
	s := a.d.State()
	close := func() {
		for key := range s.changes {
			s.closeTab(changesTab(key), a.fx)
		}
		a.d.Settle()
		if s.reviewPageOf("a") != nil {
			t.Fatal("the page is still there")
		}
	}
	close()
	a.report("UserPromptSubmit", "prompt", "Louder")
	if len(s.changes) != 0 || s.inRound("a") {
		t.Fatal("a review nobody began has a round")
	}
	a.page()
	a.d.Send(nextKey)
	waitReview(t, a.d, "a.txt")
	a.d.Send(acceptKey)
	close()
	a.report("UserPromptSubmit", "prompt", "Louder still")
	waitFor(t, a.d, "the round", func(s *State) bool { return s.inRound("a") && len(s.changes) == 0 })
	a.edit("b.txt", numbered(60, map[int]string{9: "NINE"}))
	a.report("Stop")
	a.page()
	a.wantLeft("1 new since your last request, 4 left from before")
}

// A round goes on after a restart; what was looked at since it began is new
// no more.
func TestARoundOverARestart(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	a := inFirstRound(t, stateAt(state))
	a.report("UserPromptSubmit", "prompt", "Louder")
	a.edit("b.txt", numbered(60, map[int]string{9: "NINE"}))
	a.edit("d.txt", numbered(60, map[int]string{5: "FIVE", 40: "FORTY"}))
	a.report("Stop")
	a.read()
	a.d.State().writeState(a.fx)
	a.d.Settle()
	a.d.Close()
	b := follow(t, a.root, stateAt(state))
	waitFor(t, b.d, "the state", func(s *State) bool { return s.restore.loaded })
	b.page()
	b.wantLeft("2 new since your last request, 5 left from before")
	if got := rowsInOrder(b.d.State().reviewPageOf("a")); got != "New: b d Docs: a c" {
		t.Fatalf("after a restart: %s", got)
	}
}

// A file the agent renamed is no new one, a commit makes nothing new, and a
// file put back takes its changes with it.
func TestARoundFollowsNamesAndCommits(t *testing.T) {
	t.Parallel()
	a := inFirstRound(t)
	a.report("UserPromptSubmit", "prompt", "Move it")
	a.ran("mv", "c.txt", "z.txt")
	a.git("commit", "-qam", "Shout")
	a.report("Stop")
	cl := a.read()
	waitFor(t, a.d, "the new name", func(*State) bool { return cl.rowOf("z.txt") >= 0 })
	a.wantLeft("5 changes left")
	a.edit("z.txt", numbered(60, map[int]string{5: "FIVE", 30: "THIRTY", 50: "FIFTY"}))
	a.wantLeft("1 new since your last request, 5 left from before")
	a.edit("d.txt", roundFiles["d.txt"])
	a.wantLeft("1 new since your last request, 4 left from before")
}

// What was looked at in the round is new no more once the look is over.
func TestALookInARoundCounts(t *testing.T) {
	t.Parallel()
	a := inFirstRound(t)
	s := a.d.State()
	a.report("UserPromptSubmit", "prompt", "Louder")
	a.edit("b.txt", numbered(60, map[int]string{9: "NINE"}))
	a.report("Stop")
	a.read()
	a.d.Send(nextKey)
	dv := waitReview(t, a.d, "b.txt")
	a.d.Send(key(flatte.KeyDown))
	a.wantLeft("1 new since your last request, 5 left from before")
	s.endLook(dv)
	a.wantLeft("6 changes left")
}

// sendAll types the comments not sent into the prompt of the session, which
// reports them when the user presses Enter there.
func (a *liveAgent) sendAll() {
	a.t.Helper()
	s := a.d.State()
	backToPage(a.t, a.d)
	a.d.Send(flatte.MenuEvent{ID: mSendComments})
	waitFor(a.t, a.d, "the message", func(s *State) bool { return s.send.open })
	a.d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModSuper})
	if s.send.open {
		a.t.Fatalf("not sent:\n%s", frameText(a.d.Frame()))
	}
	a.report("UserPromptSubmit", "prompt", "Review comments: …")
}

// commentAt comments on the change of path that shows line.
func (a *liveAgent) commentAt(path, line, text string) {
	a.t.Helper()
	s := a.d.State()
	cl := backToPage(a.t, a.d)
	s.openChange(cl, cl.rowOf(path), a.fx)
	waitReview(a.t, a.d, path)
	a.d.Frame()
	noteOn(a.t, a.d, line, text)
}

// answers are the rows of Your comments: place, what became of it.
func (a *liveAgent) answers() string {
	a.t.Helper()
	cl, s := a.read(), a.d.State()
	var out []string
	for _, id := range cl.noted[:cl.sent] {
		c := s.comment(id)
		out = append(out, commentPlace(c, c.Path)+" "+commentAnswer(c, s.atWork("a")))
	}
	return strings.Join(out, "\n")
}

// wantAnswers waits for them, open diffs looking at the disk now and then.
func (a *liveAgent) wantAnswers(want string) {
	a.t.Helper()
	got := ""
	for range 40 {
		if got = a.answers(); got == want {
			return
		}
		tick(a.d)
	}
	a.t.Fatalf("the answers:\n%s\nwant:\n%s", got, want)
}

// commented is a session given five comments: one on lines each will keep,
// change, take out, or leave, and one on removed lines.
func commented(t *testing.T, options ...testOption) *liveAgent {
	t.Helper()
	a := inFirstRound(t, options...)
	tm, _ := reviewTerminal(t, a.d)
	tm.feed([]byte("\x1b[?2004h"))
	a.write("d.txt", strings.Replace(numbered(60, map[int]string{5: "FIVE"}), "line 50\n", "", 1))
	a.edit("d.txt", strings.Replace(numbered(60, map[int]string{5: "FIVE"}), "line 50\n", "", 1))
	a.report("Stop")
	a.read()
	a.commentAt("a.txt", "FIVE", "why five?")
	a.commentAt("a.txt", "THIRTY", "why thirty?")
	a.commentAt("c.txt", "THIRTY", "not this one")
	a.commentAt("d.txt", "line 50", "who needs it gone?")
	a.sendAll()
	return a
}

func TestCommentsAreAnswered(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	a := commented(t, stateAt(state))
	s := a.d.State()
	if r := s.agents.rounds["a"]; !r.Sent || r.Typed {
		t.Fatalf("the round is %+v", r)
	}
	want := "a.txt:5 nothing changed yet\na.txt:30 nothing changed yet\nc.txt:30 nothing changed yet\nd.txt, old line 50 nothing changed yet"
	a.wantAnswers(want)
	a.edit("a.txt", "zero\n"+numbered(60, map[int]string{5: "5", 30: "THIRTY"}))
	a.edit("c.txt", strings.Replace(numbered(60, map[int]string{5: "FIVE"}), "line 30\n", "", 1))
	a.edit("d.txt", numbered(60, map[int]string{5: "FIVE"}))
	a.report("Stop")
	want = "a.txt:6 changed\na.txt:31 nothing changed here\nc.txt gone\nd.txt, old line 50 changed"
	a.wantAnswers(want)
	cl := s.reviewPageOf("a")
	backToPage(t, a.d)
	if frame := frameText(a.d.Frame()); !strings.Contains(frame, "YOUR COMMENTS") || strings.Index(frame, "YOUR COMMENTS") > strings.Index(frame, "NEW ──") || !strings.Contains(frame, "new since your comments, ") {
		t.Fatalf("the page:\n%s", frame)
	}

	// A press shows the change at its place.
	clickTarget(t, a.d, changeCommentPrefix+"0")
	dv := waitReview(t, a.d, "a.txt")
	if s.commentBox.open || dv.remark != cl.noted[0] {
		t.Fatalf("not at the comment: %+v", dv.remark)
	}
	wantIn(t, a.d, "Changed since sent · why five?")

	// Done: in the diff by its tick, on the page by its own or the keyboard.
	clickTarget(t, a.d, idRemarkDone+"0")
	if s.notice != "Comment done"+s.undoHint() || cl.sent != 3 {
		t.Fatalf("%d left, says %q", cl.sent, s.notice)
	}
	a.d.Send(flatte.MenuEvent{ID: mUndo})
	if cl.sent != 4 {
		t.Fatalf("Undo left %d: %q", cl.sent, s.notice)
	}
	backToPage(t, a.d)
	clickTarget(t, a.d, changeCommentPrefix+"0"+commentDone)
	cl.selectComment(cl.noted[0])
	a.d.Send(key(flatte.KeyDelete))
	want = "c.txt gone\nd.txt, old line 50 changed"
	a.wantAnswers(want)

	// Those left open go along into the next round, and over a restart.
	a.commentAt("a.txt", "zero", "why this?")
	a.sendAll()
	want = "a.txt:1 nothing changed yet\n" + want
	a.wantAnswers(want)
	if left, _ := s.roundLeft(cl); left != "" {
		t.Fatalf("new already: %q", left)
	}
	a.report("Stop")
	a.read()
	s.writeState(a.fx)
	a.d.Settle()
	a.d.Close()
	b := follow(t, a.root, stateAt(state))
	waitFor(t, b.d, "the state", func(s *State) bool { return s.restore.loaded })
	b.page()
	b.wantAnswers(strings.Replace(want, "changed yet", "changed here", 1))
}

// The comment follows a renamed file, stays with one put back or deleted, and
// a commit changes nothing at its place.
func TestAnswersWhateverBecomesOfTheFile(t *testing.T) {
	t.Parallel()
	a := commented(t)
	a.git("commit", "-qam", "Shout")
	a.ran("mv", "c.txt", "z.txt")
	a.edit("a.txt", roundFiles["a.txt"])
	a.ran("rm", "d.txt")
	a.report("Stop")
	cl := a.read()
	waitFor(t, a.d, "the new name", func(*State) bool { return cl.rowOf("z.txt") >= 0 })
	a.wantAnswers("d.txt, old line 50 changed\nz.txt:30 nothing changed here\na.txt:5 changed\na.txt:30 changed")
}

// Comments of a branch's review stay where they are listed.
func TestABranchReviewHasNoRounds(t *testing.T) {
	t.Parallel()
	c := restore.Comment{Session: restore.BranchReviewID("refs/heads/topic"), Path: "a.txt", Sent: true}
	if answered(&c) {
		t.Fatal("a branch answers")
	}
	s := State{}
	s.startRound(c.Session, restore.Round{Sent: true}, flatte.Effects[State]{})
	if s.inRound(c.Session) {
		t.Fatal("a branch's review is in a round")
	}
}

// The cart fixture: what the session made of three files, and what it made of
// them after the comments.
var (
	cartFiles = map[string]string{
		"cart.go":      "package shop\n\ntype Cart struct{ items []Item }\n\nfunc (c *Cart) Add(i Item) {\n\tc.items = append(c.items, i)\n}\n\nfunc (c *Cart) Len() int { return len(c.items) }\n",
		"price.go":     "package shop\n\nfunc Total(c *Cart) int {\n\tsum := 0\n\tfor _, i := range c.items {\n\t\tsum += i.Price\n\t}\n\treturn sum\n}\n",
		"store.go":     "package shop\n\nfunc Save(c *Cart) error {\n\treturn write(c)\n}\n",
		"cart_test.go": "package shop\n\nvar tested = 1\n",
	}
	cartFirst = map[string]string{
		"cart.go":      "package shop\n\ntype Cart struct{ items []Item }\n\nfunc (c *Cart) Add(i Item) {\n\tif i.Count == 0 {\n\t\treturn\n\t}\n\tc.items = append(c.items, i)\n}\n\nfunc (c *Cart) Len() int { return len(c.items) }\n",
		"price.go":     "package shop\n\nfunc Total(c *Cart) int {\n\tsum := 0\n\tfor _, i := range c.items {\n\t\tsum += i.Price * i.Count\n\t}\n\tif sum > 5000 {\n\t\tsum = sum * 90 / 100\n\t}\n\treturn sum\n}\n",
		"store.go":     "package shop\n\nfunc Save(c *Cart) error {\n\tlog.Println(\"saving\", c)\n\treturn write(c)\n}\n",
		"cart_test.go": "package shop\n\nvar tested = 2\n",
	}
	cartSecond = map[string]string{
		"price.go":    "package shop\n\nfunc Total(c *Cart) int {\n\tsum := 0\n\tfor _, i := range c.items {\n\t\tsum += i.Price * i.Count\n\t}\n\treturn discounted(sum)\n}\n",
		"discount.go": "package shop\n\nconst (\n\tdiscountFrom = 5000\n\tdiscountPart = 10\n)\n\nfunc discounted(sum int) int {\n\tif sum <= discountFrom {\n\t\treturn sum\n\t}\n\treturn sum - sum/discountPart\n}\n",
		"store.go":    "package shop\n\nfunc Save(c *Cart) error {\n\treturn write(c)\n}\n",
	}
)

// secondRound is the page after the session answered three comments.
func secondRound(t *testing.T) *liveAgent {
	t.Helper()
	a := follow(t, gitWorkspace(t, cartFiles, nil))
	a.start()
	a.report("UserPromptSubmit", "prompt", "Count how many of each item are in the cart, and take 10% off large orders")
	for _, path := range []string{"cart.go", "price.go", "store.go", "cart_test.go"} {
		a.edit(path, cartFirst[path])
	}
	a.report("Stop", "last_assistant_message", "Items have a count now, and orders over 50 get 10% off.")
	a.page()
	tm, _ := reviewTerminal(t, a.d)
	tm.feed([]byte("\x1b[?2004h"))
	a.commentAt("price.go", "sum > 5000", "Name these numbers")
	a.commentAt("store.go", "saving", "Do not log what people buy")
	a.commentAt("cart.go", "i.Count == 0", "What if it is negative?")
	a.sendAll()
	for _, path := range []string{"price.go", "discount.go", "store.go"} {
		a.edit(path, cartSecond[path])
	}
	a.report("Stop", "last_assistant_message", "The discount has names now, in discount.go, and nothing is logged.")
	a.read()
	backToPage(t, a.d)
	return a
}

func secondRoundPage(t *testing.T) *State {
	s := secondRound(t).d.State()
	s.terms.open = false
	return s
}

// secondRoundDiff is the diff at the comment whose place changed.
func secondRoundDiff(t *testing.T) *State {
	a := secondRound(t)
	clickTarget(t, a.d, changeCommentPrefix+"0")
	waitReview(t, a.d, "price.go")
	return a.d.State()
}

// The page of a second round reads at every width, and by keyboard.
func TestSecondRoundPage(t *testing.T) {
	t.Parallel()
	a := secondRound(t)
	s := a.d.State()
	a.wantAnswers("price.go:6–8 changed\ncart.go:6–8 nothing changed here\nstore.go gone")
	if got := rowsInOrder(s.reviewPageOf("a")); !strings.HasPrefix(got, "Your comments: Look at: ") && !strings.HasPrefix(got, "Your comments: New: discount.go price.go") {
		t.Fatalf("the page has %s", got)
	}
	s.setTool(toolFiles, false)
	s.setTool(toolAgents, false)
	for _, w := range []int{50, 80, 200} {
		a.d.Resize(w, 45)
		a.d.Frame()
		for _, want := range []string{"cart.go:6", "nothing changed", "changed", "gone", "◆ 1 new", " new"} {
			wantIn(t, a.d, want)
		}
	}
	a.d.Send(key(flatte.KeyHome))
	cl := s.reviewPageOf("a")
	cl.selectComment(cl.noted[0])
	a.d.Send(key(flatte.KeyEnter))
	dv := waitReview(t, a.d, "price.go")
	if dv.remark != cl.noted[0] {
		t.Fatalf("Enter shows %q", dv.remark)
	}
	a.d.Send(key(flatte.KeyBackspace))
	if cl.sent != 2 || !strings.HasPrefix(s.notice, "Comment done") {
		t.Fatalf("%d comments left: %q", cl.sent, s.notice)
	}
}

// While the agent works a file it adds goes after the others, and the rows in
// view stay in view as others above them grow.
func TestThePageDoesNotJumpWhileTheAgentWorks(t *testing.T) {
	t.Parallel()
	a := inFirstRound(t)
	s := a.d.State()
	for _, n := range strings.Split("fghijklmnopqrstuvwxyz", "") {
		a.edit(n+".go", "package a\n\nvar "+n+" = 1\n")
	}
	a.report("Stop")
	a.d.Resize(170, 24)
	a.report("UserPromptSubmit", "prompt", "Go on")
	cl := a.read()
	a.d.Frame()
	cl.scroll.at = 30
	a.d.Frame()
	at := func(text string) int { _, y := textAt(t, a.d, text); return y }
	was := at("+ var t")
	a.edit("e.go", "package a\n\nvar e = 1\n")
	a.edit("g.go", "package a\n\nvar g = 1\nvar gg = 2\nvar ggg = 3\n")
	a.wantLeft("2 new since your last request, 25 left from before")
	a.d.Frame()
	if now := at("+ var t"); now != was {
		t.Fatalf("the row went from line %d to %d\n%s", was, now, frameText(a.d.Frame()))
	}
	if got := rowsInOrder(cl); !strings.HasPrefix(got, "f.go g.go h.go") || !strings.Contains(got, "z.go e.go Docs:") {
		t.Fatalf("while it works: %s", got)
	}
	if s.reviewPageOf("a") != cl {
		t.Fatal("another page")
	}
}
