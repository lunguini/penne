package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/testgit"
)

const eightLines = "1\n2\n3\n4\n5\n6\n7\n8\n"

func eighth(with string) string { return strings.Replace(eightLines, "8", with, 1) }
func first(with string) string  { return strings.Replace(eightLines, "1", with, 1) }

// forkedWorkspace is a repository on main whose branch feature changed the
// last line of five files.
func forkedWorkspace(t *testing.T) string {
	t.Helper()
	base, theirs := map[string]string{"same.txt": "base\n"}, map[string]string{}
	for _, name := range []string{"a.txt", "b.txt", "c.txt", "d.txt", "e.txt"} {
		base[name], theirs[name] = eightLines, eighth("eight")
	}
	root := commitRepo(t, base, nil)
	gitIn(t, root, "switch", "-qc", "feature")
	writeAll(t, root, theirs)
	gitIn(t, root, "commit", "-qam", "feature")
	gitIn(t, root, "switch", "-q", "main")
	return root
}

func writeAll(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		writeTestFile(t, root, name, text)
	}
}

// switchTo picks a branch in the branches by typing its name.
func switchTo(t *testing.T, d *flatest.Driver[State], name string) {
	t.Helper()
	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	typeText(d, name)
	d.Send(key(flatte.KeyEnter))
	d.Settle()
}

func stashesIn(t *testing.T, root string) string {
	t.Helper()
	return strings.TrimSpace(gitOut(t, root, "stash", "list"))
}

func TestSwitchCarriesChangesOverWithoutAsking(t *testing.T) {
	t.Parallel()
	root := forkedWorkspace(t)
	writeAll(t, root, map[string]string{"same.txt": "mine\n", "new.txt": "mine\n"})
	d := openWorkspace(t, root, 120)
	switchTo(t, d, "feature")
	if dialog, ok := d.Dialog(); ok {
		t.Fatalf("asked: %+v", dialog.Alert)
	}
	if s := d.State(); s.branches.info.Branch != "feature" || readFile(t, root, "same.txt") != "mine\n" {
		t.Fatalf("on %s, same.txt %q", s.branches.info.Branch, readFile(t, root, "same.txt"))
	}
}

func TestStashAndSwitch(t *testing.T) {
	t.Parallel()
	root := forkedWorkspace(t)
	mine := map[string]string{"same.txt": "mine\n"}
	for _, name := range []string{"a.txt", "b.txt", "c.txt", "d.txt", "e.txt"} {
		mine[name] = first("one")
	}
	writeAll(t, root, mine)
	d := openWorkspace(t, root, 120)
	s := d.State()
	openAll(t, d, "a.txt")
	s.branches.err = "fatal: something older"

	switchTo(t, d, "feature")
	dialog, ok := d.Dialog()
	if !ok || dialog.Alert == nil || dialog.Alert.Title != "5 changed files are in the way" ||
		!strings.HasPrefix(dialog.Alert.Message, "a.txt\nb.txt\nc.txt\nand 2 more\n") || strings.Join(dialog.Alert.Buttons, "|") != "Stash and Switch|Cancel" {
		t.Fatalf("dialog %+v (%q)", dialog.Alert, s.branches.err)
	}
	d.Answer(flatte.DialogResult{Button: 1})
	d.Settle()
	if s.branches.info.Branch != "main" || s.branches.err != "" || stashesIn(t, root) != "" || readFile(t, root, "a.txt") != first("one") {
		t.Fatalf("cancelled: on %s, %q, stashes %q", s.branches.info.Branch, s.branches.err, stashesIn(t, root))
	}
	d.Send(key(flatte.KeyEscape))

	switchTo(t, d, "feature")
	d.Answer(flatte.DialogResult{Button: 0})
	d.Settle()
	want := "one\n2\n3\n4\n5\n6\n7\neight\n"
	if s.branches.info.Branch != "feature" || s.branches.open || s.branches.err != "" || stashesIn(t, root) != "" || readFile(t, root, "a.txt") != want || readFile(t, root, "same.txt") != "mine\n" {
		t.Fatalf("on %s, %q, stashes %q, a.txt %q", s.branches.info.Branch, s.branches.err, stashesIn(t, root), readFile(t, root, "a.txt"))
	}
	if got := s.currentFile().doc.Line(7); got != "eight" {
		t.Fatalf("the editor shows %q", got)
	}
}

func TestStashAndSwitchSavesFirstInTheSameDialog(t *testing.T) {
	t.Parallel()
	root := forkedWorkspace(t)
	d := openWorkspace(t, root, 120)
	s := d.State()
	openAll(t, d, "a.txt")
	typeText(d, "x")
	switchTo(t, d, "feature")
	dialog, ok := d.Dialog()
	if !ok || dialog.Alert == nil || dialog.Alert.Title != "1 changed file is in the way" || !strings.Contains(dialog.Alert.Message, "Unsaved files are saved first.") {
		t.Fatalf("dialog %+v (%q)", dialog.Alert, s.branches.err)
	}
	if readFile(t, root, "a.txt") != eightLines {
		t.Fatal("saved before asking")
	}
	d.Answer(flatte.DialogResult{Button: 0})
	d.Settle()
	waitFor(t, d, "the switch", func(s *State) bool { return s.branches.info.Branch == "feature" })
	if dialog, ok := d.Dialog(); ok {
		t.Fatalf("asked again: %+v", dialog.Alert)
	}
	if got := readFile(t, root, "a.txt"); got != "x1\n2\n3\n4\n5\n6\n7\neight\n" || stashesIn(t, root) != "" || s.currentFile().doc.Dirty() {
		t.Fatalf("a.txt %q, stashes %q", got, stashesIn(t, root))
	}
}

// Changes that conflict with the branch: the switch is made, the conflicts
// show, the stash stays, and the status bar says so.
func TestStashAndSwitchKeepsAStashThatConflicts(t *testing.T) {
	t.Parallel()
	root := forkedWorkspace(t)
	writeAll(t, root, map[string]string{"a.txt": eighth("mine")})
	d := openWorkspace(t, root, 160)
	s := d.State()
	switchTo(t, d, "feature")
	d.Answer(flatte.DialogResult{Button: 0})
	d.Settle()
	waitFor(t, d, "the merge view", func(s *State) bool { return s.shownMerge() != nil })
	if s.branches.info.Branch != "feature" || !strings.Contains(stashesIn(t, root), "Before checking out") {
		t.Fatalf("on %s, stashes %q", s.branches.info.Branch, stashesIn(t, root))
	}
	if text := frameText(d.Frame()); !strings.Contains(text, "your changes are in the stash") {
		t.Fatalf("not said (%q):\n%s", s.branches.err, text)
	}
}

func TestStashAndPull(t *testing.T) {
	t.Parallel()
	root, theirs := remoteWorkspace(t)
	writeAll(t, theirs, map[string]string{"a.txt": "base\ntheirs\n", "n.txt": "theirs\n"})
	gitIn(t, theirs, "add", ".")
	gitIn(t, theirs, "commit", "-qm", "theirs")
	gitIn(t, theirs, "push", "-q", "origin", "main")
	writeAll(t, root, map[string]string{"n.txt": "mine\n"})
	d := openWorkspace(t, root, 160)
	s := d.State()
	gitDoes(t, d, mPull)
	waitFor(t, d, "the question", func(s *State) bool { return s.branches.confirming != nil })
	if dialog, ok := d.Dialog(); !ok || dialog.Alert.Buttons[0] != "Stash and Pull" || !strings.HasPrefix(dialog.Alert.Message, "n.txt\n") {
		t.Fatalf("dialog %+v", dialog.Alert)
	}
	d.Answer(flatte.DialogResult{Button: 0})
	d.Settle()
	waitFor(t, d, "the pull", func(s *State) bool { return s.branches.busy == nil && s.branches.err != "" })
	if readFile(t, root, "n.txt") != "theirs\n" || s.branches.err != "n.txt is there already; your changes are in the stash" || stashesIn(t, root) == "" {
		t.Fatalf("n.txt %q, %q, stashes %q", readFile(t, root, "n.txt"), s.branches.err, stashesIn(t, root))
	}

	// What works next takes the failure off the status bar.
	writeAll(t, root, map[string]string{"a.txt": "mine\n"})
	gitDoes(t, d, mStash)
	waitFor(t, d, "the stash", func(s *State) bool { return s.commit.busy == "" && s.notice == "Stashed the changes" })
	if s.branches.err != "" {
		t.Fatalf("still says %q", s.branches.err)
	}
}

// A merge that stops with conflicts keeps the stash, and its question says so.
func TestStashAndMergeThatConflicts(t *testing.T) {
	t.Parallel()
	root := forkedWorkspace(t)
	writeAll(t, root, map[string]string{"b.txt": eighth("ours")})
	gitIn(t, root, "commit", "-qam", "ours")
	writeAll(t, root, map[string]string{"a.txt": first("one")})
	d := openWorkspace(t, root, 160)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	pick(t, d, branchRowID(t, s, "feature"), "Merge into Current")
	d.Settle()
	if dialog, ok := d.Dialog(); !ok || dialog.Alert.Buttons[0] != "Stash and Merge" {
		t.Fatalf("dialog %+v (%q)", dialog.Alert, s.branches.err)
	}
	d.Answer(flatte.DialogResult{Button: 0})
	d.Settle()
	dialog, ok := d.Dialog()
	if !ok || dialog.Alert.Buttons[0] != "Abort Merge" || !strings.Contains(dialog.Alert.Message, "Your changes are in the stash.") || stashesIn(t, root) == "" {
		t.Fatalf("dialog %+v (%q)", dialog.Alert, s.branches.err)
	}
}

// A remote's branch, chosen with a file unsaved: the one dialog, then a
// local branch that has the change.
func TestStashAndSwitchToARemotesBranch(t *testing.T) {
	t.Parallel()
	root := forkedWorkspace(t)
	remote := filepath.Join(t.TempDir(), "origin.git")
	testgit.Run(t, "", "init", "--bare", "-q", "-b", "main", remote)
	gitIn(t, root, "remote", "add", "origin", remote)
	gitIn(t, root, "push", "-q", "origin", "main", "feature")
	gitIn(t, root, "branch", "-qD", "feature")
	d := openWorkspace(t, root, 120)
	s := d.State()
	openAll(t, d, "b.txt")
	typeText(d, "x")
	switchTo(t, d, "origin/feature")
	if dialog, ok := d.Dialog(); !ok || dialog.Alert.Buttons[0] != "Stash and Switch" || !strings.HasPrefix(dialog.Alert.Message, "b.txt\n") {
		t.Fatalf("dialog %+v (%q)", dialog.Alert, s.branches.err)
	}
	d.Answer(flatte.DialogResult{Button: 0})
	d.Settle()
	waitFor(t, d, "the switch", func(s *State) bool { return s.branches.info.Branch == "feature" })
	if got := readFile(t, root, "b.txt"); got != "x1\n2\n3\n4\n5\n6\n7\neight\n" || stashesIn(t, root) != "" {
		t.Fatalf("b.txt %q, stashes %q", got, stashesIn(t, root))
	}
}
