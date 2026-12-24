package app

import (
	"errors"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/vcs"
)

// commitRepo is gitWorkspace with an identity to commit as.
func commitRepo(t *testing.T, committed, changed map[string]string) string {
	t.Helper()
	root := gitWorkspace(t, committed, changed)
	gitIn(t, root, "config", "user.name", "Penne Test")
	gitIn(t, root, "config", "user.email", "penne@example.test")
	return root
}

// gitOut runs git in dir and gives its output, trimmed.
func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// openCommitPane opens the Commit pane and waits for its listing.
func openCommitPane(t *testing.T, d *flatest.Driver[State]) {
	t.Helper()
	d.Send(flatte.MenuEvent{ID: mCommit})
	waitFor(t, d, "the work tree", func(s *State) bool { return s.commit.loaded })
}

// commitRowIndex is the pane's row of path in area, -1 when none.
func commitRowIndex(s *State, area vcs.Area, path string) int {
	return slices.IndexFunc(s.commit.rows, func(r commitRow) bool { return !r.header && r.area == area && r.entry.Path == path })
}

// inArea reports path listed in area.
func inArea(area vcs.Area, path string) func(*State) bool {
	return func(s *State) bool {
		return slices.ContainsFunc(s.commit.work.Entries, func(e vcs.Entry) bool { return e.Area == area && e.Path == path })
	}
}

func TestCommitPaneStagesAndCommits(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, map[string]string{"a.txt": "one\n", "keep.txt": "k\n"}, map[string]string{"a.txt": "one\ntwo\n", "new.txt": "n\n"})
	d := launch(t, root)
	d.Resize(160, 60)
	openCommitPane(t, d)
	s := d.State()
	text := frameText(d.Frame())
	for _, want := range []string{"Commit", "Changes", "Untracked", "a.txt", "new.txt"} {
		if !strings.Contains(text, want) {
			t.Fatalf("pane lacks %q:\n%s", want, text)
		}
	}
	if s.focused() != PaneCommit || !s.commit.typing {
		t.Fatalf("focus %v typing %v: the message should have the keyboard", s.focused(), s.commit.typing)
	}

	// Nothing staged yet: Commit asks before staging the tracked file.
	typeText(d, "Add two")
	clickTarget(t, d, idCommitButton)
	if dlg, ok := d.Dialog(); !ok || dlg.Alert == nil || dlg.Alert.Buttons[0] != "Commit All" {
		t.Fatalf("no Commit All confirmation: %+v (open %v)", dlg, ok)
	}
	d.Answer(flatte.DialogResult{Button: 1})
	d.Settle()

	// a.txt's + stages it.
	clickTarget(t, d, commitRowPrefix+strconv.Itoa(commitRowIndex(s, vcs.Unstaged, "a.txt"))+commitActSuffix)
	waitFor(t, d, "a.txt staged", inArea(vcs.Staged, "a.txt"))
	if !strings.Contains(frameText(d.Frame()), "Staged") {
		t.Fatalf("no Staged group:\n%s", frameText(d.Frame()))
	}

	clickTarget(t, d, idCommitButton)
	waitFor(t, d, "the commit", func(s *State) bool { return s.commit.busy == "" && !s.commit.staged() && s.commit.loaded })
	if got := gitOut(t, root, "log", "-1", "--format=%s"); got != "Add two" {
		t.Fatalf("last commit %q", got)
	}
	if s.commit.msg.Value() != "" || !strings.Contains(s.notice, "Committed: Add two") {
		t.Fatalf("after commit: message %q, notice %q", s.commit.msg.Value(), s.notice)
	}
	if !inArea(vcs.Untracked, "new.txt")(s) {
		t.Fatal("the untracked file was committed")
	}
}

func TestCommitAllTrackedWithNothingStaged(t *testing.T) {
	t.Parallel()
	root := commitRepo(t,
		map[string]string{"a.txt": "a\n", "b.txt": "b\n"},
		map[string]string{"a.txt": "a changed\n", "b.txt": "b changed\n", "new.txt": "new\n"},
	)
	d := launch(t, root)
	d.Resize(160, 60)
	openCommitPane(t, d)
	typeText(d, "Commit tracked")
	clickTarget(t, d, idCommitButton)
	dlg, ok := d.Dialog()
	if !ok || dlg.Alert == nil || dlg.Alert.Title != "Nothing is staged. Commit all 2 changed files?" || dlg.Alert.Buttons[0] != "Commit All" || !strings.Contains(dlg.Alert.Message, "1 untracked file stays out") {
		t.Fatalf("commit-all confirmation = %+v (open %v)", dlg.Alert, ok)
	}
	d.Answer(flatte.DialogResult{Button: 1})
	d.Settle()
	if got := gitOut(t, root, "log", "-1", "--format=%s"); got != "init" {
		t.Fatalf("Cancel committed %q", got)
	}
	clickTarget(t, d, idCommitButton)
	dlg, ok = d.Dialog()
	if !ok || dlg.Alert == nil {
		t.Fatal("Commit did not ask again after Cancel")
	}
	d.Answer(flatte.DialogResult{Button: 0})
	waitFor(t, d, "tracked commit", func(s *State) bool { return s.commit.busy == "" && len(s.commit.work.Entries) == 1 })
	if got := gitOut(t, root, "log", "-1", "--format=%s"); got != "Commit tracked" {
		t.Fatalf("last commit %q", got)
	}
	if got := gitOut(t, root, "show", "--format=", "--name-only", "HEAD"); got != "a.txt\nb.txt" {
		t.Fatalf("committed paths:\n%s", got)
	}
	if !inArea(vcs.Untracked, "new.txt")(d.State()) {
		t.Fatal("untracked file did not stay out")
	}
}

func TestCommitListKeepsThreeRowsDuringMerge(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n", "c.txt": "c\n"}, map[string]string{"a.txt": "aa\n", "b.txt": "bb\n", "c.txt": "cc\n"})
	d := launch(t, root)
	d.Resize(120, 20)
	openCommitPane(t, d)
	s := d.State()
	s.branches.info.Operation = "merging"
	d.Send(key(flatte.KeyEscape))
	for _, height := range []int{20, 24, 28, 29, 32, 36, 40} {
		d.Resize(120, height)
		if got := frameLayout(d).Rects[idCommitView].H; got < 3 {
			t.Fatalf("at height %d, merge leaves %d rows for changes:\n%s", height, got, frameText(d.Frame()))
		}
	}
}

func TestCommitPaneKeyboard(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, map[string]string{"a.txt": "one\n"}, map[string]string{"a.txt": "two\n"})
	c := &tapClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	d := launch(t, root, withTapClock(c))
	d.Resize(160, 60)
	openCommitPane(t, d)
	s := d.State()
	d.Send(key(flatte.KeyEscape)) // the message gives the keyboard to the list
	if s.commit.typing {
		t.Fatal("Esc kept the message typing")
	}
	d.Send(key(flatte.KeyDown)) // the header, then a.txt
	d.Send(key(flatte.KeyHome))
	d.Send(char('a')) // type-to-select the file by name
	if s.commit.list.Cursor() != commitRowIndex(s, vcs.Unstaged, "a.txt") {
		t.Fatalf("selection %d, rows %+v", s.commit.list.Cursor(), s.commit.rows)
	}
	c.now = c.now.Add(time.Minute) // the name typed is over
	d.Send(char(' '))
	waitFor(t, d, "a.txt staged by Space", inArea(vcs.Staged, "a.txt"))
	// The selection follows the file into Staged; Space again unstages.
	if r := s.commit.rows[s.commit.list.Cursor()]; r.area != vcs.Staged || r.entry.Path != "a.txt" {
		t.Fatalf("selection on %+v", r)
	}
	d.Send(char(' '))
	waitFor(t, d, "a.txt unstaged by Space", inArea(vcs.Unstaged, "a.txt"))
	// ⌘↩ commits from the list as from the message.
	d.Send(char(' '))
	waitFor(t, d, "staged again", inArea(vcs.Staged, "a.txt"))
	d.Send(key(flatte.KeyEscape))
	typeText(d, "Two")
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModSuper})
	waitFor(t, d, "the commit", func(s *State) bool { return s.commit.busy == "" && len(s.commit.work.Entries) == 0 })
	if got := gitOut(t, root, "log", "-1", "--format=%s"); got != "Two" {
		t.Fatalf("last commit %q", got)
	}
}

func TestCommitAmendAndHistory(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, map[string]string{"a.txt": "one\n"}, map[string]string{"a.txt": "two\n"})
	d := launch(t, root)
	d.Resize(160, 60)
	openCommitPane(t, d)
	s := d.State()
	waitFor(t, d, "history", func(s *State) bool { return len(s.commit.history) == 1 })
	clickTarget(t, d, idCommitAmend)
	if !s.commit.amend.Checked || s.commit.msg.Value() != "init" {
		t.Fatalf("Amend: on %v, message %q", s.commit.amend.Checked, s.commit.msg.Value())
	}
	if !strings.Contains(frameText(d.Frame()), "[ Amend ]") {
		t.Fatal("the buttons do not say Amend")
	}
	clickTarget(t, d, idCommitAmend) // unticked, the message it filled goes
	if s.commit.amend.Checked || s.commit.msg.Value() != "" {
		t.Fatalf("Amend off: on %v, message %q", s.commit.amend.Checked, s.commit.msg.Value())
	}
	clickTarget(t, d, idCommitHistory)
	if s.activeOverlay() != overlayCommitHistory {
		t.Fatal("the history did not open")
	}
	clickTarget(t, d, commitHistoryPrefix+"0")
	if s.commit.histOpen || s.commit.msg.Value() != "init" {
		t.Fatalf("picked: open %v, message %q", s.commit.histOpen, s.commit.msg.Value())
	}
	// Amend with a new message replaces the commit.
	clickTarget(t, d, commitRowPrefix+strconv.Itoa(commitRowIndex(s, vcs.Unstaged, "a.txt"))+commitActSuffix)
	waitFor(t, d, "staged", inArea(vcs.Staged, "a.txt"))
	s.commit.msg.SetValue("init, amended")
	clickTarget(t, d, idCommitAmend)
	clickTarget(t, d, idCommitButton)
	waitFor(t, d, "the amend", func(s *State) bool { return s.commit.busy == "" && len(s.commit.work.Entries) == 0 })
	if got := gitOut(t, root, "log", "--format=%s"); got != "init, amended" {
		t.Fatalf("log after amend %q", got)
	}
}

func TestStagePickedLines(t *testing.T) {
	t.Parallel()
	base := "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n"
	root := commitRepo(t, map[string]string{"a.txt": base}, map[string]string{"a.txt": "1\ntwo\n3\n4\n5\n6\n7\n8\nnine\n10\n"})
	d := launch(t, root)
	d.Resize(160, 60)
	openCommitPane(t, d)
	s := d.State()
	clickTarget(t, d, commitRowPrefix+strconv.Itoa(commitRowIndex(s, vcs.Unstaged, "a.txt")))
	waitFor(t, d, "the staging diff", func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.rev == indexRev && dv.computed })
	if !strings.Contains(frameText(d.Frame()), "Click lines to pick them") {
		t.Fatalf("no staging bar:\n%s", frameText(d.Frame()))
	}
	x, y := textPos(t, d, "two", 0, 0, 160)
	clickXY(d, x, y) // the added line alone
	dv := s.shownDiff()
	if !dv.pickB[1] || len(dv.pickA) != 0 {
		t.Fatalf("one click picks %v %v", dv.pickA, dv.pickB)
	}
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: 2}) // its whole change
	d.Settle()
	if !dv.pickB[1] || !dv.pickA[1] {
		t.Fatalf("a double click picks %v %v", dv.pickA, dv.pickB)
	}
	if !strings.Contains(frameText(d.Frame()), "▌") || !strings.Contains(frameText(d.Frame()), "2 lines picked") {
		t.Fatalf("the pick does not show:\n%s", frameText(d.Frame()))
	}
	clickTarget(t, d, idStageLines)
	waitFor(t, d, "a.txt partly staged", inArea(vcs.Staged, "a.txt"))
	if got := gitOut(t, root, "show", ":a.txt"); got != "1\ntwo\n3\n4\n5\n6\n7\n8\n9\n10" {
		t.Fatalf("index:\n%s", got)
	}
	if !inArea(vcs.Unstaged, "a.txt")(s) {
		t.Fatal("line 9's change was staged too")
	}

	// From the staged diff, the line goes back out.
	clickTarget(t, d, commitRowPrefix+strconv.Itoa(commitRowIndex(s, vcs.Staged, "a.txt")))
	waitFor(t, d, "the staged diff", func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.rev == stagedRev && dv.computed })
	if !strings.Contains(frameText(d.Frame()), "HEAD ↔ Staged") {
		t.Fatalf("staged diff label:\n%s", frameText(d.Frame()))
	}
	x, y = textPos(t, d, "two", 0, 0, 160)
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: 2}) // the whole change
	d.Settle()
	clickTarget(t, d, idStageLines)
	waitFor(t, d, "nothing staged", func(s *State) bool { return !s.commit.staged() && s.commit.busy == "" })
	if got := gitOut(t, root, "show", ":a.txt"); got+"\n" != base {
		t.Fatalf("index after unstaging:\n%s", got)
	}
}

// The staging diff by keyboard: Next Change picks a change, Space unpicks
// and picks it, Stage Lines stages it, and the next step goes on from there.
func TestStageLinesByKeyboard(t *testing.T) {
	t.Parallel()
	base, edited := numbered(200, nil), numbered(200, map[int]string{20: "one", 90: "two", 160: "three"})
	root := commitRepo(t, map[string]string{"a.txt": base}, map[string]string{"a.txt": edited})
	d := launch(t, root)
	d.Resize(160, 40)
	openCommitPane(t, d)
	s := d.State()
	clickTarget(t, d, commitRowPrefix+strconv.Itoa(commitRowIndex(s, vcs.Unstaged, "a.txt")))
	waitFor(t, d, "the staging diff", func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.rev == indexRev && dv.computed })
	s.setTool(toolCommit, false)
	s.focus.Select(int(PaneEditor))
	d.Resize(88, 24)
	d.Settle()
	if !strings.Contains(frameText(d.Frame()), "Click lines to pick them ") {
		t.Fatalf("the hint is cut:\n%s", frameText(d.Frame()))
	}
	stage := flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 's', Mod: flatte.ModSuper | flatte.ModAlt | flatte.ModShift}
	d.Send(stage)
	if !strings.Contains(s.notice, "No lines picked") {
		t.Fatalf("nothing picked: notice %q", s.notice)
	}
	dv := s.shownDiff()
	picked := func(want ...int) {
		t.Helper()
		var got []int
		for i, h := range dv.hunks() {
			if dv.hunkPicked(h) {
				got = append(got, i)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("picked changes %v, want %v", got, want)
		}
	}
	d.Send(nextChange)
	picked(0)
	d.Send(nextChange)
	picked(1) // a step's own pick moves with it
	d.Send(char(' '))
	picked()
	d.Send(char(' '))
	picked(1)
	d.Send(nextChange)
	picked(1) // the user's stays
	if dv.at != 3 || !strings.Contains(frameText(d.Frame()), "▏") {
		t.Fatalf("at change %d:\n%s", dv.at, frameText(d.Frame()))
	}
	d.Send(char(' '))
	picked(1, 2)
	d.Send(char(' '))
	picked(1)
	if it := s.stageLinesItem(); it.Label != "Stage Lines" || it.Disabled {
		t.Fatalf("menu item %+v", it)
	}
	d.Send(stage)
	waitFor(t, d, "the second change staged", func(s *State) bool {
		dv = s.shownDiff()
		return inArea(vcs.Staged, "a.txt")(s) && dv.computed && len(dv.hunks()) == 2
	})
	if got := gitOut(t, root, "show", ":a.txt"); got != strings.TrimSpace(numbered(200, map[int]string{90: "two"})) {
		t.Fatalf("index:\n%s", got)
	}
	picked()
	d.Send(nextChange) // the third was the current one: it is again
	if picked(1); dv.at != 2 {
		t.Fatalf("after staging: at change %d", dv.at)
	}
	d.Send(stage)
	waitFor(t, d, "the third change staged", func(s *State) bool { dv = s.shownDiff(); return dv.computed && len(dv.hunks()) == 1 })
	d.Send(nextChange)
	if !strings.Contains(s.notice, "No more changes below") {
		t.Fatalf("past the last one: notice %q", s.notice)
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyF7, Mod: flatte.ModShift})
	picked(0)
}

func TestStageWholeFileFromDiff(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, map[string]string{"a.txt": "one\n"}, map[string]string{"n.txt": "new\n"})
	d := launch(t, root)
	d.Resize(160, 60)
	openCommitPane(t, d)
	s := d.State()
	clickTarget(t, d, commitRowPrefix+strconv.Itoa(commitRowIndex(s, vcs.Untracked, "n.txt")))
	waitFor(t, d, "its diff", func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.computed })
	if !strings.Contains(frameText(d.Frame()), "New file (not staged)") {
		t.Fatalf("label:\n%s", frameText(d.Frame()))
	}
	clickTarget(t, d, idStageFile)
	waitFor(t, d, "n.txt staged", inArea(vcs.Staged, "n.txt"))
}

func TestStatusBarShowsBranch(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, map[string]string{"a.txt": "one\n"}, nil)
	d := launchWindow(t, root)
	waitFor(t, d, "the branch", func(s *State) bool { return s.branches.info.Branch == "main" })
	d.Settle()
	if _, ok := frameLayout(d).Rects[idStatusBranch]; !ok {
		t.Fatal("no branch in the status bar")
	}
	clickTarget(t, d, idStatusBranch)
	if !d.State().branches.open {
		t.Fatal("the branch did not open the branches")
	}
	d.State().branches.err = "fatal: no upstream"
	d.State().closeBranches()
	d.Settle()
	clickTarget(t, d, idStatusGitClose)
	if d.State().branches.err != "" {
		t.Fatal("the error stayed")
	}
}

// launchWindow is launch as a window draws it.
func launchWindow(t *testing.T, root string) *flatest.Driver[State] {
	t.Helper()
	d := flatest.StartWith(App(testState(t, root)), flatest.Options{Width: 160, Height: 40, Graphical: true})
	t.Cleanup(d.Close)
	d.Settle()
	return d
}

// commitSnapshot is the Commit pane with a file staged, others changed
// and new, a message typed, and an unstaged diff with a change picked.
func commitSnapshot(t *testing.T) *State {
	t.Helper()
	src := "package parse\n\nimport \"errors\"\n\n// Parse reads a value.\nfunc Parse(in string) (int, error) {\n\tif in == \"\" {\n\t\treturn 0, errors.New(\"empty\")\n\t}\n\treturn len(in), nil\n}\n"
	root := commitRepo(t,
		map[string]string{"parse/parse.go": src, "README.md": "# Demo\n", "cmd/demo/main.go": "package main\n\nfunc main() {}\n"},
		map[string]string{
			"parse/parse.go":   strings.Replace(strings.Replace(src, `errors.New("empty")`, `errors.New("parse: empty input")`, 1), "return len(in), nil", "n := len(in)\n\treturn n, nil", 1),
			"README.md":        "# Demo\n\nParses values.\n",
			"cmd/demo/main.go": "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"demo\") }\n",
			"parse/errors.go":  "package parse\n",
		})
	d := openWorkspace(t, root, 120)
	d.Resize(120, 40)
	openCommitPane(t, d)
	s := d.State()
	clickTarget(t, d, commitRowPrefix+strconv.Itoa(commitRowIndex(s, vcs.Unstaged, "README.md"))+commitActSuffix)
	waitFor(t, d, "README staged", inArea(vcs.Staged, "README.md"))
	clickTarget(t, d, commitRowPrefix+strconv.Itoa(commitRowIndex(s, vcs.Unstaged, "parse/parse.go")))
	waitFor(t, d, "the staging diff", func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.computed })
	x, y := textPos(t, d, "parse: empty input", 0, 0, 120)
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: 2})
	d.Settle()
	s.commit.msg.SetValue("Say what input the parser could not read\n\nAn empty value now names the parser.")
	s.focus.Select(int(PaneCommit))
	s.commit.typing = true
	return s
}

func TestCommitRowMenuDiscards(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, map[string]string{"a.txt": "one\n"}, map[string]string{"a.txt": "two\n", "n.txt": "n\n"})
	d := launch(t, root)
	d.Resize(160, 60)
	openCommitPane(t, d)
	s := d.State()
	rowAt := func(area vcs.Area, path string) (string, int, int) {
		id := commitRowPrefix + strconv.Itoa(commitRowIndex(s, area, path))
		r := frameLayout(d).Rects[id]
		return id, r.X + 2, r.Y
	}
	id, x, y := rowAt(vcs.Unstaged, "a.txt")
	choose(t, d, id, x, y, actCommitDiscard+actSep+"1:a.txt")
	d.Answer(flatte.DialogResult{Button: 0})
	waitFor(t, d, "a.txt discarded", func(s *State) bool { return !inArea(vcs.Unstaged, "a.txt")(s) && s.commit.busy == "" })
	if got := readFile(t, root, "a.txt"); got != "one\n" {
		t.Fatalf("a.txt = %q", got)
	}
	id, x, y = rowAt(vcs.Untracked, "n.txt")
	choose(t, d, id, x, y, actCommitDiscard+actSep+"2:n.txt")
	d.Answer(flatte.DialogResult{Button: 1}) // Cancel keeps it
	d.Settle()
	if !inArea(vcs.Untracked, "n.txt")(s) {
		t.Fatal("Cancel deleted the file")
	}
}

// While a name is being typed in the list, Space is part of it: it stages
// nothing. No key pops a stash: its button and menu do.
func TestCommitListSpaceWhileTypingAName(t *testing.T) {
	t.Parallel()
	c := &tapClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	root := commitRepo(t, map[string]string{"a.txt": "one\n"}, map[string]string{"a.txt": "two\n"})
	gitIn(t, root, "stash", "push", "-q", "-m", "fix thing")
	writeTestFile(t, root, "go other file.txt", "n\n")
	d := launch(t, root, withTapClock(c))
	d.Resize(160, 60)
	openCommitPane(t, d)
	s := d.State()
	waitFor(t, d, "the stash", func(s *State) bool { return len(s.commit.stashes) == 1 })
	d.Send(key(flatte.KeyEscape)) // to the list

	typeText(d, "go other")
	if i := commitRowIndex(s, vcs.Untracked, "go other file.txt"); s.commit.busy != "" || s.commit.list.Cursor() != i {
		t.Fatalf("typing a name: busy %q, selection %d, want %d", s.commit.busy, s.commit.list.Cursor(), i)
	}
	typeText(d, "fix t")
	if i := commitRowIndex(s, areaStash, "stash@{0}"); s.commit.busy != "" || s.commit.list.Cursor() != i {
		t.Fatalf("typing a stash's name: busy %q, selection %d, want %d", s.commit.busy, s.commit.list.Cursor(), i)
	}
	c.now = c.now.Add(time.Minute)
	d.Send(char(' '))
	if s.commit.busy != "" {
		t.Fatalf("Space on a stash: %q", s.commit.busy)
	}
	d.Send(key(flatte.KeyEnter))
	if s.commit.busy != "" || len(s.commit.stashes) != 1 {
		t.Fatalf("Enter on a stash: busy %q, stashes %d", s.commit.busy, len(s.commit.stashes))
	}

	// The name over (a pause, or another key), Space stages again.
	typeText(d, "go")
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyUp))
	d.Send(char(' '))
	waitFor(t, d, "the file staged", inArea(vcs.Staged, "go other file.txt"))
}

// Discard and Delete File leave a way back: a text file's in the local
// history, any other in the Trash, and a deleted one in both. With no copy
// to be had, nothing is discarded.
func TestCommitRowMenuDiscardKeepsACopy(t *testing.T) {
	t.Parallel()
	bin := "\x00\x01mine"
	root := commitRepo(t, map[string]string{"a.txt": "one\n", "b.bin": "\x00", "c.bin": "\x00"},
		map[string]string{"a.txt": "one\nmine\n", "b.bin": bin, "c.bin": bin, "n.txt": "untracked\n"})
	bucket := t.TempDir()
	d := launch(t, root, stateAt(t.TempDir()), trashTo(bucket))
	d.Resize(160, 60)
	openCommitPane(t, d)
	s := d.State()
	discard := func(area vcs.Area, path string) {
		t.Helper()
		d.Frame()
		id := commitRowPrefix + strconv.Itoa(commitRowIndex(s, area, path))
		r := frameLayout(d).Rects[id]
		choose(t, d, id, r.X+2, r.Y, actCommitDiscard+actSep+strconv.Itoa(int(area))+":"+path)
		d.Answer(flatte.DialogResult{Button: 0})
		waitFor(t, d, path+" done", func(s *State) bool { return s.commit.busy == "" })
	}
	discard(vcs.Unstaged, "a.txt")
	if got := readFile(t, root, "a.txt"); got != "one\n" || kept(t, s, "a.txt")[0] != keptDiscard || versionText(t, s, "a.txt", 0) != "one\nmine\n" {
		t.Fatalf("a.txt = %q, kept %v", got, kept(t, s, "a.txt"))
	}
	discard(vcs.Unstaged, "b.bin")
	if readFile(t, root, "b.bin") != "\x00" || readFile(t, bucket, "b.bin") != bin {
		t.Fatal("a binary file's changes are not in the Trash")
	}
	discard(vcs.Untracked, "n.txt")
	if readFile(t, bucket, "n.txt") != "untracked\n" || versionText(t, s, "n.txt", 0) != "untracked\n" {
		t.Fatal("a deleted untracked file cannot be brought back")
	}
	s.deps.moveToTrash = func(string, string) error { return errors.New("no trash") }
	discard(vcs.Unstaged, "c.bin")
	if readFile(t, root, "c.bin") != bin || !strings.Contains(s.commit.err, "nothing was discarded") {
		t.Fatalf("discarded with no copy kept: %q", s.commit.err)
	}
}
