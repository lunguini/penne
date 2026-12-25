package app

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/semdiff"
	"github.com/lunguini/penne/internal/testfile"
)

// The review fixture: aa.go only formatted, b.go edited and formatted
// apart, b_test.go edited, d.go edited, e.go a function renamed in both of
// its changes.
var (
	reviewFiles = map[string]string{
		"aa.go":     "package a\n\nfunc aa() { g( 1,2 ) }\n",
		"b.go":      "package a\n\nfunc b() int { return 1 }\n\nvar b1 = 1\nvar b2 = 2\nvar b3 = 3\n\nfunc bb() { g( 1,2 ) }\n",
		"b_test.go": "package a\n\nvar tested = 1\n",
		"d.go":      "package a\n\nvar d = 1\n",
		"e.go":      "package a\n\nfunc helper() int { return 1 }\n\nvar e = 1\n\nfunc ee() int { return helper() + 2 }\n",
	}
	reviewEdits = map[string]string{
		"aa.go":     "package a\n\nfunc aa() { g(1, 2) }\n",
		"b.go":      "package a\n\nfunc b() int { return 10 }\n\nvar b1 = 1\nvar b2 = 2\nvar b3 = 3\n\nfunc bb() { g(1, 2) }\n",
		"b_test.go": "package a\n\nvar tested = 2\n",
		"d.go":      "package a\n\nvar d = 2\n",
		"e.go":      "package a\n\nfunc assist() int { return 1 }\n\nvar e = 1\n\nfunc ee() int { return assist() + 2 }\n",
	}
)

// reviewPage opens session a's list of changes in a repository with files
// committed and then edited, every one of them the session's.
func reviewPage(t *testing.T, files, edits map[string]string, options ...testOption) (*flatest.Driver[State], string) {
	t.Helper()
	root := gitWorkspace(t, files, edits)
	d := launch(t, root, options...)
	d.Resize(160, 50)
	s := d.State()
	sess := &agent.Session{ID: "a", State: agent.Working, Reported: true, Cwd: root, Goal: "Tidy"}
	for _, p := range slices.Sorted(maps.Keys(edits)) {
		sess.Files = append(sess.Files, filepath.Join(root, p))
	}
	s.agents.sessions["a"] = sess
	for p := range edits {
		if text, ok := files[p]; ok && !strings.Contains(text, "\x00") {
			keepBefore(t, s, root, p, text)
		}
	}
	openReviewPage(t, d, root)
	return d, root
}

func openReviewPage(t *testing.T, d *flatest.Driver[State], root string) *changeList {
	t.Helper()
	d.Send(flatte.MenuEvent{ID: actReviewAgent + actSep + "a\x00" + root})
	d.Settle() // the list as it is now, not the one that was open
	waitFor(t, d, "the review read", func(s *State) bool {
		cl := s.shownChanges()
		return cl != nil && cl.loaded && cl.reviews != nil && !cl.symbolsReading
	})
	return d.State().shownChanges()
}

// pageItems is the page's rows, in order.
func pageItems(cl *changeList) []string {
	var out []string
	for _, it := range cl.items {
		out = append(out, strings.TrimPrefix(it.head+":"+cl.itemName(it), ":"))
	}
	return out
}

func waitReview(t *testing.T, d *flatest.Driver[State], path string) *diffView {
	t.Helper()
	waitFor(t, d, "the review of "+path, func(s *State) bool {
		dv := s.shownDiff()
		return dv != nil && dv.path == path && dv.computed && dv.pending == nil && dv.next == nil
	})
	return d.State().shownDiff()
}

func pickedText(dv *diffView) string {
	var out []string
	for _, j := range slices.Sorted(maps.Keys(dv.pickB)) {
		out = append(out, dv.work[j])
	}
	return strings.Join(out, "\n")
}

var (
	nextKey   = flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'u', Mod: flatte.ModCtrl | flatte.ModAlt}
	acceptKey = flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'y', Mod: flatte.ModCtrl | flatte.ModAlt}
)

func TestReviewPagePutsJudgementFirst(t *testing.T) {
	t.Parallel()
	d, _ := reviewPage(t, reviewFiles, reviewEdits)
	cl := d.State().shownChanges()
	want := []string{"b.go", "d.go", "Tests:b_test.go", "2 files with only formatting and renames"}
	if got := pageItems(cl); !slices.Equal(got, want) {
		t.Fatalf("page %q, want %q", got, want)
	}
	text := frameText(d.Frame())
	for _, w := range []string{"3 changes left + 4 mechanical", "1 left + 1 mechanical", "3 left"} {
		if !strings.Contains(text, w) {
			t.Fatalf("no %q in\n%s", w, text)
		}
	}
	// Nobody chose yet: the first file to judge is selected, not aa.go, first
	// by name, nor the fold that took it in.
	if it, _ := cl.selected(); it.path != "b.go" {
		t.Fatalf("selected %+v", it)
	}
	// The fold opens by keyboard and by mouse.
	d.Send(key(flatte.KeyEnd))
	d.Send(key(flatte.KeyRight))
	if got := pageItems(cl); len(got) != 6 || got[4] != "aa.go" || got[5] != "e.go" {
		t.Fatalf("opened: %q", got)
	}
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyDown))
	clickText(t, d, "2 files with only", 0, 0, flatte.MouseLeft, 1) // e.go is folded away
	if it, _ := cl.selected(); !it.fold || len(cl.items) != 4 {
		t.Fatalf("closed: selected %+v of %q", it, pageItems(cl))
	}
	d.Send(key(flatte.KeyEnter))
	clickText(t, d, "aa.go", 20, 0, flatte.MouseLeft, 1)
	if dv := waitReview(t, d, "aa.go"); len(dv.hunks()) != 1 {
		t.Fatalf("aa.go: %d changes", len(dv.hunks()))
	}
}

// Only a session's list is a review: the workspace's own and a comparison
// with a branch keep git's order and count nothing.
func TestOtherChangeListsStayFlat(t *testing.T) {
	t.Parallel()
	d, _ := reviewPage(t, reviewFiles, reviewEdits)
	s := d.State()
	d.Send(changedFilesKey)
	d.Settle()
	cl := s.shownChanges()
	flat := []string{"aa.go", "b.go", "b_test.go", "d.go", "e.go"}
	if got := pageItems(cl); !slices.Equal(got, flat) {
		t.Fatalf("the workspace's: %q", got)
	}
	if text := frameText(d.Frame()); strings.Contains(text, " left") || strings.Contains(text, "mechanical") {
		t.Fatalf("the workspace's counts a review:\n%s", text)
	}
	compare := &changeList{dir: s.rootAbs(), against: "main", rows: cl.rows, loaded: true}
	compare.arrange()
	if got := pageItems(compare); !slices.Equal(got, flat) || s.reviewLeft(compare) != "" {
		t.Fatalf("a comparison: %q, %q", got, s.reviewLeft(compare))
	}
}

// The selection stays on its file as groups appear and listings land, and
// a refresh never shows the list flat again.
func TestReviewSelectionFollowsTheFile(t *testing.T) {
	t.Parallel()
	var s *State
	var seen []string
	watch := func(d *deps) {
		d.semCompare = func(ctx context.Context, lang string, a, b []string, ops []diff.Op) semdiff.Result {
			if cl := s.shownChanges(); cl != nil {
				seen = append(seen, strings.Join(pageItems(cl), " "))
			}
			return semdiff.Compare(ctx, lang, a, b, ops)
		}
	}
	root := gitWorkspace(t, reviewFiles, reviewEdits)
	d := launch(t, root, watch)
	s = d.State()
	sess := &agent.Session{ID: "a", State: agent.Working, Reported: true, Cwd: root}
	for _, p := range []string{"aa.go", "b.go", "b0.go", "b_test.go", "d.go", "e.go"} {
		sess.Files = append(sess.Files, filepath.Join(root, p))
	}
	s.agents.sessions["a"] = sess
	d.Resize(160, 50)
	cl := openReviewPage(t, d, root)
	if len(seen) == 0 || !strings.HasPrefix(seen[0], "aa.go b.go b_test.go") {
		t.Fatalf("grouped before anything was known: %q", seen)
	}
	d.Send(key(flatte.KeyHome))
	d.Send(key(flatte.KeyDown)) // d.go
	grouped := strings.Join(pageItems(cl), " ")
	seen = nil
	if err := os.WriteFile(filepath.Join(root, "b0.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "d.go"), []byte("package a\n\nvar d = 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	clickText(t, d, "Refresh", 0, 0, flatte.MouseLeft, 1)
	waitFor(t, d, "the refresh", func(*State) bool { return len(cl.rows) == 6 && !cl.symbolsReading && cl.reviews["b0.go"] != nil })
	if it, _ := cl.selected(); it.path != "d.go" {
		t.Fatalf("selected %+v of %q", it, pageItems(cl))
	}
	if want := strings.Replace(grouped, "b.go", "b.go b0.go", 1); strings.Join(pageItems(cl), " ") != want {
		t.Fatalf("page %q, want %q", pageItems(cl), want)
	}
	for _, page := range seen { // only what changed was compared, the page grouped meanwhile
		if !strings.Contains(page, "2 files with only") {
			t.Fatalf("flat while it was read: %q", page)
		}
	}
	if len(seen) != 2 {
		t.Fatalf("compared %d files, want the 2 that changed", len(seen))
	}
}

// What is written for people comes after the code and before the tests, and
// the page starts at the code.
func TestReviewListsProseAfterTheCode(t *testing.T) {
	t.Parallel()
	files, edits := map[string]string{}, map[string]string{}
	for _, name := range []string{"CHANGELOG.md", "README", "a_test.go", "requirements.txt", "z.go"} {
		files[name], edits[name] = "package a\n", "package b\n"
	}
	d, _ := reviewPage(t, files, edits)
	cl := d.State().shownChanges()
	if got := strings.Join(pageItems(cl), " "); got != "requirements.txt z.go Docs:CHANGELOG.md README Tests:a_test.go" {
		t.Fatalf("page %q", got)
	}
	if it, _ := cl.selected(); it.path != "requirements.txt" {
		t.Fatalf("it starts at %+v", it)
	}
	for name, want := range map[string]bool{"docs/x.md": true, "readme.go": false, "README.rst": true, "CMakeLists.txt": false, "a.go": false, "LICENSE": false} {
		if isProse(name) != want {
			t.Errorf("%s: prose %v", name, !want)
		}
	}
}

// A file listed otherwise than when it was read proves nothing: it is not
// folded away until it is read again.
func TestReviewProofIsOfTheFileRead(t *testing.T) {
	t.Parallel()
	d, _ := reviewPage(t, reviewFiles, reviewEdits)
	cl := d.State().shownChanges()
	cl.rows = slices.Clone(cl.rows)
	cl.rows[0].Added++ // aa.go
	cl.arrange()
	if got := pageItems(cl); got[0] != "aa.go" {
		t.Fatalf("page %q", got)
	}
	cl.rows[0].Added--
	cl.rows[0].Mode = true
	cl.arrange()
	if got := pageItems(cl); got[0] != "aa.go" {
		t.Fatalf("permissions changed too: page %q", got)
	}
}

// The walk goes through every change in the page's order, the mechanical
// ones last, accepting what it shows, and says when nothing is left. The
// page and the diff count the same.
func TestReviewWalkAcceptsAcrossFiles(t *testing.T) {
	t.Parallel()
	d, root := reviewPage(t, reviewFiles, reviewEdits)
	s := d.State()
	d.Send(acceptKey) // from the page it accepts nothing
	for i, stop := range []struct{ path, text string }{
		{"b.go", "return 10"},
		{"d.go", "var d = 2"},
		{"b_test.go", "tested = 2"},
		{"aa.go", "aa() { g(1, 2)"},
		{"e.go", "func assist"},
		{"e.go", "assist() + 2"},
		{"b.go", "bb() { g(1, 2)"},
	} {
		dv := waitReview(t, d, stop.path)
		if got := pickedText(dv); !strings.Contains(got, stop.text) {
			t.Fatalf("stop %d: %q picked in %s, want %q", i, got, dv.path, stop.text)
		}
		if n := len(s.agents.accepted); i == 0 && n != 0 {
			t.Fatalf("accepted from the page: %v", s.agents.accepted)
		}
		if !strings.Contains(frameText(d.Frame()), "1 change picked") {
			t.Fatalf("stop %d is not shown as picked:\n%s", i, frameText(d.Frame()))
		}
		d.Send(acceptKey)
		d.Settle()
	}
	if s.notice != "Every change is reviewed" {
		t.Fatalf("notice %q", s.notice)
	}
	if n := len(s.activeTabs()); n != 2 || len(s.diffs) != 1 {
		t.Fatalf("the walk left %d tabs, %d diffs; want the page and one preview", n, len(s.diffs))
	}
	cl := openReviewPage(t, d, root)
	text := frameText(d.Frame())
	if s.reviewLeft(cl) != "All reviewed" || strings.Count(text, "✓") != 4 || strings.Contains(text, " left") {
		t.Fatalf("left %q:\n%s", s.reviewLeft(cl), text)
	}
	if got := pageItems(cl); got[0] != "b.go" || len(got) != 4 {
		t.Fatalf("accepting moved the rows: %q", got)
	}
}

// Next goes on from what is picked, else from what the view shows, and
// round once; Back returns to the place before.
func TestNextUnreviewedWrapsAndIsAPlace(t *testing.T) {
	t.Parallel()
	d, _ := reviewPage(t, reviewFiles, reviewEdits)
	s := d.State()
	d.Send(key(flatte.KeyHome))
	d.Send(key(flatte.KeyDown))
	d.Send(nextKey) // from the selected file
	waitReview(t, d, "d.go")
	d.Send(nextKey)
	waitReview(t, d, "b_test.go")
	d.Send(nextKey)
	dv := waitReview(t, d, "b.go") // round, before any mechanical one
	if got := pickedText(dv); !strings.Contains(got, "return 10") || len(s.agents.accepted) != 0 {
		t.Fatalf("picked %q, accepted %v", got, s.agents.accepted)
	}
	d.Send(flatte.MenuEvent{ID: mGoBack})
	waitReview(t, d, "b_test.go")
	d.Send(flatte.MenuEvent{ID: mGoBack})
	waitReview(t, d, "d.go")
	d.Send(flatte.MenuEvent{ID: mGoForward})
	waitReview(t, d, "b_test.go")
}

// The accept key is about what is picked and on screen: with nothing picked
// it only shows the next change, and one scrolled away is shown again first.
func TestAcceptNextNeedsTheChangeOnScreen(t *testing.T) {
	t.Parallel()
	before, after := numbered(400, nil), numbered(400, map[int]string{5: "one", 300: "two"})
	d, _ := reviewPage(t, map[string]string{"a.txt": before}, map[string]string{"a.txt": after})
	s := d.State()
	d.Send(key(flatte.KeyEnter))
	dv := waitReview(t, d, "a.txt")
	d.Send(acceptKey)
	if pickedText(dv) != "one" || len(s.agents.accepted) != 0 {
		t.Fatalf("picked %q, accepted %v", pickedText(dv), s.agents.accepted)
	}
	dv.all = true
	dv.foldVersion++
	d.Send(key(flatte.KeyEnd))
	d.Send(acceptKey)
	if len(s.agents.accepted) != 0 || pickedText(dv) != "one" || !strings.Contains(frameText(d.Frame()), "one") {
		t.Fatalf("accepted off screen: %v", s.agents.accepted)
	}
	d.Send(acceptKey)
	if len(s.agents.accepted["a\x00a.txt"]) != 1 || pickedText(dv) != "two" {
		t.Fatalf("accepted %v, picked %q", s.agents.accepted, pickedText(dv))
	}
}

// Marks are of what a change says: one the agent rewrites is unreviewed
// again, the others stay accepted, in the diff and on the page alike.
func TestReviewRewrittenChangeIsUnreviewedAgain(t *testing.T) {
	t.Parallel()
	after := strings.Replace(strings.Replace(reviewBefore, "two", "TWO", 1), "eight", "EIGHT", 1)
	d, root := reviewPage(t, map[string]string{"a.txt": reviewBefore}, map[string]string{"a.txt": after})
	s := d.State()
	cl := s.shownChanges()
	d.Send(key(flatte.KeyEnter))
	waitReview(t, d, "a.txt")
	clickText(t, d, "Accept All", 0, 0, flatte.MouseLeft, 1)
	if got := s.reviewLeft(cl); got != "All reviewed" {
		t.Fatalf("left %q", got)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte(strings.Replace(after, "EIGHT", "EIGHTY", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	openReviewPage(t, d, root)
	waitFor(t, d, "the rewrite", func(s *State) bool { return s.reviewLeft(cl) == "1 change left" })
	d.Send(nextKey)
	dv := waitReview(t, d, "a.txt")
	if pickedText(dv) != "EIGHTY" || !strings.Contains(frameText(d.Frame()), "✓") {
		t.Fatalf("picked %q:\n%s", pickedText(dv), frameText(d.Frame()))
	}
}

// The agent goes on between the listing and the visit: the walk shows what
// is there now, and passes a file with nothing left.
func TestReviewWalkOnAStaleListing(t *testing.T) {
	t.Parallel()
	d, root := reviewPage(t, reviewFiles, reviewEdits)
	s := d.State()
	cl := s.shownChanges()
	d.Send(key(flatte.KeyHome))
	for path, text := range map[string]string{"b.go": reviewFiles["b.go"], "d.go": "package a\n\nvar d = 7\n"} {
		if err := os.WriteFile(filepath.Join(root, path), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d.Send(nextKey) // b.go is as it was: on to d.go
	dv := waitReview(t, d, "d.go")
	if pickedText(dv) != "var d = 7" {
		t.Fatalf("picked %q", pickedText(dv))
	}
	if it := cl.reviews["b.go"]; len(it.keys) != 0 {
		t.Fatalf("the page still counts b.go: %+v", it)
	}
}

// Accepted marks survive a restart, and the page counts them as before.
func TestReviewProgressSurvivesARestart(t *testing.T) {
	t.Parallel()
	d, root := reviewPage(t, reviewFiles, reviewEdits)
	s := d.State()
	d.Send(nextKey)
	waitReview(t, d, "b.go")
	d.Send(acceptKey)
	waitReview(t, d, "d.go")
	left := ""
	for _, cl := range s.changes {
		left = s.reviewLeft(cl)
	}
	kept := s.keptReviews([]agent.Session{{ID: "a"}})
	again := launch(t, root)
	again.Resize(160, 50)
	n := again.State()
	n.agents.sessions["a"] = &agent.Session{ID: "a", State: agent.Working, Reported: true, Cwd: root, Files: s.agents.sessions["a"].Files}
	for p := range reviewEdits {
		keepBefore(t, n, root, p, reviewFiles[p])
	}
	n.restoreReviews(kept)
	cl := openReviewPage(t, again, root)
	if got := n.reviewLeft(cl); got != left || got != "2 changes left + 4 mechanical" {
		t.Fatalf("after a restart %q, before %q", got, left)
	}
}

// The page counts what the diff shows, whether or not Penne can tell the
// session's changes from the user's.
func TestReviewCountsWhatTheDiffCounts(t *testing.T) {
	t.Parallel()
	after := strings.Replace(strings.Replace(reviewBefore, "two", "MINE", 1), "eight", "EIGHT", 1)
	for _, sure := range []bool{true, false} {
		root := gitWorkspace(t, map[string]string{"a.txt": reviewBefore}, map[string]string{"a.txt": after})
		d := launch(t, root)
		d.Resize(160, 50)
		s := d.State()
		s.agents.sessions["a"] = &agent.Session{ID: "a", State: agent.Working, Reported: true, Cwd: root, Files: []string{filepath.Join(root, "a.txt")}}
		if sure {
			keepBefore(t, s, root, "a.txt", reviewBefore)
		}
		cl := openReviewPage(t, d, root)
		listed := slices.Clone(cl.reviews["a.txt"].keys)
		d.Send(key(flatte.KeyEnter))
		dv := waitReview(t, d, "a.txt")
		if !slices.Equal(listed, dv.hunkKeys()) {
			t.Fatalf("sure %v: the page has %v, the diff (unsure %q) %v", sure, listed, dv.unsure, dv.hunkKeys())
		}
	}
}

// What was the user's before the session began is not the session's to
// review.
func TestReviewPageLeavesTheUsersWork(t *testing.T) {
	t.Parallel()
	a := follow(t, gitWorkspace(t, map[string]string{"a.txt": "a\nb\nc\n"}, map[string]string{"a.txt": "a\nMINE\nc\n"}))
	a.start()
	a.edit("a.txt", "a\nMINE\nc\nthe agent's\n")
	cl := openReviewPage(t, a.d, a.root)
	if got := a.d.State().reviewLeft(cl); got != "1 change left" {
		t.Fatalf("left %q", got)
	}
	a.edit("a.txt", "a\nMINE\nc\nthe agent's\nand more\n") // its tool use refreshes the page
	waitFor(t, a.d, "the newer edit", func(*State) bool { return !cl.symbolsReading && cl.rows[0].Added == 2 })
	a.d.Send(nextKey)
	dv := waitReview(t, a.d, "a.txt")
	if !slices.Equal(cl.reviews["a.txt"].keys, dv.hunkKeys()) || len(dv.hunks()) != 1 {
		t.Fatalf("the page has %v, the diff %v", cl.reviews["a.txt"].keys, dv.hunkKeys())
	}
}

// Unsaved edits are on the diff's right side, so the page counts them too.
func TestReviewCountsUnsavedEdits(t *testing.T) {
	t.Parallel()
	d, root := reviewPage(t, reviewFiles, reviewEdits)
	s := d.State()
	clickText(t, d, "d.go", 20, 0, flatte.MouseLeft, 1)
	waitReview(t, d, "d.go")
	d.Send(flatte.MenuEvent{ID: mShowChanges}) // the file itself
	waitFor(t, d, "d.go", func(s *State) bool { return s.files["d.go"] != nil && s.files["d.go"].ready() })
	s.viewForFile(s.files["d.go"]).Insert("// typed\n")
	cl := openReviewPage(t, d, root)
	listed := slices.Clone(cl.reviews["d.go"].keys)
	clickText(t, d, "d.go", 20, 0, flatte.MouseLeft, 1)
	dv := waitReview(t, d, "d.go")
	if dv.from == nil || len(listed) != 2 || !slices.Equal(listed, dv.hunkKeys()) {
		t.Fatalf("the page %v, the diff %v", listed, dv.hunkKeys())
	}
}

func TestReviewSaysWhatItCannotCompare(t *testing.T) {
	t.Parallel()
	d, _ := reviewPage(t, map[string]string{"a.txt": "a\n", "x.bin": "a\x00b"}, map[string]string{"a.txt": "b\n", "x.bin": "a\x00c"})
	s := d.State()
	d.Send(nextKey)
	waitReview(t, d, "a.txt")
	d.Send(acceptKey)
	if s.notice != "Every change is reviewed, except 1 file Penne cannot compare" {
		t.Fatalf("notice %q", s.notice)
	}
	for _, cl := range s.changes {
		if got := s.reviewLeft(cl); got != "1 file not compared" {
			t.Fatalf("left %q", got)
		}
	}
}

func TestReviewCommandsWhereTheyWork(t *testing.T) {
	t.Parallel()
	d, _ := reviewPage(t, reviewFiles, reviewEdits)
	s := d.State()
	disabled := func() (out bool) {
		for _, m := range Menus(s) {
			for _, it := range m.Items {
				if it.ID == mNextUnreviewed {
					out = it.Disabled
				}
			}
		}
		return out
	}
	if disabled() {
		t.Fatal("disabled on the session's page")
	}
	d.Send(nextKey)
	waitReview(t, d, "b.go")
	ids := map[string]bool{}
	for _, it := range ContextMenu(s, idEditorBody) {
		ids[it.ID] = true
	}
	if !ids[mNextUnreviewed] || !ids[mAcceptNext] || disabled() {
		t.Fatalf("on a review: %v", ids)
	}
	d.Send(changedFilesKey)
	d.Settle()
	if cl := s.shownChanges(); cl.agent == "" && !disabled() {
		t.Fatal("enabled on the workspace's own list")
	}
}

// The page reads in a narrow terminal: what is left stays, the path is cut.
func TestReviewPageNarrow(t *testing.T) {
	t.Parallel()
	d, _ := reviewPage(t, reviewFiles, reviewEdits)
	s := d.State()
	s.setTool(toolFiles, false)
	s.setTool(toolAgents, false)
	d.Resize(64, 30)
	text := frameText(d.Frame())
	for _, w := range []string{"3 changes left + 4 mechanical", "b.go", "1 left + 1 mechanical", "2 files with only"} {
		if !strings.Contains(text, w) {
			t.Fatalf("no %q in\n%s", w, text)
		}
	}
}

// reviewPageSnapshot is the design snapshot's page: part of it accepted, the
// mechanical files listed.
func reviewPageSnapshot(t *testing.T) *State {
	t.Helper()
	d, root := reviewPage(t, reviewFiles, reviewEdits)
	d.Send(key(flatte.KeyHome))
	d.Send(nextKey)
	waitReview(t, d, "b.go")
	d.Send(acceptKey)
	waitReview(t, d, "d.go")
	d.Send(acceptKey)
	waitReview(t, d, "b_test.go")
	cl := openReviewPage(t, d, root)
	cl.toggleMechanical()
	return d.State()
}

func TestIsTestFile(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]bool{
		"a_test.go": true, "x/testdata/a.golden": true, "web/a.test.tsx": true, "test_a.py": true, "src/test/java/A.java": true, "ATest.java": true, "a_spec.rb": true,
		"testing.go": false, "a.go": false, "contest.py": false, "latest.ts": false, "internal/test/a.go": false, "testdata": false,
	} {
		if got := testfile.IsTestFile(path); got != want {
			t.Errorf("%s: %v", path, got)
		}
	}
}

// bigReview is a review of files files with changes changes each.
func bigReview(t testing.TB, files, changes int) (*State, *changeList) {
	s := testState(t, t.TempDir())
	cl := &changeList{dir: "/r", agent: "a", loaded: true}
	cl.set.Linked, cl.set.Branch, cl.set.Base = true, "penne/x", "b"
	cl.reviews, cl.reviewsRev = map[string]*fileReview{}, cl.reviewRev()
	acc := s.agents.accepted
	if acc == nil {
		acc = map[string]map[string]bool{}
		s.agents.accepted = acc
	}
	for i := range files {
		r := changeRow{path: fmt.Sprintf("dir/file%03d.go", i)}
		r.Path, r.Added = r.path, 2*changes
		review := &fileReview{row: r, proofs: make([]semdiff.Proof, changes)}
		marks := map[string]bool{}
		for k := range changes {
			key := fmt.Sprintf("%032d", i*changes+k)
			review.keys = append(review.keys, key)
			marks[key] = k > 0
		}
		cl.rows, cl.reviews[r.path] = append(cl.rows, r), review
		acc[acceptedKey("a", r.path)] = marks
	}
	cl.arrange()
	return s, cl
}

// What the page adds to a frame, for a review of 100 files and 20k changed
// lines: BenchmarkReviewPage.
func BenchmarkReviewPage(b *testing.B) {
	s, cl := bigReview(b, 100, 100)
	b.Run("count", func(b *testing.B) {
		for b.Loop() {
			s.reviewLeft(cl)
			for i := range cl.rows {
				s.reviewState(cl, i)
			}
		}
	})
	b.Run("arrange", func(b *testing.B) {
		for b.Loop() {
			cl.arrange()
		}
	})
	b.Run("stops", func(b *testing.B) {
		for b.Loop() {
			cl.reviewStops(nil)
		}
	})
}

// The heading of a round's page counts each row twice: what is left, and
// what the round brought. Each count asks the row's key, a string past
// what the compiler keeps on the stack, so the heading's allocations say
// how many walks of the rows a frame makes: five came to 13.6 a row, two
// with the page's own come to 8.5.
func TestARoundPageCountsItsRowsTwice(t *testing.T) {
	s, cl := bigReview(t, 100, 10)
	cl.agent = "session-0123456789abcdef0123456789abcdef"
	cl.reviewsRev = cl.reviewRev()
	acc := map[string]map[string]bool{}
	for _, r := range cl.rows {
		acc[acceptedKey(cl.agent, r.path)] = s.agents.accepted[acceptedKey("a", r.path)]
	}
	s.agents.accepted, s.agents.rounds = acc, map[string]restore.Round{cl.agent: {}}
	cl.items = nil // the heading alone
	v := s.paneView(s.pane)
	heading := func() { s.changesPageAt(v, cl, false, darkPalette()) }
	heading()
	if got := testing.AllocsPerRun(5, heading); got > 11*float64(len(cl.rows)) {
		t.Errorf("%.0f allocations for the heading of %d rows, %.1f a row: want at most 11", got, len(cl.rows), got/float64(len(cl.rows)))
	}
}
