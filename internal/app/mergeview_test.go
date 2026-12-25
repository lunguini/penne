package app

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/merge"
	"github.com/lunguini/penne/internal/syntax"
	"github.com/lunguini/penne/internal/testgit"
	"github.com/lunguini/penne/internal/vcs"
)

// conflictRepo is a repository on main whose a.txt conflicts in two
// places with branch topic, merged (or rebased) and stopped.
func conflictRepo(t *testing.T, op string) string {
	t.Helper()
	base := "head\none\nm1\nm2\nm3\nm4\ntwo\ntail\n"
	root := commitRepo(t, map[string]string{"a.txt": base, "b.txt": "b\n"}, nil)
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, root, "switch", "-q", "-c", "topic")
	write("head\nONE theirs\nm1\nm2\nm3\nm4\nTWO theirs\ntail\n")
	gitIn(t, root, "commit", "-qam", "topic")
	gitIn(t, root, "switch", "-q", "main")
	write("head\none ours\nm1\nm2\nm3\nm4\ntwo ours\ntail\n")
	gitIn(t, root, "commit", "-qam", "main")
	cmd := []string{"merge", "topic"}
	if op == "rebase" {
		cmd = []string{"rebase", "topic"}
	}
	gitTry(root, cmd...) // stops for the conflicts
	return root
}

// gitTry runs git in dir, failure or not (a merge that stops).
func gitTry(dir string, args ...string) {
	_, _ = testgit.Cmd(dir, args...).CombinedOutput()
}

// openConflict waits for the Commit pane to list a.txt's conflict and
// opens its merge view from there.
func openConflict(t *testing.T, d *flatest.Driver[State]) *mergeView {
	t.Helper()
	openCommitPane(t, d)
	s := d.State()
	waitFor(t, d, "the conflict", inArea(vcs.Conflicted, "a.txt"))
	clickTarget(t, d, commitRowPrefix+strconv.Itoa(commitRowIndex(s, vcs.Conflicted, "a.txt")))
	mv := s.shownMerge()
	if mv == nil {
		t.Fatal("no merge view")
	}
	waitFor(t, d, "the merge", func(*State) bool { return !mv.loading })
	return mv
}

func TestMergeViewResolvesAndStages(t *testing.T) {
	t.Parallel()
	root := conflictRepo(t, "merge")
	d := launch(t, root)
	d.Resize(170, 50)
	mv := openConflict(t, d)
	s := d.State()
	text := frameText(d.Frame())
	for _, want := range []string{"Merge · a.txt", "2 conflicts left", "Ours · HEAD", "Theirs · topic", "one ours", "ONE theirs", "<<<<<<< HEAD"} {
		if !strings.Contains(text, want) {
			t.Fatalf("merge view lacks %q:\n%s", want, text)
		}
	}
	if mv.sel != mv.conflicts()[0] {
		t.Fatalf("selected %d", mv.sel)
	}
	// The banner says what is under way.
	if !strings.Contains(text, "Merging: resolve the conflicts") || !strings.Contains(text, "Commit Merge") {
		t.Fatalf("no merge banner:\n%s", text)
	}

	clickTarget(t, d, idMergeOurs) // the first conflict: ours; the selection moves on
	if mv.choices[mv.conflicts()[0]] != choiceOurs || mv.sel != mv.conflicts()[1] {
		t.Fatalf("after Accept Ours: %v, selected %d", mv.choices, mv.sel)
	}
	// The second, edited by hand.
	clickTarget(t, d, idMergeEdit)
	if s.mergeEditing() == nil || mv.edit.Value() == "" || !strings.Contains(frameText(d.Frame()), "The conflict's result") {
		t.Fatal("the edit box did not open")
	}
	mv.edit.SelectAll()
	typeText(d, "two, both")
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModSuper})
	if mv.editing || mv.choices[mv.conflicts()[1]] != choiceEdited {
		t.Fatalf("after editing: editing %v, %v", mv.editing, mv.choices)
	}
	if !strings.Contains(frameText(d.Frame()), "All resolved") {
		t.Fatalf("bar:\n%s", frameText(d.Frame()))
	}
	clickTarget(t, d, idMergeResolved)
	waitFor(t, d, "a.txt resolved", func(s *State) bool { return mv.resolved && s.commit.busy == "" })
	if got := readFile(t, root, "a.txt"); got != "head\none ours\nm1\nm2\nm3\nm4\ntwo, both\ntail\n" {
		t.Fatalf("a.txt = %q", got)
	}
	waitFor(t, d, "staged", inArea(vcs.Staged, "a.txt"))
	// The merge commits with the message git prepared.
	if !strings.HasPrefix(s.commit.msg.Value(), "Merge branch 'topic'") {
		t.Fatalf("message %q", s.commit.msg.Value())
	}
	clickTarget(t, d, idCommitButton)
	waitFor(t, d, "the merge commit", func(s *State) bool { return s.commit.busy == "" && len(s.commit.work.Entries) == 0 })
	if got := gitOut(t, root, "log", "-1", "--format=%P"); len(strings.Fields(got)) != 2 {
		t.Fatalf("not a merge commit: parents %q", got)
	}
}

func TestMergeViewKeysAndOpenConflicts(t *testing.T) {
	t.Parallel()
	root := conflictRepo(t, "merge")
	d := launch(t, root)
	d.Resize(170, 50)
	mv := openConflict(t, d)
	d.Send(key(flatte.KeyRight)) // theirs
	if mv.choices[mv.conflicts()[0]] != choiceTheirs {
		t.Fatalf("→: %v", mv.choices)
	}
	d.Send(key(flatte.KeyUp)) // back to the first? only open ones first: the second stays
	d.Send(char('b'))
	if mv.choices[mv.conflicts()[1]] != choiceBoth {
		t.Fatalf("B: %v", mv.choices)
	}
	if got := strings.Join(mv.result(), "\n"); got != "head\nONE theirs\nm1\nm2\nm3\nm4\ntwo ours\nTWO theirs\ntail" {
		t.Fatalf("result %q", got)
	}
	// Marking resolved with a conflict open asks first.
	mv.choices[mv.conflicts()[1]] = choiceOpen
	clickTarget(t, d, idMergeResolved)
	dialog, ok := d.Dialog()
	if !ok || dialog.Alert == nil || !strings.Contains(dialog.Alert.Title, "1 conflict is not resolved") {
		t.Fatalf("no question: %+v", dialog)
	}
	d.Answer(flatte.DialogResult{Button: 1})
	d.Settle()
	if mv.resolved {
		t.Fatal("Cancel resolved it")
	}
}

// Undo takes back a choice and what was typed for a result, one at a time;
// F7 goes between the conflicts, resolved ones too once none is open.
func TestMergeViewUndoesAndSteps(t *testing.T) {
	t.Parallel()
	d := launch(t, conflictRepo(t, "merge"))
	d.Resize(170, 50)
	mv := openConflict(t, d)
	one, two := mv.conflicts()[0], mv.conflicts()[1]
	undo := func(id string) { d.Send(flatte.MenuEvent{ID: id}); d.Settle() }
	want := func(when string, first, second mergeChoice, sel int) {
		t.Helper()
		if mv.choices[one] != first || mv.choices[two] != second || mv.sel != sel {
			t.Fatalf("%s: %v, selected %d", when, mv.choices, mv.sel)
		}
	}
	d.Send(f7)
	want("F7", choiceOpen, choiceOpen, two)
	d.Send(shiftF7)
	want("⇧F7", choiceOpen, choiceOpen, one)

	d.Send(key(flatte.KeyRight)) // theirs, and on to the second
	d.Send(key(flatte.KeyEnter)) // by hand
	mv.edit.SelectAll()
	typeText(d, "mine")
	undo(mUndo) // in the field: the field's
	if !mv.editing || mv.choices[one] != choiceTheirs {
		t.Fatalf("Undo in the field left it: %v %v", mv.editing, mv.choices)
	}
	mv.edit.SelectAll()
	typeText(d, "mine")
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModSuper})
	want("by hand", choiceTheirs, choiceEdited, two)
	d.Send(f7)
	want("F7 with none open", choiceTheirs, choiceEdited, one)

	undo(mUndo)
	want("Undo", choiceTheirs, choiceOpen, two)
	undo(mUndo)
	want("Undo again", choiceOpen, choiceOpen, one)
	undo(mUndo) // nothing left
	want("Undo past the first", choiceOpen, choiceOpen, one)
	undo(mRedo)
	undo(mRedo)
	want("Redo", choiceTheirs, choiceEdited, one)
	if got := strings.Join(mv.lines(two), "|"); got != "mine" {
		t.Fatalf("typed %q", got)
	}
	undo(mUndo)
	clickTarget(t, d, idMergeOurs)
	undo(mRedo) // a new choice ends what was undone
	want("a choice after Undo", choiceTheirs, choiceOurs, mv.sel)
}

// Each column numbers its own lines and has the file's colors.
func TestMergeViewNumbersAndColors(t *testing.T) {
	t.Parallel()
	segs, _ := merge.Parse([]string{"package a", "<<<<<<< HEAD", "var a = 1", "var b = 1", "=======", "var c = 1", ">>>>>>> topic", "func f() {}"})
	s := testState(t, t.TempDir())
	mv := &mergeView{path: "a.go", segs: segs, whole: true, choices: map[int]mergeChoice{1: choiceTheirs}}
	mv.colors = colorsFor("a.go", buffer.New([]string{"package a", "<<<<<<< HEAD", "var a = 1", "var b = 1", "=======", "var c = 1", ">>>>>>> topic", "func f() {}"}), "go")
	jobs := mv.colors.Want(0, passLines)
	mv.colors.Apply(jobs, syntax.RunJobsForLanguage("a.go", "go", jobs, nil))
	body := s.mergeBodyAt(paneView{state: s, body: layout.Rect{W: 120}, rows: 10}, mv, darkPalette()).(layout.Text).String
	lines := strings.Split(frameText(flatte.Frame{Content: body}), "\n")
	if got := strings.Join(strings.Fields(lines[4]), " "); got != "4 func f() {} 3 func f() {} 3 func f() {}" {
		t.Fatalf("last line %q", got)
	}
	keyword := strings.SplitN(codePaletteOf(darkPalette()).kinds[syntax.KindKeyword].Render("package"), "package", 2)[0]
	if !strings.Contains(body, keyword+"package") {
		t.Fatalf("no colors:\n%q", body)
	}
}

func TestRebaseContinuesFromCommitPane(t *testing.T) {
	t.Parallel()
	root := conflictRepo(t, "rebase")
	d := launch(t, root)
	d.Resize(170, 50)
	mv := openConflict(t, d)
	waitFor(t, d, "the rebase", func(s *State) bool { return s.branches.info.Operation == "rebasing" })
	// Rebasing, theirs is the commit being replayed (main's).
	clickTarget(t, d, idMergeTheirs)
	clickTarget(t, d, idMergeTheirs)
	clickTarget(t, d, idMergeResolved)
	waitFor(t, d, "resolved", func(s *State) bool { return mv.resolved && s.commit.busy == "" && inArea(vcs.Staged, "a.txt")(s) })
	d.Settle()
	if !strings.Contains(frameText(d.Frame()), "Rebasing: every") || !strings.Contains(frameText(d.Frame()), "[ Continue ]") {
		t.Fatalf("banner:\n%s", frameText(d.Frame()))
	}
	clickTarget(t, d, idCommitContinue)
	waitFor(t, d, "the rebase's end", func(s *State) bool { return s.commit.busy == "" && s.branches.info.Operation == "" })
	if got := gitOut(t, root, "log", "--format=%s"); got != "main\ntopic\ninit" {
		t.Fatalf("log after the rebase %q", got)
	}
}

func TestStashFromCommitPane(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, map[string]string{"a.txt": "one\n"}, map[string]string{"a.txt": "two\n", "n.txt": "n\n"})
	d := launch(t, root)
	d.Resize(160, 60)
	openCommitPane(t, d)
	s := d.State()
	typeText(d, "Half way")
	clickTarget(t, d, idCommitStash)
	waitFor(t, d, "the stash", func(s *State) bool {
		return s.commit.busy == "" && len(s.commit.stashes) == 1 && len(s.commit.work.Entries) == 0
	})
	if got := readFile(t, root, "a.txt"); got != "one\n" {
		t.Fatalf("a.txt after stashing %q", got)
	}
	text := frameText(d.Frame())
	if !strings.Contains(text, "Stashes") || !strings.Contains(text, "Half way") {
		t.Fatalf("no stash row:\n%s", text)
	}
	i := -1
	for k, r := range s.commit.rows {
		if r.area == areaStash && !r.header {
			i = k
		}
	}
	clickTarget(t, d, commitRowPrefix+strconv.Itoa(i)+commitActSuffix) // pop
	waitFor(t, d, "the pop", func(s *State) bool {
		return s.commit.busy == "" && len(s.commit.stashes) == 0 && len(s.commit.work.Entries) == 2
	})
	if got := readFile(t, root, "a.txt"); got != "two\n" {
		t.Fatalf("a.txt after the pop %q", got)
	}
}

func TestBranchMergeConflictOpensMergeView(t *testing.T) {
	t.Parallel()
	root := branchWorkspace(t)
	appBranchGit(t, root, "switch", "-c", "topic")
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("topic\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	appBranchGit(t, root, "commit", "-qam", "topic change")
	appBranchGit(t, root, "switch", "main")
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	appBranchGit(t, root, "commit", "-qam", "main change")
	d := openWorkspace(t, root, 160)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	pick(t, d, branchRowID(t, s, "topic"), "Merge into Current")
	if dialog, ok := d.Dialog(); !ok || dialog.Alert == nil || dialog.Alert.Buttons[1] != "Resolve Conflicts" {
		t.Fatalf("dialog %+v", dialog)
	}
	d.Answer(flatte.DialogResult{Button: 1})
	waitFor(t, d, "the merge view", func(s *State) bool { mv := s.shownMerge(); return mv != nil && !mv.loading })
	if mv := s.shownMerge(); mv.path != "a.txt" || len(mv.conflicts()) != 1 || !s.toolOn(toolCommit) {
		t.Fatalf("merge view %+v, pane %v", mv, s.toolOn(toolCommit))
	}
}

// mergeSnapshot is a merge view with one conflict taken from ours and one
// still open, selected.
func mergeSnapshot(t *testing.T) *State {
	t.Helper()
	root := conflictRepo(t, "merge")
	d := openWorkspace(t, root, 120)
	d.Resize(120, 40)
	d.Send(flatte.MenuEvent{ID: mResolve})
	waitFor(t, d, "the merge view", func(s *State) bool { mv := s.shownMerge(); return mv != nil && !mv.loading })
	s := d.State()
	s.resolve(s.shownMerge(), choiceOurs)
	return s
}

// TestMergeViewExpandsTabsToTheirStops: every column, the result and a side
// not taken included, draws a tab to the editor's tab stops.
func TestMergeViewExpandsTabsToTheirStops(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.settings.cfg.Editor.TabWidth = 2
	segs, ok := merge.Parse([]string{"<<<<<<< HEAD", "\tours", "=======", "\ttheirs", ">>>>>>> topic", "\tcommon"})
	if !ok {
		t.Fatal("conflict did not parse")
	}
	mv := &mergeView{path: "a.txt", segs: segs, whole: true, choices: map[int]mergeChoice{0: choiceOurs}}
	body := s.mergeBodyAt(paneView{state: s, body: layout.Rect{W: 90}, rows: 10}, mv, darkPalette())
	text := frameText(flatte.Frame{Content: body.(layout.Text).String})
	// The selected conflict's bar, then its lines; a common line's margin.
	lines := strings.Split(text, "\n")
	if len(lines) < 3 || !strings.HasPrefix(lines[1], "▌1   ours ") || !strings.Contains(lines[1], "▌1   theirs ") || !strings.HasPrefix(lines[2], " 2   common ") {
		t.Fatalf("a tab is not at its two-cell stop:\n%s", text)
	}
}

// Mark Resolved never writes over a file that changed since its conflicts
// were read: it asks, and reading them again keeps the resolutions made.
func TestMergeKeepsANewerFile(t *testing.T) {
	t.Parallel()
	for _, open := range []bool{false, true} { // open: a clean tab has the file too
		root := conflictRepo(t, "merge")
		d := launch(t, root)
		d.Resize(170, 50)
		if open {
			selectPath(t, d, "a.txt")
			d.Send(key(flatte.KeyEnter))
			d.Settle()
		}
		mv := openConflict(t, d)
		s := d.State()
		p := filepath.Join(root, "a.txt")
		if err := os.WriteFile(p, []byte(strings.Replace(readFile(t, root, "a.txt"), "m2", "m2 newer", 1)), 0o644); err != nil {
			t.Fatal(err)
		}
		s.resolve(mv, choiceOurs)
		s.resolve(mv, choiceTheirs)
		clickTarget(t, d, idMergeResolved)
		waitFor(t, d, "the question", func(s *State) bool { return s.commit.busy == "" && quitAlert(t, d) != nil })
		if got := readFile(t, root, "a.txt"); mv.resolved || !strings.Contains(got, "m2 newer") || !strings.Contains(got, "<<<<<<<") {
			t.Fatalf("open %v: written over a newer file: %q", open, got)
		}
		d.Answer(flatte.DialogResult{Button: 0})
		waitFor(t, d, "the conflicts read again", func(s *State) bool { mv = s.shownMerge(); return mv != nil && !mv.loading })
		if mv.open() != 0 {
			t.Fatalf("open %v: the resolutions are lost: %v", open, mv.choices)
		}
		clickTarget(t, d, idMergeResolved)
		waitFor(t, d, "a.txt resolved", func(s *State) bool { return mv.resolved && s.commit.busy == "" })
		if got := readFile(t, root, "a.txt"); got != "head\none ours\nm1\nm2 newer\nm3\nm4\nTWO theirs\ntail\n" {
			t.Fatalf("open %v: a.txt = %q", open, got)
		}
	}
}

// Lines keep the endings the file has, mixed ones too.
func TestMergeKeepsMixedEndings(t *testing.T) {
	t.Parallel()
	root := conflictRepo(t, "merge")
	text := readFile(t, root, "a.txt")
	for _, l := range []string{"one ours\n", "m3\n", "TWO theirs\n", "tail\n"} {
		text = strings.Replace(text, l, strings.TrimSuffix(l, "\n")+"\r\n", 1)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root)
	d.Resize(170, 50)
	mv := openConflict(t, d)
	d.State().resolve(mv, choiceBoth)
	d.State().resolve(mv, choiceTheirs)
	clickTarget(t, d, idMergeResolved)
	waitFor(t, d, "a.txt resolved", func(s *State) bool { return mv.resolved && s.commit.busy == "" })
	if got := readFile(t, root, "a.txt"); got != "head\none ours\r\nONE theirs\nm1\nm2\nm3\r\nm4\nTWO theirs\r\ntail\r\n" {
		t.Fatalf("a.txt = %q", got)
	}
}
