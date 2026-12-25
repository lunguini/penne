package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
)

// stepUntil waits for path's diff, landed on a change (at, from 1).
func stepUntil(t *testing.T, d *flatest.Driver[State], path string, at int) *diffView {
	t.Helper()
	d.Settle()
	waitFor(t, d, "the diff of "+path, func(s *State) bool {
		dv := s.shownDiff()
		return dv != nil && dv.path == path && dv.computed && dv.pending == nil && dv.land == 0
	})
	dv := d.State().shownDiff()
	if dv.at != at {
		t.Fatalf("%s is at change %d, not %d", path, dv.at, at)
	}
	return dv
}

func stepRepo(t *testing.T) string {
	t.Helper()
	root := commitRepo(t, map[string]string{"a.txt": eightLines, "b.txt": eightLines, "c.txt": eightLines}, nil)
	both := strings.Replace(eighth("eight"), "1", "one", 1)
	writeAll(t, root, map[string]string{"a.txt": both, "b.txt": both, "c.txt": both})
	return root
}

var (
	f7      = flatte.KeyEvent{Key: flatte.KeyF7}
	shiftF7 = flatte.KeyEvent{Key: flatte.KeyF7, Mod: flatte.ModShift}
	altNext = flatte.KeyEvent{Key: flatte.KeyRight, Mod: flatte.ModAlt}
	altPrev = flatte.KeyEvent{Key: flatte.KeyLeft, Mod: flatte.ModAlt}
)

// walkFiles goes through a.txt, b.txt and c.txt with F7 from a's first
// change, and back.
func walkFiles(t *testing.T, d *flatest.Driver[State]) {
	t.Helper()
	s := d.State()
	stepUntil(t, d, "a.txt", 1)
	d.Send(f7)
	stepUntil(t, d, "a.txt", 2)
	d.Send(f7)
	if s.notice != "Next: b.txt" || s.shownDiff().path != "a.txt" {
		t.Fatalf("at the last change: %q in %s", s.notice, s.shownDiff().path)
	}
	d.Send(shiftF7) // another way: what was said is off
	stepUntil(t, d, "a.txt", 1)
	d.Send(f7)
	d.Send(f7)
	d.Send(f7)
	stepUntil(t, d, "b.txt", 1)
	tabs := len(s.activeTabs())
	d.Send(altNext)
	stepUntil(t, d, "c.txt", 1)
	if len(s.activeTabs()) != tabs {
		t.Fatalf("a tab for every file: %d, then %d", tabs, len(s.activeTabs()))
	}
	d.Send(altNext)
	if s.notice != "This is the last file" {
		t.Fatalf("past the last file: %q", s.notice)
	}
	d.Send(f7)
	d.Send(f7)
	if s.notice != "No more changes below" {
		t.Fatalf("past the last change: %q", s.notice)
	}
	d.Send(shiftF7)
	d.Send(shiftF7)
	if s.notice != "Previous: b.txt" {
		t.Fatalf("at the first change: %q", s.notice)
	}
	d.Send(shiftF7)
	stepUntil(t, d, "b.txt", 2)
	d.Send(altPrev)
	stepUntil(t, d, "a.txt", 1)
}

func TestStepThroughChangedFiles(t *testing.T) {
	t.Parallel()
	d := openWorkspace(t, stepRepo(t), 120)
	d.Send(flatte.MenuEvent{ID: mChangedFiles})
	waitFor(t, d, "the list", func(s *State) bool { cl := s.shownChanges(); return cl != nil && len(cl.items) == 3 })
	d.Send(f7)
	walkFiles(t, d)

	// On the list, a file chosen is the one it opens; ⇧F7 at its last change.
	d.Send(flatte.MenuEvent{ID: mChangedFiles})
	d.Settle()
	cl := d.State().shownChanges()
	cl.selectPath("b.txt")
	cl.touched = true
	d.Send(shiftF7)
	stepUntil(t, d, "b.txt", 2)
}

func TestStepThroughFilesToCommit(t *testing.T) {
	t.Parallel()
	root := stepRepo(t)
	d := openWorkspace(t, root, 120)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mCommit})
	waitFor(t, d, "the files", func(s *State) bool { return len(s.commit.rows) >= 4 })
	s.commit.typing = false
	d.Send(f7)
	walkFiles(t, d)

	gitIn(t, root, "add", "b.txt", "c.txt") // each group is its own walk
	d.Send(flatte.MenuEvent{ID: mCommit})
	d.Settle()
	waitFor(t, d, "the groups", func(s *State) bool { return len(s.commit.work.Entries) == 3 && s.commit.staged() })
	if run := s.filesToCommit(stagedRev, "b.txt", flatte.Effects[State]{}); run.n != 2 || run.at != 0 {
		t.Fatalf("staged: %+v", run)
	}
}

func TestStepThroughACommitsFiles(t *testing.T) {
	t.Parallel()
	root := stepRepo(t)
	gitIn(t, root, "commit", "-qam", "both ends")
	d := openWorkspace(t, root, 120)
	d.Send(flatte.MenuEvent{ID: mGitLog})
	waitFor(t, d, "the commit", func(s *State) bool { return len(s.gitLog.detail.files) == 3 })
	d.Send(f7)
	walkFiles(t, d)
}

// A branch's review: its changes, then the next file of its page.
func TestStepThroughABranchsFiles(t *testing.T) {
	t.Parallel()
	root := stepRepo(t)
	gitIn(t, root, "switch", "-qc", "topic")
	gitIn(t, root, "commit", "-qam", "both ends")
	d := openWorkspace(t, root, 120)
	s := d.State()
	openBranch(t, d, "refs/heads/topic")
	cl := branchPageRead(t, d)
	first := cl.rows[cl.pageOrder()[0]].path
	d.Send(f7)
	stepUntil(t, d, first, 1)
	if !s.shownDiff().reviewing() {
		t.Fatal("not a review's diff")
	}
	d.Send(f7)
	d.Send(f7)
	d.Send(f7)
	stepUntil(t, d, cl.rows[cl.pageOrder()[1]].path, 1)
}
