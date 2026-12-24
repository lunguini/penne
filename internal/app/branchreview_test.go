package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/vcs"
)

// teamRepo is a repository whose branch topic has the review fixture's edits
// in two commits, with main checked out.
func teamRepo(t *testing.T) string {
	t.Helper()
	root := commitRepo(t, reviewFiles, nil)
	gitIn(t, root, "switch", "-q", "-c", "topic")
	putFile(t, filepath.Join(root, "b.go"), reviewEdits["b.go"])
	putFile(t, filepath.Join(root, "b_test.go"), reviewEdits["b_test.go"])
	gitIn(t, root, "commit", "-qam", "Count from ten\n\nThe first nine were taken.")
	for _, f := range []string{"aa.go", "d.go", "e.go"} {
		putFile(t, filepath.Join(root, f), reviewEdits[f])
	}
	gitIn(t, root, "commit", "-qam", "wip")
	gitIn(t, root, "switch", "-q", "main")
	return root
}

// openBranch opens the review of the branch at ref.
func openBranch(t *testing.T, d *flatest.Driver[State], ref string) *changeList {
	t.Helper()
	waitFor(t, d, "the branches", func(s *State) bool { return s.branches.info.Top != "" && s.branches.tree != nil })
	d.Send(flatte.MenuEvent{ID: actBranchReview + actSep + ref})
	return branchPageRead(t, d)
}

func branchPageRead(t *testing.T, d *flatest.Driver[State]) *changeList {
	t.Helper()
	waitFor(t, d, "the branch read", func(s *State) bool {
		cl := s.shownChanges()
		return cl != nil && cl.branch != nil && cl.loaded && !cl.listing && !cl.symbolsReading && cl.reviews != nil && cl.reviewsRev == cl.reviewRev() && cl.branch.standing != nil
	})
	return d.State().shownChanges()
}

func launchBranch(t *testing.T, root string, options ...testOption) *flatest.Driver[State] {
	t.Helper()
	d := launch(t, root, options...)
	d.Resize(160, 50)
	return d
}

// A teammate's branch, not checked out, is a review as a session's is: its
// commits' words above, what needs judgement first, the marks and the walk;
// and nothing to reject.
func TestReviewABranchNotCheckedOut(t *testing.T) {
	t.Parallel()
	root := teamRepo(t)
	d := launchBranch(t, root)
	s := d.State()
	cl := openBranch(t, d, "refs/heads/topic")
	want := []string{"b.go", "d.go", "Tests:b_test.go", "2 files with only formatting and renames"}
	if got := pageItems(cl); !slices.Equal(got, want) {
		t.Fatalf("page %q, want %q", got, want)
	}
	for _, w := range []string{"topic compared with main", "2 commits by", "Up to date with main", "Count from ten", "wip", "3 changes left + 4 mechanical", "5 files changed", "Review · topic"} {
		wantIn(t, d, w)
	}
	if readFile(t, root, "b.go") != reviewFiles["b.go"] {
		t.Fatal("the working tree moved")
	}
	for i, stop := range []struct{ path, text string }{
		{"b.go", "return 10"}, {"d.go", "var d = 2"}, {"b_test.go", "tested = 2"},
		{"aa.go", "aa() { g(1, 2)"}, {"e.go", "func assist"}, {"e.go", "assist() + 2"}, {"b.go", "bb() { g(1, 2)"},
	} {
		d.Send(nextKey)
		dv := waitReview(t, d, stop.path)
		if got := pickedText(dv); !strings.Contains(got, stop.text) {
			t.Fatalf("stop %d: %q picked in %s, want %q", i, got, dv.path, stop.text)
		}
		if frame := frameText(d.Frame()); strings.Contains(frame, "Reject") {
			t.Fatalf("a branch's diff offers to reject:\n%s", frame)
		}
		s.acceptChanges(dv, false)
	}
	if got := walkSays(d); got != "Every change is reviewed" {
		t.Fatalf("the walk says %q", got)
	}
	cl = openBranch(t, d, "refs/heads/topic")
	wantLeft(t, d, cl, "All reviewed")
	if s.agents.sessions["branch:topic"] != nil {
		t.Fatal("a branch became a session")
	}
}

// An open buffer, or the file on disk, has no part in a review of commits.
func TestReviewOfCommitsIgnoresTheWorkingTree(t *testing.T) {
	t.Parallel()
	root := teamRepo(t)
	d := launchBranch(t, root)
	s := d.State()
	openAll(t, d, "d.go")
	d.Send(char('x'))
	cl := openBranch(t, d, "refs/heads/topic")
	for i := range cl.rows {
		if cl.rows[i].path == "d.go" {
			s.openChange(cl, i, s.shared().each()[0].fx)
		}
	}
	dv := waitReview(t, d, "d.go")
	if dv.from != nil || !slices.Contains(dv.work, "var d = 2") {
		t.Fatalf("shows %q", dv.work)
	}
	s.acceptChanges(dv, true)
	putFile(t, filepath.Join(root, "d.go"), "something else\n")
	tick(d)
	if tl, ok := s.leftIn(cl, slices.IndexFunc(cl.rows, func(r changeRow) bool { return r.path == "d.go" })); !ok || tl.left() != 0 {
		t.Fatalf("left %+v %v", tl, ok)
	}
}

// The second round costs what changed: after a push and a rebase over a
// main that moved the lines, what was reviewed is reviewed, and the page
// says what is new and lists it alone.
func TestReviewAfterAPushAndARebase(t *testing.T) {
	t.Parallel()
	long := numbered(80, nil)
	root := commitRepo(t, map[string]string{"long.txt": long, "d.go": reviewFiles["d.go"], "e.go": reviewFiles["e.go"]}, nil)
	gitIn(t, root, "switch", "-q", "-c", "topic")
	putFile(t, filepath.Join(root, "long.txt"), numbered(80, map[int]string{40: "forty"}))
	putFile(t, filepath.Join(root, "d.go"), reviewEdits["d.go"])
	putFile(t, filepath.Join(root, "e.go"), reviewEdits["e.go"])
	gitIn(t, root, "commit", "-qam", "edits")
	gitIn(t, root, "switch", "-q", "main")
	state := t.TempDir()
	d := launchBranch(t, root, stateAt(state))
	s := d.State()
	cl := openBranch(t, d, "refs/heads/topic")
	for _, r := range cl.rows {
		acc := s.acceptedOf(acceptedKey(cl.reviewID(), r.path))
		for _, key := range cl.reviews[r.path].keys {
			acc[key] = true
		}
	}
	d.Send(key(flatte.KeyDown)) // the user looks
	wantLeft(t, d, cl, "All reviewed")
	if frame := frameText(d.Frame()); strings.Contains(frame, "last looked") {
		t.Fatalf("new to one who never looked:\n%s", frame)
	}

	// main puts lines above long.txt's change, and topic follows with one more.
	putFile(t, filepath.Join(root, "long.txt"), "one\ntwo\n"+long)
	gitIn(t, root, "commit", "-qam", "words")
	gitIn(t, root, "switch", "-q", "topic")
	gitIn(t, root, "rebase", "-q", "main")
	putFile(t, filepath.Join(root, "d.go"), "package a\n\nvar d = 2\n\nvar more = 1\n")
	gitIn(t, root, "commit", "-qam", "more")
	gitIn(t, root, "switch", "-q", "main")
	s.loadBranches(s.shared().each()[0].fx)
	waitFor(t, d, "the push seen", func(*State) bool { return cl.branch.got.Total == 2 })
	branchPageRead(t, d)
	wantLeft(t, d, cl, "1 change left")
	wantIn(t, d, "1 change since you last looked")
	clickText(t, d, "Show Only Their Files", 0, 0, flatte.MouseLeft, 1)
	if got := pageItems(cl); !slices.Equal(got, []string{"d.go"}) {
		t.Fatalf("narrowed to %q", got)
	}
	wantIn(t, d, "1 of 3 files")
	d.Send(nextKey)
	if dv := waitReview(t, d, "d.go"); !strings.Contains(pickedText(dv), "var more") {
		t.Fatalf("picked %q", pickedText(dv))
	}

	// All of it is there after a restart, and nothing is new then.
	s.writeState(s.shared().each()[0].fx)
	d.Settle()
	d.Close()
	d = launchBranch(t, root, stateAt(state))
	waitFor(t, d, "the state", func(s *State) bool { return s.restore.loaded })
	cl = openBranch(t, d, "refs/heads/topic")
	wantLeft(t, d, cl, "1 change left")
	if frame := frameText(d.Frame()); strings.Contains(frame, "last looked") {
		t.Fatalf("still new:\n%s", frame)
	}
}

// A diff open while its branch moves on says it is the older one, and both
// its button and the walk go on in the branch as it is now.
func TestADiffOfABranchThatMovedOn(t *testing.T) {
	t.Parallel()
	for name, on := range map[string]func(*testing.T, *flatest.Driver[State]){
		"button": func(t *testing.T, d *flatest.Driver[State]) { clickTarget(t, d, idReviewLatest) },
		"walk":   func(_ *testing.T, d *flatest.Driver[State]) { d.Send(nextKey) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := teamRepo(t)
			d := launchBranch(t, root)
			s := d.State()
			cl := openBranch(t, d, "refs/heads/topic")
			d.Send(nextKey)
			s.acceptChanges(waitReview(t, d, "b.go"), true)
			d.Send(nextKey)
			waitReview(t, d, "d.go")
			gitIn(t, root, "switch", "-q", "topic")
			putFile(t, filepath.Join(root, "d.go"), "package a\n\nvar d = 3\n")
			gitIn(t, root, "commit", "-qam", "three")
			gitIn(t, root, "switch", "-q", "main")
			s.loadBranches(s.shared().each()[0].fx)
			waitFor(t, d, "the push read", func(*State) bool {
				return cl.branch.got.Total == 3 && !cl.symbolsReading && cl.reviewsRev == cl.reviewRev()
			})
			wantIn(t, d, "The branch has moved on")
			on(t, d)
			waitFor(t, d, "the latest", func(s *State) bool {
				dv := s.shownDiff()
				return dv != nil && dv.path == "d.go" && dv.computed && slices.Contains(dv.work, "var d = 3")
			})
			if frame := frameText(d.Frame()); strings.Contains(frame, "moved on") {
				t.Fatalf("still the older one:\n%s", frame)
			}
		})
	}
}

// movedKeys follow a change to where its lines are, and never take one place
// for another that reads the same.
func TestMovedKeysNeverTakeATwin(t *testing.T) {
	t.Parallel()
	keys := func(base, work string) []string {
		a, b := strings.Split(base, "\n"), strings.Split(work, "\n")
		return movedKeys(a, b, diff.Tidy(a, diff.Lines(a, b)))
	}
	const block = "if x {\n\tone()\n\ttwo()\n\tthree()\n\tfour()\n\tfive()\n}\n"
	base := "a\nb\nc\nd\n" + block + "e\nf\ng\n"
	changed := func(s string, n int) string { // the n-th three()
		parts := strings.SplitN(s, "three()", n+1)
		return strings.Join(parts[:n], "three()") + "THREE()" + parts[n]
	}
	at := keys(base, changed(base, 1))
	if got := keys("new\nlines\n"+base, "new\nlines\n"+changed(base, 1)); len(at) != 1 || !slices.Equal(got, at) {
		t.Fatalf("moved: %q, was %q", got, at)
	}
	if got := keys(base, strings.Replace(base, "three()", "3()", 1)); slices.Equal(got, at) {
		t.Fatal("another text has the same key")
	}
	if got := keys(strings.Replace(base, "two()", "2()", 1), strings.Replace(changed(base, 1), "two()", "2()", 1)); slices.Equal(got, at) {
		t.Fatal("other lines around it, the same key")
	}
	twice := base + block + "h\n"
	first, second := keys(twice, changed(twice, 1)), keys(twice, changed(twice, 2))
	if slices.Equal(first, second) {
		t.Fatal("two places share a key")
	}
	if slices.Equal(first, at) {
		t.Fatal("a place that has a twin now keeps the key it had alone")
	}
}

func TestReviewNarrowsToACommit(t *testing.T) {
	t.Parallel()
	root := teamRepo(t)
	d := launchBranch(t, root)
	s := d.State()
	cl := openBranch(t, d, "refs/heads/topic")
	if strings.Contains(frameText(d.Frame()), "The first nine") {
		t.Fatal("a message is open before it is chosen")
	}
	clickText(t, d, "Count from ten", 0, 0, flatte.MouseLeft, 1)
	if got := pageItems(cl); !slices.Equal(got, []string{"b.go", "Tests:b_test.go"}) {
		t.Fatalf("the first commit's: %q", got)
	}
	wantIn(t, d, "The first nine were taken.")
	wantLeft(t, d, cl, "3 changes left + 4 mechanical") // of the branch, not of the commit
	// By keyboard: up from the first file to the commits, and off again.
	d.Send(key(flatte.KeyHome))
	d.Send(key(flatte.KeyUp))
	d.Send(key(flatte.KeyUp))
	if !strings.HasPrefix(cl.brief.at, idBriefCommit) {
		t.Fatalf("the keyboard is at %q", cl.brief.at)
	}
	d.Send(key(flatte.KeyEnter))
	if len(cl.items) != 4 {
		t.Fatalf("all again: %q", pageItems(cl))
	}
	// The walk goes through the commit's files, then the others: it never
	// calls the branch reviewed for a commit's sake.
	d.Send(key(flatte.KeyUp))
	clickText(t, d, "wip", 0, 0, flatte.MouseLeft, 1)
	for _, p := range []string{"d.go", "b.go"} {
		d.Send(nextKey)
		s.acceptChanges(waitReview(t, d, p), true)
	}
}

// The branch checked out has what is not committed, said and left out at
// will.
func TestReviewTheCurrentBranchWithItsUncommittedWork(t *testing.T) {
	t.Parallel()
	root := teamRepo(t)
	gitIn(t, root, "switch", "-q", "topic")
	putFile(t, filepath.Join(root, "new.go"), "package a\n")
	d := launchBranch(t, root)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mReviewBranch})
	wantIn(t, d, "Review which branch?")
	d.Send(key(flatte.KeyEnter)) // the one checked out comes first
	cl := branchPageRead(t, d)
	wantIn(t, d, "What is not committed in 1 file is included")
	if len(cl.rows) != 6 || cl.fixed() {
		t.Fatalf("%d files", len(cl.rows))
	}
	putFile(t, filepath.Join(root, "new.go"), "package a\n\nvar n = 1\n") // followed as a session's files are
	waitFor(t, d, "the edit", func(*State) bool {
		tick(d)
		i := slices.IndexFunc(cl.rows, func(r changeRow) bool { return r.path == "new.go" })
		return i >= 0 && cl.rows[i].Added == 3
	})
	clickText(t, d, "Leave Out", 0, 0, flatte.MouseLeft, 1)
	branchPageRead(t, d)
	wantIn(t, d, "What is not committed in 1 file is left out")
	if len(cl.rows) != 5 || !cl.fixed() || s.shownChanges() != cl {
		t.Fatalf("%d files", len(cl.rows))
	}
}

func TestReviewBaseIsTheUsersChoice(t *testing.T) {
	t.Parallel()
	root := teamRepo(t)
	gitIn(t, root, "branch", "release", "topic~1")
	d := launchBranch(t, root)
	cl := openBranch(t, d, "refs/heads/topic")
	clickTarget(t, d, idBriefBase+briefMore)
	wantIn(t, d, "Compare topic with")
	typeText(d, "rel")
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the other base", func(*State) bool { return cl.branch.got.Base == "refs/heads/release" })
	branchPageRead(t, d)
	wantIn(t, d, "topic compared with release")
	if len(cl.rows) != 3 || cl.branch.got.Total != 1 {
		t.Fatalf("%+v", cl.rows)
	}
	// With nothing to compare it says so, and asks.
	d2 := launchBranch(t, commitRepo(t, map[string]string{"a": "a\n"}, nil))
	waitFor(t, d2, "the branches", func(s *State) bool { return s.branches.info.Top != "" && s.branches.tree != nil })
	d2.Send(flatte.MenuEvent{ID: actBranchReview + actSep + "refs/heads/main"})
	waitFor(t, d2, "the refusal", func(s *State) bool { cl := s.shownChanges(); return cl != nil && cl.err != nil })
	wantIn(t, d2, "No main branch to compare with")
	d2.Send(key(flatte.KeyEnter))
	if !d2.State().refPick.open {
		t.Fatal("Enter does not choose a base")
	}
}

func TestReviewStandingIsSaid(t *testing.T) {
	t.Parallel()
	root := teamRepo(t)
	putFile(t, filepath.Join(root, "d.go"), "package a\n\nvar d = 9\n")
	gitIn(t, root, "commit", "-qam", "nine")
	d := launchBranch(t, root)
	cl := openBranch(t, d, "refs/heads/topic")
	if cl.branch.standing.Merge == vcs.MergeUnknown {
		wantIn(t, d, "not known")
		return
	}
	wantIn(t, d, "1 commit behind main, conflicts in d.go")
	for st, want := range map[*vcs.BaseStanding]string{
		nil:                                "Checking whether it merges…",
		{Behind: -1}:                       "Git could not tell how it stands against main",
		{Behind: 2}:                        "2 commits behind main; whether it merges is not known (git 2.38 or later can tell)",
		{Behind: 2, Merge: vcs.MergeClean}: "2 commits behind main, merges cleanly",
		{Behind: 0, Merge: vcs.MergeClean}: "Up to date with main",
	} {
		if got := (&branchReview{standing: st}).stands("main"); got != want {
			t.Errorf("%+v: %q", st, got)
		}
	}
}

// GitHub is asked only when the user presses for it, and what it cannot do
// takes one line.
func TestPullRequestIsAskedForByHand(t *testing.T) {
	t.Parallel()
	root := teamRepo(t)
	gitIn(t, root, "remote", "add", "origin", t.TempDir())
	var asked []string
	var says error
	d := launchBranch(t, root, func(d *deps) {
		d.pullRequest = func(_ context.Context, _, branch string) (vcs.PullInfo, error) {
			asked = append(asked, branch)
			return vcs.PullInfo{Number: 12, Title: "Count from ten", Body: "Nine are **taken**.", Author: "ana", State: "OPEN", Base: "release", Comments: 2,
				Checks: []vcs.PullCheck{{Name: "test", Outcome: vcs.CheckPassed}, {Name: "lint", Outcome: vcs.CheckFailed}}}, says
		}
	})
	openBranch(t, d, "refs/heads/topic")
	d.Send(nextKey)
	d.Settle()
	cl := openBranch(t, d, "refs/heads/topic")
	if len(asked) != 0 {
		t.Fatal("asked by itself")
	}
	for err, want := range map[error]string{
		vcs.ErrNoGH: "The GitHub CLI (gh) is not installed (only the pull request needs it)", vcs.ErrNoPull: "No pull request for this branch",
		errors.New("x"): "X", nil: "#12 Count from ten",
	} {
		says = err
		clickTarget(t, d, idBriefPull+briefMore)
		waitFor(t, d, "the answer", func(*State) bool { return !cl.branch.pull.loading })
		wantIn(t, d, want)
		if err == nil {
			wantIn(t, d, "Open by ana · for release · failed: lint · 1 check passed · 2 comments")
			wantIn(t, d, "Nine are taken.")
		}
	}
	if !slices.Equal(asked, []string{"topic", "topic", "topic", "topic"}) {
		t.Fatalf("asked %q", asked)
	}
}

// Comments on a branch are kept with it, and go out as one Markdown message:
// to copy, or to an agent, with the code in it, as the disk has another.
func TestCommentsOnABranch(t *testing.T) {
	t.Parallel()
	root := teamRepo(t)
	state := t.TempDir()
	d := launchBranch(t, root, stateAt(state))
	s := d.State()
	openBranch(t, d, "refs/heads/topic")
	d.Send(nextKey)
	waitReview(t, d, "b.go")
	d.Send(flatte.MenuEvent{ID: mComment})
	typeText(d, "Why ten?")
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModCtrl})
	d.Settle()
	wantIn(t, d, "Why ten?")
	if len(s.agents.sessions) != 0 {
		t.Fatalf("sessions %v", s.agents.sessions)
	}
	d.Send(flatte.MenuEvent{ID: mSendComments})
	waitFor(t, d, "the message", func(s *State) bool { return s.send.open })
	want := "Review comment on `topic`:\n\n`b.go:3`:\n```go\nfunc b() int { return 10 }\n```\nWhy ten?"
	if got := s.send.text.Value(); got != want {
		t.Fatalf("message\n%s\nwant\n%s", got, want)
	}
	if frame := frameText(d.Frame()); strings.Contains(frame, "Type into Prompt") || !strings.Contains(frame, "As Markdown") {
		t.Fatalf("the sheet:\n%s", frame)
	}
	// For an agent it is the same place, not a mention: that would read the
	// file on disk, which is main's.
	s.agents.sessions["x"] = &agent.Session{ID: "x", Agent: agent.Claude, State: agent.Idle, Cwd: root}
	s.send.to = "x"
	s.composeSend()
	if got := s.send.text.Value(); got != strings.Replace(want, "`b.go:3`", "b.go:3", 1) {
		t.Fatalf("to an agent:\n%s", got)
	}
	delete(s.agents.sessions, "x")
	s.send.to = sendCopied
	s.composeSend()
	d.Send(key(flatte.KeyEscape))
	s.writeState(s.shared().each()[0].fx)
	d.Settle()
	d.Close()
	d = launchBranch(t, root, stateAt(state))
	waitFor(t, d, "the state", func(s *State) bool { return s.restore.loaded })
	if s = d.State(); len(s.agents.comments) != 1 || len(s.agents.sessions) != 0 {
		t.Fatalf("kept %+v, sessions %v", s.agents.comments, s.agents.sessions)
	}
	openBranch(t, d, "refs/heads/topic")
	wantIn(t, d, "Why ten?")
}

func TestBranchReviewIDIsTheBranchs(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	for _, c := range []struct {
		ref, dir string
		remotes  []string
		want     string
	}{
		{"refs/heads/fix/a", "", nil, "branch:fix/a"},
		{"refs/remotes/origin/fix/a", "", []string{"origin", "fork"}, "branch:fix/a"},
		{"refs/remotes/fork/fix/a", "", []string{"origin", "fork"}, "branch:fork/fix/a"},
		{"refs/remotes/up/fix/a", "", []string{"up"}, "branch:fix/a"},
		{"refs/heads/fix/a", "sub", nil, "branch:sub:fix/a"},
	} {
		got := s.branchReviewID(filepath.Join(s.rootAbs(), c.dir), c.ref, c.remotes)
		if got != c.want || !strings.HasSuffix(got, branchReviewName(got)) || strings.Contains(branchReviewName(got), ":") {
			t.Errorf("%s in %q: %q, want %q", c.ref, c.dir, got, c.want)
		}
	}
}

func TestOldBranchReviewsAreForgottenButNotTheirComments(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.reviewed = map[string]*restore.BranchReview{}
	for i := range maxBranchReviews + 3 {
		id := restore.BranchReviewID(fmt.Sprintf("b%02d", i))
		s.reviewed[id] = &restore.BranchReview{ID: id, Last: time.Unix(int64(i), 0)}
		s.acceptedOf(acceptedKey(id, "a.go"))["k"] = true
	}
	s.agents.comments = []restore.Comment{{ID: "c", Session: "branch:b01", Body: "x"}}
	s.pruneBranchReviews()
	if s.reviewed["branch:b00"] != nil || s.reviewed["branch:b02"] != nil || s.reviewed["branch:b01"] == nil || s.reviewed["branch:b03"] == nil || len(s.agents.accepted) != maxBranchReviews+1 {
		t.Fatalf("%d kept, %d marked", len(s.reviewed), len(s.agents.accepted))
	}
	s.dropBranchReviews()
	if len(s.agents.accepted)+len(s.agents.comments)+len(s.reviewed) != 0 {
		t.Fatal("another workspace has them")
	}
}

// A submodule the branch moved is not compared, so never called reviewed.
func TestReviewSaysWhatItDidNotCompare(t *testing.T) {
	t.Parallel()
	root := teamRepo(t)
	gitIn(t, root, "switch", "-q", "topic")
	gitIn(t, root, "update-index", "--add", "--cacheinfo", "160000,"+gitOut(t, root, "rev-parse", "HEAD")+",sub")
	gitIn(t, root, "commit", "-qm", "sub")
	gitIn(t, root, "switch", "-qf", "main")
	d := launchBranch(t, root)
	s := d.State()
	cl := openBranch(t, d, "refs/heads/topic")
	for _, r := range cl.rows {
		if review := cl.reviews[r.path]; review != nil {
			for _, key := range review.keys {
				s.acceptedOf(acceptedKey(cl.reviewID(), r.path))[key] = true
			}
		}
	}
	wantLeft(t, d, cl, "1 file not compared")
}

func TestCommandReviewsABranchByName(t *testing.T) {
	t.Parallel()
	root := realPath(teamRepo(t))
	info := vcs.BranchState{Local: []vcs.Branch{{Name: "a"}}, Remote: []vcs.Branch{{Name: "origin/x"}, {Name: "origin/two"}, {Name: "fork/two"}}, Remotes: []string{"origin", "fork"}}
	for name, want := range map[string]string{"a": "refs/heads/a", "origin/x": "refs/remotes/origin/x", "x": "refs/remotes/origin/x", "two": "", "none": ""} {
		if got := branchNamed(info, name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	d, sh := launchShell(t, root)
	sh.keyWindow().s.agents.sessions = agent.Sessions{"topical": {ID: "topical", Goal: "x", Places: []agent.Place{{Top: root}}}}
	req := asking("review", false, askedFile(root))
	req.Session = "topic"
	_, r := ask(t, d, req)
	if r.Error != "" || r.What != "Reviewing topic" {
		t.Fatalf("%+v", r)
	}
	if cl := sh.keyWindow().s.shownChanges(); cl == nil || cl.branch == nil || cl.branch.ref != "refs/heads/topic" {
		t.Fatalf("shows %+v", cl)
	}
	req.Session = "topica"
	if _, r = ask(t, d, req); r.What != "Reviewing “x”" {
		t.Fatalf("a session's: %+v", r)
	}
}

// bigBranch is a repository whose branch topic has 200 commits over 500
// files.
func bigBranch(t *testing.T) string {
	t.Helper()
	files := map[string]string{}
	for i := range 500 {
		files[fmt.Sprintf("pkg%02d/file%03d.go", i%20, i)] = fmt.Sprintf("package p\n\nfunc f%d() int {\n\treturn %d\n}\n", i, i)
	}
	root := commitRepo(t, files, nil)
	gitIn(t, root, "switch", "-q", "-c", "topic")
	for c := range 200 {
		for i := c * 5 / 2; i < (c+1)*5/2; i++ {
			name := filepath.Join(root, fmt.Sprintf("pkg%02d/file%03d.go", i%20, i))
			if err := os.WriteFile(name, []byte(fmt.Sprintf("package p\n\nfunc f%d() int {\n\treturn %d\n}\n", i, i+1)), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		gitIn(t, root, "commit", "-qam", fmt.Sprintf("Step %d", c))
	}
	gitIn(t, root, "switch", "-q", "main")
	return root
}

// A long branch lists the rows near the view alone, and every one is where
// it would be: the last is reached, by keyboard and wheel.
func TestALongBranchIsListedNearTheView(t *testing.T) {
	t.Parallel()
	root := bigBranch(t)
	d := launchBranch(t, root)
	s := d.State()
	cl := openBranch(t, d, "refs/heads/topic")
	if len(cl.rows) != 500 || cl.branch.got.Total != 200 {
		t.Fatalf("%d files, %d commits", len(cl.rows), cl.branch.got.Total)
	}
	drawn := func() int {
		n := 0
		for id := range s.rects {
			if strings.HasPrefix(id, changeRowPrefix) {
				n++
			}
		}
		return n
	}
	height := s.rects[idChangesContent].H
	if n := drawn(); n == 0 || n > 200 {
		t.Fatalf("%d rows laid out", n)
	}
	d.Send(key(flatte.KeyEnd))
	d.Settle()
	last := cl.items[len(cl.items)-1]
	if frame := frameText(d.Frame()); !strings.Contains(frame, cl.rows[last.row].Path) {
		t.Fatalf("End does not show %s:\n%s", cl.rows[last.row].Path, frame)
	}
	if got := s.rects[idChangesContent].H; got != height {
		t.Fatalf("the page is %d lines tall at its end, %d at its start", got, height)
	}
}

// branchReviewSnapshot is the design snapshot's branch review: part of it
// reviewed, then pushed to, a commit chosen, its pull request read.
func branchReviewSnapshot(t *testing.T) *State {
	t.Helper()
	root := teamRepo(t)
	gitIn(t, root, "remote", "add", "origin", t.TempDir())
	putFile(t, filepath.Join(root, "main.go"), "package a\n")
	gitIn(t, root, "add", ".")
	gitIn(t, root, "commit", "-qm", "main goes on")
	d := launchBranch(t, root, func(d *deps) {
		d.pullRequest = func(context.Context, string, string) (vcs.PullInfo, error) {
			return vcs.PullInfo{Number: 128, Title: "Count from ten", Body: "The first nine are **taken** by the old importer, so new ones start at ten.", Author: "ana", State: "OPEN", Base: "main", Comments: 2, Reviews: 1,
				Head: gitOut(t, root, "rev-parse", "topic"), Checks: []vcs.PullCheck{{Name: "test", Outcome: vcs.CheckPassed}, {Name: "lint", Outcome: vcs.CheckFailed}}}, nil
		}
	})
	s := d.State()
	cl := openBranch(t, d, "refs/heads/topic")
	for _, p := range []string{"b.go", "aa.go"} {
		for _, key := range cl.reviews[p].keys {
			s.acceptedOf(acceptedKey(cl.reviewID(), p))[key] = true
		}
	}
	d.Send(key(flatte.KeyHome))
	gitIn(t, root, "switch", "-q", "topic")
	putFile(t, filepath.Join(root, "d.go"), "package a\n\nvar d = 2\n\nvar more = 1\n")
	putFile(t, filepath.Join(root, "b_test.go"), "package a\n\nvar tested = 3\n")
	gitIn(t, root, "commit", "-qam", "Address the review\n\nThe test checks the third one, as Li asked.")
	gitIn(t, root, "switch", "-q", "main")
	s.loadBranches(s.shared().each()[0].fx)
	waitFor(t, d, "the push seen", func(*State) bool { return cl.branch.got.Total == 3 })
	branchPageRead(t, d)
	s.agents.clock = time.Now().Add(3 * time.Hour)
	clickTarget(t, d, idBriefPull+briefMore)
	waitFor(t, d, "the pull request", func(*State) bool { return cl.branch.pull.loaded })
	clickText(t, d, "Address the review", 0, 0, flatte.MouseLeft, 1)
	return s
}
