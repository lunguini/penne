package app

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/testgit"
	"github.com/lunguini/penne/internal/vcs"
)

// remoteWorkspace is a repository whose main tracks a bare origin, and
// another clone of origin, as a colleague has.
func remoteWorkspace(t *testing.T) (root, theirs string) {
	t.Helper()
	root = commitRepo(t, map[string]string{"a.txt": "base\n"}, nil)
	remote := filepath.Join(t.TempDir(), "origin.git")
	testgit.Run(t, "", "init", "--bare", "-q", "-b", "main", remote)
	gitIn(t, root, "remote", "add", "origin", remote)
	gitIn(t, root, "push", "-q", "-u", "origin", "main")
	theirs = filepath.Join(t.TempDir(), "theirs")
	testgit.Run(t, "", "clone", "-q", remote, theirs)
	return root, theirs
}

func commitEmpty(t *testing.T, dir, subject string) {
	t.Helper()
	gitIn(t, dir, "commit", "-q", "--allow-empty", "-m", subject)
}

// gitDoes runs a Git command of the menu and waits until it has ended and
// the branches are read again.
func gitDoes(t *testing.T, d *flatest.Driver[State], id string) {
	t.Helper()
	d.Send(flatte.MenuEvent{ID: id})
	d.Settle()
}

func TestRejectedPushOffersPull(t *testing.T) {
	t.Parallel()
	root, theirs := remoteWorkspace(t)
	commitEmpty(t, theirs, "theirs")
	gitIn(t, theirs, "push", "-q", "origin", "main")
	commitEmpty(t, root, "mine")
	d := openWorkspace(t, root, 120)
	s := d.State()

	gitDoes(t, d, mPush)
	dialog, ok := d.Dialog()
	if !ok || dialog.Alert == nil || dialog.Alert.Title != "Push rejected" || dialog.Alert.Message != "origin/main has commits you do not have." || dialog.Alert.Buttons[0] != "Pull" {
		t.Fatalf("dialog = %+v, %v (err %q)", dialog.Alert, ok, s.branches.err)
	}
	d.Answer(flatte.DialogResult{Button: 1}) // Cancel: the status bar goes on saying it
	d.Settle()
	const said = "Push rejected: origin/main has commits you do not have"
	if text := frameText(d.Frame()); !strings.Contains(text, said) || strings.Contains(text, "Git: ") {
		t.Fatalf("no %q:\n%s", said, text)
	}
	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	if !s.branches.open || !strings.Contains(frameText(d.Frame()), "Push rejected") {
		t.Fatalf("the branches lost it:\n%s", frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyEscape))

	gitDoes(t, d, mPush)
	d.Answer(flatte.DialogResult{Button: 0}) // Pull
	d.Settle()
	waitFor(t, d, "the pull", func(s *State) bool { return s.notice == "Pulled 1 commit from origin/main" })
	if got := gitOut(t, root, "log", "--format=%s", "-3"); !strings.Contains(got, "theirs") || !strings.Contains(got, "mine") {
		t.Fatalf("log = %q", got)
	}
	if !strings.Contains(frameText(d.Frame()), "Pulled 1 commit from origin/main") {
		t.Fatalf("not said:\n%s", frameText(d.Frame()))
	}

	gitDoes(t, d, mPush)
	waitFor(t, d, "the push", func(s *State) bool { return s.notice == "Pushed 2 commits to origin/main" })
	gitDoes(t, d, mPush)
	waitFor(t, d, "nothing to push", func(s *State) bool { return s.notice == "Already up to date" })
}

func TestFetchSaysWhatIsNew(t *testing.T) {
	t.Parallel()
	root, theirs := remoteWorkspace(t)
	for _, subject := range []string{"one", "two", "three"} {
		commitEmpty(t, theirs, subject)
	}
	gitIn(t, theirs, "push", "-q", "origin", "main")
	d := openWorkspace(t, root, 90)
	gitDoes(t, d, mFetch)
	waitFor(t, d, "the fetch", func(s *State) bool { return s.notice == "Fetched: 3 new commits on origin/main" })
	if !strings.Contains(frameText(d.Frame()), "Fetched: 3 new commits on origin/main") {
		t.Fatalf("not said:\n%s", frameText(d.Frame()))
	}
	gitDoes(t, d, mFetch)
	waitFor(t, d, "a fetch of nothing", func(s *State) bool { return s.notice == "Already up to date" })
}

func TestRejectedPushOfAnotherBranchOffersToCheckItOut(t *testing.T) {
	t.Parallel()
	root, theirs := remoteWorkspace(t)
	gitIn(t, root, "switch", "-q", "-c", "topic")
	commitEmpty(t, root, "topic")
	gitIn(t, root, "push", "-q", "-u", "origin", "topic")
	gitIn(t, theirs, "fetch", "-q")
	gitIn(t, theirs, "switch", "-q", "topic")
	commitEmpty(t, theirs, "theirs")
	gitIn(t, theirs, "push", "-q", "origin", "topic")
	commitEmpty(t, root, "mine")
	gitIn(t, root, "switch", "-q", "main")
	d := openWorkspace(t, root, 140)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	pick(t, d, branchRowID(t, s, "topic"), "Push")
	dialog, ok := d.Dialog()
	if !ok || dialog.Alert == nil || dialog.Alert.Buttons[0] != "Check Out" || !strings.Contains(dialog.Alert.Message, "origin/topic has commits you do not have") {
		t.Fatalf("dialog = %+v, %v (err %q)", dialog.Alert, ok, s.branches.err)
	}
	d.Answer(flatte.DialogResult{Button: 0})
	d.Settle()
	waitFor(t, d, "the checkout", func(s *State) bool { return s.branches.info.Branch == "topic" })
}

// A remote that cannot be reached says why, with no password.
func TestFetchFailureShowsTheLineThatSaysWhy(t *testing.T) {
	t.Parallel()
	root, _ := remoteWorkspace(t)
	gitIn(t, root, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone.git"))
	d := openWorkspace(t, root, 140)
	gitDoes(t, d, mFetch)
	waitFor(t, d, "the failure", func(s *State) bool { return s.branches.err != "" })
	if text := frameText(d.Frame()); !strings.Contains(text, "Git: fatal: ") {
		t.Fatalf("no fatal line:\n%s", text)
	}
}

// A conflicting merge says so in words, and its merge view is not under the
// branch list.
func TestMergeConflictSaysSoAndClosesTheBranches(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, map[string]string{"a.txt": "base\n"}, nil)
	gitIn(t, root, "switch", "-q", "-c", "clash")
	writeTestFile(t, root, "a.txt", "clash\n")
	gitIn(t, root, "commit", "-qam", "clash")
	gitIn(t, root, "switch", "-q", "main")
	writeTestFile(t, root, "a.txt", "main\n")
	gitIn(t, root, "commit", "-qam", "main")
	gitIn(t, root, "switch", "-q", "clash")
	d := openWorkspace(t, root, 140)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	pick(t, d, branchRowID(t, s, "main"), "Merge into Current")
	dialog, ok := d.Dialog()
	if !ok || dialog.Alert == nil || dialog.Alert.Title != "Merge stopped: 1 conflict" {
		t.Fatalf("dialog = %+v, %v", dialog.Alert, ok)
	}
	d.Answer(flatte.DialogResult{Button: 1}) // Resolve Conflicts
	waitFor(t, d, "the merge view", func(s *State) bool { return s.shownMerge() != nil })
	if s.branches.open {
		t.Fatalf("the branch list stayed over the merge:\n%s", frameText(d.Frame()))
	}
	waitFor(t, d, "git's message", func(s *State) bool { return strings.HasPrefix(s.commit.msg.Value(), "Merge branch 'main' into clash") })
	if text := frameText(d.Frame()); strings.Contains(text, "refs/heads") {
		t.Fatalf("a ref on screen:\n%s", text)
	}
}

// A branch never pushed says so in the title, the status bar and the branch
// list, at a narrow width too, and its first push names what goes out.
func TestBranchNeverPushedSaysSo(t *testing.T) {
	t.Parallel()
	root, _ := remoteWorkspace(t)
	gitIn(t, root, "switch", "-q", "-c", "feat/real-ip")
	commitEmpty(t, root, "Name the header")
	commitEmpty(t, root, "Name the forwarded header")
	for _, width := range []int{140, 70} {
		d := openWorkspace(t, root, width)
		s := d.State()
		waitFor(t, d, "the count", func(s *State) bool { return aheadBehind(s.branches.info) == " · 2 not pushed" })
		lines := strings.Split(strings.TrimRight(frameText(d.Frame()), "\n"), "\n")
		if !strings.Contains(lines[0], "2 not pushed") {
			t.Fatalf("title at %d: %q", width, lines[0])
		}
		if last := lines[len(lines)-1]; width > 100 && !strings.Contains(frameText(d.Frame()), "feat/real-ip · 2 not pushed") {
			t.Fatalf("status at %d: %q", width, last)
		}
		d.Send(flatte.MenuEvent{ID: mBranches})
		d.Settle()
		row := ""
		for _, line := range strings.Split(frameText(d.Frame()), "\n")[2:] {
			if strings.Contains(line, "feat/real-ip") && strings.Contains(line, "›") {
				row = line
			}
		}
		if !strings.Contains(row, "2 not pushed") || !s.branches.open {
			t.Fatalf("row at %d: %q\n%s", width, row, frameText(d.Frame()))
		}
	}

	d := openWorkspace(t, root, 140)
	s := d.State()
	gitDoes(t, d, mPush)
	dialog, ok := d.Dialog()
	if !ok || dialog.Alert == nil || dialog.Alert.Title != "Push 2 commits to origin/feat/real-ip (new)?" || dialog.Alert.Message != "Name the forwarded header\nName the header" {
		t.Fatalf("dialog = %+v, %v (err %q)", dialog.Alert, ok, s.branches.err)
	}
	d.Answer(flatte.DialogResult{Button: 0})
	d.Settle()
	waitFor(t, d, "the push", func(s *State) bool { return s.notice == "Pushed 2 commits to origin/feat/real-ip" })
	waitFor(t, d, "the branches", func(s *State) bool { return aheadBehind(s.branches.info) == "" })
	if text := frameText(d.Frame()); strings.Contains(text, "not pushed") {
		t.Fatalf("still said:\n%s", text)
	}
}

// Update brings a branch up to date without checking it out, the changes in
// the tree where they are; it is off, saying why, where it cannot.
func TestUpdateABranchThatIsNotCheckedOut(t *testing.T) {
	t.Parallel()
	root, theirs := remoteWorkspace(t)
	gitIn(t, root, "switch", "-q", "-c", "work")
	writeTestFile(t, root, "a.txt", "half done\n")
	commitEmpty(t, theirs, "one")
	gitIn(t, theirs, "push", "-q", "origin", "main")
	d := openWorkspace(t, root, 140)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	d.Send(key(flatte.KeyDown)) // main, under the checked-out branch
	d.Send(key(flatte.KeyRight))
	items := s.branchActions(s.branchChoices()[s.branches.sub])
	if items[1].label != "Update" || items[1].disabled {
		t.Fatalf("actions = %+v", items)
	}
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	waitFor(t, d, "the update", func(s *State) bool { return s.notice == "Updated main: 1 new commit" })
	if gitOut(t, root, "rev-parse", "main") != gitOut(t, theirs, "rev-parse", "main") || gitOut(t, root, "branch", "--show-current") != "work" || gitOut(t, root, "status", "--porcelain") != "M a.txt" {
		t.Fatalf("after update: branch %s status %q", gitOut(t, root, "branch", "--show-current"), gitOut(t, root, "status", "--porcelain"))
	}
}

func TestUpdateIsOffWithItsReason(t *testing.T) {
	t.Parallel()
	root, theirs := remoteWorkspace(t)
	gitIn(t, root, "switch", "-q", "-c", "apart")
	gitIn(t, root, "push", "-q", "-u", "origin", "apart")
	gitIn(t, theirs, "fetch", "-q")
	gitIn(t, theirs, "switch", "-q", "apart")
	commitEmpty(t, theirs, "theirs")
	gitIn(t, theirs, "push", "-q", "origin", "apart")
	commitEmpty(t, root, "mine")
	gitIn(t, root, "fetch", "-q")
	gitIn(t, root, "switch", "-q", "-c", "work")
	gitIn(t, root, "worktree", "add", "-q", filepath.Join(filepath.Dir(root), "shop-main"), "main")
	d := openWorkspace(t, root, 140)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	waitFor(t, d, "the counts", func(s *State) bool {
		return slices.ContainsFunc(s.branches.info.Local, func(b vcs.Branch) bool { return b.Name == "apart" && b.Counted })
	})
	for branch, why := range map[string]string{"apart": "diverged", "main": "checked out in shop-main"} {
		menu := ContextMenu(s, branchRowID(t, s, branch))
		if !slices.ContainsFunc(menu, func(it flatte.MenuItem) bool { return it.Label == "Update ("+why+")" && it.Disabled }) {
			t.Errorf("%s: menu %+v", branch, menu)
		}
		i := slices.IndexFunc(s.branchChoices(), func(c branchChoice) bool { return c.branch.Name == branch })
		s.openBranchSub(i)
		d.Send(flatte.ResizeEvent{Width: 140, Height: 40})
		if text := frameText(d.Frame()); !strings.Contains(text, why) {
			t.Errorf("%s: the reason is not on screen:\n%s", branch, text)
		}
		d.Send(key(flatte.KeyEscape))
	}
}

// hookRepo has a staged change and a pre-commit hook that prints and fails.
func hookRepo(t *testing.T, script string) string {
	t.Helper()
	root := commitRepo(t, map[string]string{"ip.go": "package ip\n\nfunc A() {}\n"}, map[string]string{"ip.go": "package ip\n\nfunc A() { b() }\n"})
	gitIn(t, root, "add", "ip.go")
	hook := filepath.Join(root, ".git", "hooks", "pre-commit")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

const failingHook = `i=1
while [ $i -le 30 ]; do echo "check $i passed"; i=$((i+1)); done
echo
printf '\033[31mip.go:3:14: undefined: b\033[0m\n'
printf '\tsee ip.go:1\n'
echo "FAIL lint"
exit 1
`

// commitFailedSnapshot is the Commit pane after a hook refused the commit,
// its output open beside it.
func commitFailedSnapshot(t *testing.T) *State {
	t.Helper()
	d := openWorkspace(t, hookRepo(t, failingHook), 120)
	d.Resize(120, 40)
	openCommitPane(t, d)
	s := d.State()
	typeText(d, "Call b")
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModCtrl})
	d.Settle()
	waitFor(t, d, "the failure", func(s *State) bool { return s.commit.busy == "" && s.commit.failed != nil })
	clickTarget(t, d, idCommitOutput)
	return s
}

func TestFailingHookShowsItsEndAndAllOfItOpens(t *testing.T) {
	t.Parallel()
	for _, size := range []struct{ w, h int }{{160, 50}, {90, 24}} {
		root := hookRepo(t, failingHook)
		d := launch(t, root)
		d.Resize(size.w, size.h)
		openCommitPane(t, d)
		s := d.State()
		typeText(d, "Call b")
		d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModCtrl})
		d.Settle()
		waitFor(t, d, "the failure", func(s *State) bool { return s.commit.busy == "" && s.commit.failed != nil })
		check := func(what string) {
			t.Helper()
			text := frameText(d.Frame())
			wants := []string{"Commit failed", "Output", "FAIL lint", "Staged", "Call b", "[ Commit ]", "Amend"}
			if size.w > 100 {
				wants = append(wants, "Show Output", "ip.go:3:14")
			}
			for _, want := range wants {
				if !strings.Contains(text, want) {
					t.Fatalf("%s at %dx%d: no %q:\n%s", what, size.w, size.h, want, text)
				}
			}
			if strings.Contains(text, "check 1 passed") || len(s.failedShown()) > failedLines || strings.Contains(text, "\x1b[31m") {
				t.Fatalf("%s: more than the end:\n%s", what, text)
			}
		}
		check("after the commit")
		typeText(d, " again") // a letter typed leaves it
		if s.commit.failed == nil {
			t.Fatal("typing took the output away")
		}
		if got := gitOut(t, root, "log", "--format=%s"); got != "init" {
			t.Fatalf("log = %q", got)
		}

		clickTarget(t, d, idCommitOutput)
		if s.shownOutput() == nil {
			t.Fatalf("no output tab:\n%s", frameText(d.Frame()))
		}
		if text := frameText(d.Frame()); !strings.Contains(text, "Commit Output") || !strings.Contains(text, "check 1 passed") {
			t.Fatalf("the tab at %dx%d lacks the start:\n%s", size.w, size.h, text)
		}
		d.Send(key(flatte.KeyEnd))
		if text := frameText(d.Frame()); !strings.Contains(text, "FAIL lint") {
			t.Fatalf("no end after End:\n%s", text)
		}
		// ↑ ↓ move by lines, ↩ opens the line's place.
		p := s.shownOutput()
		at := slices.IndexFunc(p.lines, func(l string) bool { return strings.HasPrefix(l, "ip.go:3:14") })
		d.Send(key(flatte.KeyHome))
		for range at {
			d.Send(key(flatte.KeyDown))
		}
		if p.list.Cursor() != at || p.pos > at {
			t.Fatalf("cursor %d from line %d, want %d", p.list.Cursor(), p.pos, at)
		}
		d.Send(key(flatte.KeyEnter))
		d.Settle()
		waitFor(t, d, "the place", func(s *State) bool {
			f := s.currentFile()
			return f.path == "ip.go" && f.ready() && f.doc.Cursor().Line == 2
		})

		// The command opens the tab again, where a press on a place opens it.
		d.Send(flatte.MenuEvent{ID: mCommitOutput})
		d.Settle()
		d.Send(key(flatte.KeyEnd))
		p = s.shownOutput()
		line := slices.IndexFunc(p.lines, func(l string) bool { return strings.Contains(l, "see ip.go:1") })
		if !strings.HasPrefix(p.lines[line], " ") {
			t.Fatalf("the tab did not go to a stop: %q", p.lines[line])
		}
		clickTarget(t, d, outputLinkPrefix+strconv.Itoa(line)+":0")
		d.Settle()
		waitFor(t, d, "the pressed place", func(s *State) bool {
			f := s.currentFile()
			return f.path == "ip.go" && f.ready() && f.doc.Cursor().Line == 0
		})

		// The next commit takes it away.
		if err := os.Remove(filepath.Join(root, ".git", "hooks", "pre-commit")); err != nil {
			t.Fatal(err)
		}
		d.Send(flatte.MenuEvent{ID: mCommit})
		d.Settle()
		clickTarget(t, d, idCommitButton)
		waitFor(t, d, "the commit", func(s *State) bool {
			return s.commit.busy == "" && s.commit.failed == nil && s.notice == "Committed: Call b again"
		})
		if text := frameText(d.Frame()); strings.Contains(text, "Commit failed") {
			t.Fatalf("still shown:\n%s", text)
		}
		d.Send(flatte.MenuEvent{ID: mCommitOutput})
		if s.notice != "No commit has failed" {
			t.Fatalf("notice %q", s.notice)
		}
	}
}
