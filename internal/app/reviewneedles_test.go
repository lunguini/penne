package app

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/needles"
)

// The fixture: a_test.go has a test that now skips, b.go drops an error, c.go
// silences the checker, d.go does with a reason, e.go has a debugging stop,
// and f.go is only changed.
var (
	findFiles = map[string]string{
		"a_test.go": "package a\n\nfunc TestA(t *testing.T) {\n\twork()\n}\n",
		"b.go":      "package a\n\nfunc b() error {\n\tif err := save(); err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}\n",
		"c.go":      "package a\n\nfunc c() {}\n",
		"d.go":      "package a\n\nfunc d() {}\n",
		"e.go":      "package a\n\nfunc e() {\n\twork()\n}\n",
		"f.go":      "package a\n\nvar f = 1\n",
	}
	findEdits = map[string]string{
		"a_test.go": "package a\n\nfunc TestA(t *testing.T) {\n\tt.Skip(\"later\")\n\twork()\n}\n",
		"b.go":      "package a\n\nfunc b() error {\n\t_ = save()\n\treturn nil\n}\n",
		"c.go":      "package a\n\nfunc c() {} //nolint:revive\n",
		"d.go":      "package a\n\nfunc d() {} //nolint:revive // the old clients call it by this name\n",
		"e.go":      "package a\n\nfunc e() {\n\truntime.Breakpoint()\n\twork()\n}\n",
		"f.go":      "package a\n\nvar f = 2\n",
	}
)

func findsPage(t *testing.T, options ...testOption) (*flatest.Driver[State], string, *changeList) {
	t.Helper()
	d, root := reviewPage(t, findFiles, findEdits, options...)
	return d, root, findsRead(t, d)
}

// findsRead waits for the shown page's files to be looked at.
func findsRead(t *testing.T, d *flatest.Driver[State]) *changeList {
	t.Helper()
	waitFor(t, d, "what to look at", func(s *State) bool {
		cl := s.shownChanges()
		return cl != nil && cl.reviews != nil && !cl.listing && !cl.symbolsReading && !cl.needles.out && cl.needles.of != nil
	})
	return d.State().shownChanges()
}

// findRows are the rows of the group, as the page has them.
func findRows(cl *changeList) []string {
	var out []string
	for _, it := range cl.items {
		if it.needle == "" {
			break
		}
		name := cl.itemName(it)
		if f := cl.needleOf(it.needle); f != nil {
			name = f.path + ":" + strconv.Itoa(f.StartLine)
		}
		out = append(out, name)
	}
	return out
}

func wantFinds(t *testing.T, cl *changeList, want ...string) {
	t.Helper()
	if got := findRows(cl); !slices.Equal(got, want) {
		t.Fatalf("to look at %q, want %q", got, want)
	}
}

const reasonedRow = "1 silenced checker with a reason"

var allFinds = []string{"a_test.go:4", "b.go:4", "c.go:3", "e.go:4", reasonedRow}

func findNamed(t *testing.T, cl *changeList, path string) *finding {
	t.Helper()
	for _, fs := range [][]finding{cl.needles.open, cl.needles.reasoned} {
		for i := range fs {
			if fs[i].path == path {
				return &fs[i]
			}
		}
	}
	t.Fatalf("nothing to look at in %s", path)
	return nil
}

func TestReviewListsWhatToLookAt(t *testing.T) {
	t.Parallel()
	d, _, cl := findsPage(t)
	wantFinds(t, cl, allFinds...)
	text := frameText(d.Frame())
	last := -1
	for _, w := range []string{"LOOK AT", "TestA now skips unconditionally", "a_test.go:4", "b.go:4", "The checker was silenced", "e.go:4", reasonedRow, "TESTS"} {
		at := strings.Index(text, w)
		if at < last || at < 0 {
			t.Fatalf("%q is missing or out of order:\n%s", w, text)
		}
		last = at
	}
	// Nobody chose yet: still the first file to judge.
	if it, _ := cl.selected(); it.path != "b.go" {
		t.Fatalf("selected %+v", it)
	}
	// The fold opens by keyboard and closes by mouse.
	d.Send(key(flatte.KeyUp))
	if it, _ := cl.selected(); it.needle != needlesReasoned {
		t.Fatalf("selected %+v", it)
	}
	d.Send(key(flatte.KeyRight))
	wantFinds(t, cl, append(slices.Clone(allFinds), "d.go:3")...)
	d.Send(key(flatte.KeyLeft))
	wantFinds(t, cl, allFinds...)
	clickTarget(t, d, needlePrefix+"4")
	wantFinds(t, cl, append(slices.Clone(allFinds), "d.go:3")...)
	clickTarget(t, d, needlePrefix+"4")
	wantFinds(t, cl, allFinds...)
	for _, w := range []int{50, 80, 200} {
		d.Resize(w, 40)
		if text := frameText(d.Frame()); !strings.Contains(text, "TestA now skips") {
			t.Fatalf("at %d columns:\n%s", w, text)
		}
	}
}

func TestReviewWithNothingToLookAtSaysNothing(t *testing.T) {
	t.Parallel()
	d, _ := reviewPage(t, reviewFiles, reviewEdits)
	cl := findsRead(t, d)
	wantFinds(t, cl)
	if text := frameText(d.Frame()); strings.Contains(text, "LOOK AT") || strings.Contains(text, "problem") {
		t.Fatalf("it claims something:\n%s", text)
	}
}

// findsRepo has the fixture's edits on a branch, topic.
func findsRepo(t *testing.T) string {
	t.Helper()
	root := commitRepo(t, findFiles, nil)
	gitIn(t, root, "switch", "-q", "-c", "topic")
	for p, text := range findEdits {
		putFile(t, filepath.Join(root, p), text)
	}
	gitIn(t, root, "commit", "-qam", "Work")
	gitIn(t, root, "switch", "-q", "main")
	return root
}

func TestBranchReviewListsWhatToLookAt(t *testing.T) {
	t.Parallel()
	root := findsRepo(t)
	d := launchBranch(t, root)
	openBranch(t, d, "refs/heads/topic")
	cl := findsRead(t, d)
	wantFinds(t, cl, allFinds...)
	clickTarget(t, d, needlePrefix+"3")
	dv := waitReview(t, d, "e.go")
	if got := pickedText(dv); !strings.Contains(got, "Breakpoint") {
		t.Fatalf("picked %q", got)
	}
}

// Enter and a press go to the line, its change picked, marked in the gutter
// and told over the diff.
func TestAFindingOpensItsLine(t *testing.T) {
	t.Parallel()
	d, root, cl := findsPage(t)
	d.Send(key(flatte.KeyHome))
	d.Send(key(flatte.KeyEnter))
	dv := waitReview(t, d, "a_test.go")
	if got := pickedText(dv); !strings.Contains(got, "t.Skip") {
		t.Fatalf("picked %q", got)
	}
	text := frameText(d.Frame())
	if !strings.Contains(text, "4!") || !strings.Contains(text, "TestA now skips unconditionally") {
		t.Fatalf("the diff:\n%s", text)
	}
	for _, unified := range []bool{false, true} { // the mark's place is the mark's cell
		d.State().diffUnified = unified
		d.Send(key(flatte.KeyUp))
		frame := d.Frame()
		lines := strings.Split(frameText(frame), "\n")
		r, ok := d.State().rects[idNeedleMark+"0"]
		if !ok || r.Y >= len(lines) || []rune(lines[r.Y])[r.X] != '!' {
			t.Fatalf("unified %v: the mark is not at %+v:\n%s", unified, r, frameText(frame))
		}
	}
	clickTarget(t, d, idNeedleMark+"0") // the line's number is under it
	if dv.chosen == nil && dv.pickCount() == 0 {
		t.Fatal("a press on the mark is lost")
	}
	openReviewPage(t, d, root)
	if it, _ := cl.selected(); it.needle != findNamed(t, cl, "a_test.go").id() {
		t.Fatalf("back on the page, selected %+v", it)
	}
}

// The strip has the finding's words whole, above its buttons where they do not
// fit beside them.
func TestTheStripTellsAFindingWhole(t *testing.T) {
	t.Parallel()
	d, _, cl := findsPage(t)
	clickTarget(t, d, needlePrefix+"3")
	waitReview(t, d, "e.go")
	says := findNamed(t, cl, "e.go").says()
	for _, w := range []int{60, 100, 200} {
		d.Resize(w, 40)
		d.Frame()
		d.Send(key(flatte.KeyUp))
		text := frameText(d.Frame())
		r, accept := d.State().rects[idReviewBar], d.State().rects[idReviewAccept]
		lines := strings.Split(text, "\n")
		var words []string
		for _, line := range lines[r.Y : r.Y+r.H] {
			words = append(words, strings.TrimSpace(string([]rune(line)[r.X:min(r.X+r.W, len([]rune(line)))])))
		}
		got := strings.Join(words, " ")
		if !strings.Contains(got, says) || !strings.Contains(got, "Accept") || accept.X+accept.W > r.X+r.W {
			t.Errorf("%d columns: the strip %+v says %q", w, r, got)
		}
		if one := r.H == 1; one != (w == 200) || accept.Y != r.Y+r.H-1 {
			t.Errorf("%d columns: %d lines, the buttons at %+v", w, r.H, accept)
		}
	}
}

func TestWhatToLookAtFollowsTheText(t *testing.T) {
	t.Parallel()
	runs := make(chan []string, 100)
	d, root, cl := findsPage(t, func(d *deps) {
		find := d.findNeedles
		d.findNeedles = func(ctx context.Context, m *needles.Memory, files []needles.InputFile, b needles.Budget) needles.Report {
			var names []string
			for _, f := range files {
				names = append(names, f.Path)
			}
			runs <- names
			return find(ctx, m, files, b)
		}
	})
	for len(runs) > 0 {
		<-runs
	}
	// Read again with nothing changed, it is not looked at again.
	openReviewPage(t, d, root)
	findsRead(t, d)
	if len(runs) != 0 {
		t.Fatalf("looked again at %q", <-runs)
	}
	putFile(t, filepath.Join(root, "e.go"), "package a\n\n// One more\n// and one more.\nfunc e() {\n\truntime.Breakpoint()\n\twork()\n}\n")
	putFile(t, filepath.Join(root, "b.go"), findFiles["b.go"]+"\nvar more = 1\n")
	openReviewPage(t, d, root)
	waitFor(t, d, "the new texts", func(*State) bool { return slices.Contains(findRows(cl), "e.go:6") })
	wantFinds(t, cl, "a_test.go:4", "c.go:3", "e.go:6", reasonedRow)
}

// The page has its files, and shows, before they are looked at, which is a
// job of its own off the loop.
func TestLookingIsNotInThePagesWay(t *testing.T) {
	t.Parallel()
	var d *flatest.Driver[State]
	looked := false
	d = launchBranch(t, findsRepo(t), func(p *deps) {
		p.findNeedles = func(context.Context, *needles.Memory, []needles.InputFile, needles.Budget) needles.Report {
			cl := d.State().shownChanges()
			looked = cl != nil && cl.loaded && !cl.symbolsReading && len(cl.reviews) == len(findEdits) && strings.Contains(frameText(d.Frame()), "changes left")
			return needles.Report{}
		}
	})
	openBranch(t, d, "refs/heads/topic")
	if cl := findsRead(t, d); !looked {
		t.Fatal("the files were looked at before the page showed")
	} else {
		wantFinds(t, cl)
	}
}

func TestDismissingAFinding(t *testing.T) {
	t.Parallel()
	state := withState(t)
	d, root, cl := findsPage(t, stateAt(state))
	s := d.State()
	clickTarget(t, d, needlePrefix+"1"+needleDismiss)
	wantFinds(t, cl, "a_test.go:4", "c.go:3", "e.go:4", reasonedRow)
	d.Send(flatte.MenuEvent{ID: mUndo})
	wantFinds(t, cl, allFinds...)
	d.Send(key(flatte.KeyHome))
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyDelete))
	wantFinds(t, cl, "a_test.go:4", "c.go:3", "e.go:4", reasonedRow)
	if it, _ := cl.selected(); it.needle != findNamed(t, cl, "c.go").id() {
		t.Fatalf("the next one is not selected: %+v", it)
	}
	// In the diff, from the menu over its line.
	d.Send(key(flatte.KeyEnd))
	clickTarget(t, d, needlePrefix+"2")
	waitReview(t, d, "e.go")
	var item string
	for _, it := range ContextMenu(s, idEditorBody) {
		if it.Label == "Not a Problem" {
			item = it.ID
		}
	}
	d.Send(flatte.MenuEvent{ID: item, Target: idEditorBody})
	if text := frameText(d.Frame()); strings.Contains(text, "4!") {
		t.Fatalf("still marked:\n%s", text)
	}
	if tl, ok := s.leftIn(cl, cl.rowOf("e.go")); !ok || tl.judge != 1 {
		t.Fatalf("dismissing accepted the change: %+v", tl)
	}
	left := []string{"a_test.go:4", "c.go:3", reasonedRow}
	wantFinds(t, cl, left...)

	s.agents.sessions["a"].Root = s.rootAbs()
	if !s.keepState() {
		t.Fatal(s.notice)
	}
	d = launch(t, root, stateAt(state))
	d.Resize(160, 50)
	waitFor(t, d, "the state", func(s *State) bool { return s.restore.loaded })
	openReviewPage(t, d, root)
	cl = findsRead(t, d)
	wantFinds(t, cl, left...)
	// Lines that moved are the same; a line changed is another.
	putFile(t, filepath.Join(root, "e.go"), "package a\n\nvar more = 1\n\nfunc e() {\n\truntime.Breakpoint()\n\twork()\n}\n")
	putFile(t, filepath.Join(root, "b.go"), strings.Replace(findEdits["b.go"], "_ = save()", "_ = save() // now", 1))
	openReviewPage(t, d, root)
	waitFor(t, d, "the changed line", func(*State) bool { return slices.Contains(findRows(cl), "b.go:4") })
	wantFinds(t, cl, "a_test.go:4", "b.go:4", "c.go:3", reasonedRow)
}

func TestAcceptingWithSomethingToLookAt(t *testing.T) {
	t.Parallel()
	d, root, cl := findsPage(t)
	s := d.State()
	clickTarget(t, d, needlePrefix+"1")
	dv := waitReview(t, d, "b.go")
	clickTarget(t, d, idReviewAccept)
	if !s.reviewAccepted(dv)[dv.hunkKeys()[0]] || !strings.HasPrefix(s.notice, "Accepted with: ") {
		t.Fatalf("accepted %v, notice %q", s.reviewAccepted(dv), s.notice)
	}
	wantFinds(t, cl, "a_test.go:4", "c.go:3", "e.go:4", reasonedRow)
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'z', Mod: flatte.ModCtrl})
	wantFinds(t, cl, allFinds...)
	if len(s.reviewAccepted(dv)) != 0 || dv.pickCount() == 0 {
		t.Fatalf("Undo left %v, %d lines picked", s.reviewAccepted(dv), dv.pickCount())
	}
	// Undo after going on to the next file comes back to the change.
	d.Send(acceptKey)
	waitFor(t, d, "the next file", func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.path != "b.go" && dv.computed })
	d.Send(flatte.MenuEvent{ID: mUndo})
	waitReview(t, d, "b.go")
	openReviewPage(t, d, root)
	wantFinds(t, findsRead(t, d), allFinds...)
	if s.canEditMenu(mUndo) {
		t.Fatal("there is something to undo still")
	}
}

func TestCommentOnAFinding(t *testing.T) {
	t.Parallel()
	d, root, cl := findsPage(t)
	s := d.State()
	d.Send(key(flatte.KeyHome))
	d.Send(flatte.MenuEvent{ID: mComment})
	waitReview(t, d, "a_test.go")
	b := &s.commentBox
	if !b.open || b.text.Value() != "TestA now skips unconditionally. " || b.c.Now.Line != 3 {
		t.Fatalf("the box: open %v, %q on %+v", b.open, b.text.Value(), b.c.Now)
	}
	d.Send(key(flatte.KeyEscape)) // nothing typed: no draft
	if len(s.agents.comments) != 0 {
		t.Fatalf("kept %+v", s.agents.comments)
	}
	openReviewPage(t, d, root)
	menu := ContextMenu(s, needlePrefix+"0")
	if len(menu) != 2 || menu[0].Label != "Comment…" || menu[1].Label != "Not a Problem" {
		t.Fatalf("menu %+v", menu)
	}
	d.Send(flatte.MenuEvent{ID: menu[0].ID, Target: needlePrefix + "0"})
	waitReview(t, d, "a_test.go")
	d.Send(char('?'))
	clickTarget(t, d, idCommentKeep)
	if len(s.agents.comments) != 1 || s.agents.comments[0].Body != "TestA now skips unconditionally. ?" {
		t.Fatalf("kept %+v", s.agents.comments)
	}
	wantFinds(t, cl, allFinds...)
}

func TestTheWalkGoesToWhatToLookAtFirst(t *testing.T) {
	t.Parallel()
	files, edits := map[string]string{"z.go": findFiles["e.go"]}, map[string]string{"z.go": findEdits["e.go"]}
	for _, p := range []string{"a.go", "f.go"} {
		files[p], edits[p] = findFiles["f.go"], findEdits["f.go"]
	}
	d, _ := reviewPage(t, files, edits)
	findsRead(t, d)
	for _, want := range []string{"z.go", "a.go", "f.go", "z.go"} { // once: it does not hold the walk
		d.Send(nextKey)
		waitReview(t, d, want)
	}
}

func TestAFileTooLargeIsNotLookedAt(t *testing.T) {
	t.Parallel()
	big := strings.Repeat("// "+strings.Repeat("x", 97)+"\n", needles.DefaultFileBytes/100)
	files, edits := map[string]string{"a.go": findFiles["e.go"] + big, "e.go": findFiles["e.go"]}, map[string]string{"a.go": findEdits["e.go"] + big, "e.go": findEdits["e.go"]}
	d, _ := reviewPage(t, files, edits)
	cl := findsRead(t, d)
	wantFinds(t, cl, "e.go:4")
	wantIn(t, d, "1 large file not looked at")
	if n, m := cl.lineOf(0), cl.lineOf(1); n != 1 || m != 4 { // the group's divider, its row, the note, the files' divider
		t.Fatalf("the rows are at lines %d and %d", n, m)
	}
	s := d.State()
	s.dismissNeedle("a", cl.items[0].needle)
	if text := frameText(d.Frame()); strings.Contains(text, "not looked at") || strings.Contains(text, "LOOK AT") {
		t.Fatalf("with nothing to look at:\n%s", text)
	}
	if text := frameText(d.Frame()); strings.Contains(strings.ToLower(text), "no problem") {
		t.Fatalf("it claims something:\n%s", text)
	}
}

func TestAFindingGoesWithARenamedFile(t *testing.T) {
	t.Parallel()
	d, _, cl := findsPage(t)
	s := d.State()
	f := *findNamed(t, cl, "e.go")
	s.dismissNeedle("a", f.id())
	s.carryName("a", "e.go", "g.go")
	if f.path = "g.go"; s.toLookAt("a", &f) {
		t.Fatal("the renamed file's finding is back")
	}
	if i := s.lastMarked("a"); i < 0 || s.agents.marked[i].key != acceptedKey("a", "g.go") {
		t.Fatalf("Undo is of the old name: %+v", s.agents.marked)
	}
}

func TestReviewListsAFewAndTheRestOnRequest(t *testing.T) {
	t.Parallel()
	files, edits := map[string]string{}, map[string]string{}
	for i := range needlesShown + 3 {
		p := fmt.Sprintf("e%02d.go", i)
		files[p], edits[p] = findFiles["e.go"], findEdits["e.go"]
	}
	d, _ := reviewPage(t, files, edits)
	cl := findsRead(t, d)
	if got := findRows(cl); len(got) != needlesShown+1 || got[needlesShown] != "and 3 more" {
		t.Fatalf("listed %q", got)
	}
	d.Send(key(flatte.KeyHome))
	for range needlesShown {
		d.Send(key(flatte.KeyDown))
	}
	d.Send(key(flatte.KeyEnter))
	if got := findRows(cl); len(got) != needlesShown+4 {
		t.Fatalf("listed %q", got)
	}
}

// One finding for many files goes only when it is accepted in every one.
func TestAFindingInManyFiles(t *testing.T) {
	t.Parallel()
	files, edits := map[string]string{}, map[string]string{}
	for i := range 6 {
		p := fmt.Sprintf("c%d.go", i)
		files[p], edits[p] = findFiles["c.go"], fmt.Sprintf("package a\n\nfunc c() {} //nolint:revive%d\n", i)
	}
	d, _ := reviewPage(t, files, edits)
	s, cl := d.State(), findsRead(t, d)
	wantFinds(t, cl, "c0.go:3")
	for i := range 6 {
		wantFinds(t, cl, "c0.go:3")
		p := fmt.Sprintf("c%d.go", i)
		s.markReviewed(acceptedKey("a", p), cl.reviews[p].keys)
		s.needlesChanged("a")
	}
	wantFinds(t, cl)
}

func reviewNeedlesSnapshot(t *testing.T) *State {
	t.Helper()
	d, _, _ := findsPage(t)
	d.Send(key(flatte.KeyHome))
	return d.State()
}

func reviewNeedleSnapshot(t *testing.T) *State {
	t.Helper()
	d, _, _ := findsPage(t)
	clickTarget(t, d, needlePrefix+"3")
	waitReview(t, d, "e.go")
	return d.State()
}
