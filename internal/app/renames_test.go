package app

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/vcs"
)

// movedText is lines enough for git to know the file again.
var movedText = numbered(60, nil)

// A session that moves a file it edits, or its shell does, has one row for
// it with one diff; what was accepted and said under the old name stays, and
// Reject takes the picked change out under the new one.
func TestSessionRenamesAFile(t *testing.T) {
	t.Parallel()
	a := follow(t, gitWorkspace(t, map[string]string{"old.txt": movedText, "b.txt": listBase, "still.txt": numbered(50, nil)}, nil))
	s := a.d.State()
	a.start()
	a.edit("old.txt", numbered(60, map[int]string{5: "FIVE"}))
	cl, _ := a.page()
	s.openChange(cl, 0, a.fx)
	dv := waitReview(t, a.d, "old.txt")
	dv.pickChange(0)
	a.d.Send(flatte.MenuEvent{ID: mComment})
	typeText(a.d, "Why five?")
	a.d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModCtrl})
	a.d.Settle()
	s.acceptChanges(s.shownDiff(), true)

	// Its shell moves it, with a file it did not touch: git was not told.
	a.shell("mkdir -p dir && mv old.txt dir/new.txt && mv still.txt dir/still.txt")
	waitFor(t, a.d, "the move listed", func(*State) bool {
		return cl.rowOf("old.txt") >= 0 && cl.rows[cl.rowOf("old.txt")].path == "dir/new.txt"
	})
	wantIn(t, a.d, "Now dir/new.txt") // the diff of the old name says where it went
	clickTarget(t, a.d, idReviewLatest)
	dv = waitReview(t, a.d, "dir/new.txt")
	if dv.base.New || dv.unsure != "" || len(dv.hunks()) != 1 || !s.reviewAccepted(dv)[dv.hunkKeys()[0]] {
		t.Fatalf("new %v, unsure %q, %d changes, accepted %v", dv.base.New, dv.unsure, len(dv.hunks()), s.reviewAccepted(dv))
	}
	wantIn(t, a.d, "old.txt → dir/new.txt", "Why five?", "1 of 1 accepted")

	cl, got := a.page()
	if want := "1 file changed by this session (uncommitted)\nR dir/new.txt +1 -1\n1 more file changed since the session began"; got != want {
		t.Fatalf("page\n%s\nwant\n%s", got, want)
	}
	if m := morePaths(cl); len(m) != 1 || m[0] != "R dir/still.txt" {
		t.Fatalf("more %q", m)
	}
	wantIn(t, a.d, "old.txt → dir/new.txt")
	if c := s.agents.comments[0]; c.Path != "dir/new.txt" || c.Now.Line != 4 {
		t.Fatalf("the comment is at %+v", c)
	}

	// It goes on editing under the new name; the reject is of that alone.
	a.edit("dir/new.txt", numbered(60, map[int]string{5: "FIVE", 40: "FORTY"}))
	cl, _ = a.page()
	wantLeft(t, a.d, cl, "1 change left")
	a.d.Send(nextKey)
	dv = waitReview(t, a.d, "dir/new.txt")
	if dv.unsure != "" || pickedText(dv) != "FORTY" {
		t.Fatalf("unsure %q, picked %q", dv.unsure, pickedText(dv))
	}
	if frame := frameText(a.d.Frame()); strings.Contains(frame, "Reject All") {
		t.Fatalf("offers to reject the move:\n%s", frame)
	}
	clickTarget(t, a.d, idReviewReject)
	waitFor(t, a.d, "the reject", func(*State) bool {
		data, _ := os.ReadFile(filepath.Join(a.root, "dir/new.txt"))
		return string(data) == numbered(60, map[int]string{5: "FIVE"})
	})
	if _, err := os.Stat(filepath.Join(a.root, "old.txt")); err == nil {
		t.Fatal("the old file came back")
	}

	// Moved back, it is the file it was, reviewed as it was.
	a.shell("mv dir/new.txt old.txt")
	waitFor(t, a.d, "the file back", func(*State) bool { return cl.rowOf("old.txt") >= 0 && cl.rows[cl.rowOf("old.txt")].old == "" })
	cl, _ = a.page()
	wantLeft(t, a.d, cl, "All its edits reviewed")
	if c := s.agents.comments[0]; c.Path != "old.txt" {
		t.Fatalf("the comment stays at %s", c.Path)
	}
}

// A file with the user's uncommitted edits when the session began is not
// paired: what it was is not in the commit.
func TestSessionMovesTheUsersEdits(t *testing.T) {
	t.Parallel()
	a := follow(t, gitWorkspace(t, map[string]string{"old.txt": movedText}, map[string]string{"old.txt": numbered(60, map[int]string{9: "mine"})}))
	a.start()
	a.edit("old.txt", numbered(60, map[int]string{9: "mine", 5: "FIVE"}))
	a.shell("mv old.txt new.txt")
	cl, got := a.page()
	if want := "1 file changed by this session (uncommitted)\nD old.txt +0 -60\n1 more file changed since the session began"; got != want || cl.rows[1].path != "new.txt" {
		t.Fatalf("page\n%s", got)
	}
}

// A branch's renamed file is one row, a pure rename needs no judgement, and
// a rename pushed later leaves reviewed what was.
func TestBranchRenamesAFile(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, map[string]string{"pkg/old.txt": movedText, "same.txt": numbered(50, nil), "d.go": reviewFiles["d.go"]}, nil)
	gitIn(t, root, "switch", "-q", "-c", "topic")
	putFile(t, filepath.Join(root, "pkg/old.txt"), numbered(60, map[int]string{5: "FIVE"}))
	gitIn(t, root, "commit", "-qam", "Shout")
	gitIn(t, root, "switch", "-q", "main")
	d := launchBranch(t, root)
	s := d.State()
	cl := openBranch(t, d, "refs/heads/topic")
	for _, key := range cl.reviews["pkg/old.txt"].keys {
		s.acceptedOf(acceptedKey(cl.reviewID(), "pkg/old.txt"))[key] = true
	}
	d.Send(key(flatte.KeyDown)) // the user looks
	gitIn(t, root, "switch", "-q", "topic")
	gitIn(t, root, "mv", "pkg/old.txt", "pkg/new.txt")
	gitIn(t, root, "mv", "same.txt", "pkg/same.txt")
	gitIn(t, root, "commit", "-qm", "Names")
	gitIn(t, root, "switch", "-q", "main")
	s.loadBranches(s.shared().each()[0].fx)
	waitFor(t, d, "the push seen", func(*State) bool { return cl.branch.got.Total == 2 })
	branchPageRead(t, d)
	if got := pageItems(cl); len(got) != 2 || got[0] != "pkg/new.txt" || got[1] != "1 file with only new file names" {
		t.Fatalf("page %q", got)
	}
	wantLeft(t, d, cl, "All reviewed")
	wantIn(t, d, "pkg/old.txt → new.txt", "2 changes since you last looked", "2 files changed")
	clickText(t, d, "Shout", 0, 0, flatte.MouseLeft, 1) // the commit knows it by its old name
	if got := pageItems(cl); len(got) != 1 || got[0] != "pkg/new.txt" {
		t.Fatalf("narrowed %q", got)
	}
	clickText(t, d, "Shout", 0, 0, flatte.MouseLeft, 1)
	s.openChange(cl, cl.rowOf("pkg/new.txt"), s.shared().each()[0].fx)
	if dv := waitReview(t, d, "pkg/new.txt"); dv.added != 1 || dv.removed != 1 {
		t.Fatalf("+%d −%d", dv.added, dv.removed)
	}
	wantIn(t, d, "old.txt → new.txt", "1 of 1 accepted")
	s.openChange(cl, cl.rowOf("pkg/same.txt"), s.shared().each()[0].fx)
	waitReview(t, d, "pkg/same.txt")
	wantIn(t, d, "Only its name changed")
}

// In the Commit pane a staged rename is one row, unstaged whole.
func TestCommitPaneRenames(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, map[string]string{"old.txt": movedText}, nil)
	gitIn(t, root, "mv", "old.txt", "new.txt")
	putFile(t, filepath.Join(root, "new.txt"), numbered(60, map[int]string{5: "FIVE"}))
	gitIn(t, root, "add", "new.txt")
	for name, unstage := range map[string]func(*testing.T, *flatest.Driver[State], int){
		"row": func(t *testing.T, d *flatest.Driver[State], i int) {
			clickTarget(t, d, commitRowPrefix+strconv.Itoa(i)+commitActSuffix)
		},
		"diff": func(t *testing.T, d *flatest.Driver[State], _ int) { clickTarget(t, d, idStageFile) },
	} {
		d := launch(t, root)
		d.Resize(160, 60)
		openCommitPane(t, d)
		s := d.State()
		i := commitRowIndex(s, vcs.Staged, "new.txt")
		if i < 0 || len(s.commit.work.Entries) != 1 {
			t.Fatalf("%+v", s.commit.work.Entries)
		}
		wantIn(t, d, "old.txt → new.txt")
		clickTarget(t, d, commitRowPrefix+strconv.Itoa(i))
		waitFor(t, d, "the diff", func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.computed })
		if dv := s.shownDiff(); dv.added != 1 || dv.removed != 1 {
			t.Fatalf("%s: +%d −%d", name, dv.added, dv.removed)
		}
		unstage(t, d, i)
		waitFor(t, d, "both unstaged", func(s *State) bool {
			return inArea(vcs.Unstaged, "old.txt")(s) && inArea(vcs.Untracked, "new.txt")(s) && !s.commit.staged()
		})
		gitIn(t, root, "add", "-A")
	}
}

// Changes made in the user's own working tree pair the same way.
func TestChangedFilesPairRenames(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, map[string]string{"old.txt": movedText}, nil)
	if err := os.Rename(filepath.Join(root, "old.txt"), filepath.Join(root, "new.txt")); err != nil {
		t.Fatal(err)
	}
	putFile(t, filepath.Join(root, "new.txt"), numbered(60, map[int]string{5: "FIVE"}))
	d := launch(t, root)
	d.Resize(160, 50)
	d.Send(flatte.MenuEvent{ID: mChangedFiles})
	waitFor(t, d, "the list", func(s *State) bool { cl := s.shownChanges(); return cl != nil && cl.loaded })
	wantIn(t, d, "old.txt → new.txt", "1 file changed since HEAD")
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the diff", func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.computed })
	if dv := d.State().shownDiff(); dv.added != 1 || dv.removed != 1 {
		t.Fatalf("+%d −%d", dv.added, dv.removed)
	}
}
