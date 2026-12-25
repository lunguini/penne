package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/restore"
)

// closable is a workspace of three files, long.go with places to be at.
func closable(t *testing.T, options ...testOption) (*flatest.Driver[State], string) {
	t.Helper()
	long := "package x\n\nfunc a() {\n\tprintln(1)\n\tprintln(2)\n}\n\n" + strings.Repeat("var _ = 1\n", 200)
	root := restoreRoot(t, map[string]string{"long.go": long, "a.txt": "a\n", "b.txt": "b\n", "c.txt": "c\n"})
	d := launch(t, root, options...)
	d.Resize(160, 40)
	return d, root
}

// leaveAt folds long.go's function, puts the caret on line 90 and scrolls so
// that line 80 is at the top.
func leaveAt(t *testing.T, d *flatest.Driver[State]) {
	t.Helper()
	s := d.State()
	v := s.currentFile()
	if v.path != "long.go" || !v.ready() {
		t.Fatalf("shows %q", v.path)
	}
	v.doc.SetFolds([]editor.Fold{{Start: 2, End: 4}})
	v.doc.SetCursor(buffer.Pos{Line: 90, Col: 4}, false)
	s.activePane().scroll = 80
	d.Frame()
}

func isLeftAt(t *testing.T, d *flatest.Driver[State], how string) {
	t.Helper()
	d.Settle()
	d.Frame()
	s := d.State()
	v := s.currentFile()
	if v.path != "long.go" || !v.ready() {
		t.Fatalf("%s: shows %q", how, v.path)
	}
	if c := v.doc.Cursor(); c != (buffer.Pos{Line: 90, Col: 4}) || s.activePane().scroll != 80 || len(v.doc.Folds()) != 1 {
		t.Fatalf("%s: caret %+v, top %d, folds %v", how, c, s.activePane().scroll, v.doc.Folds())
	}
}

// A file opened again is where it was left, whatever opens it, unless it is
// asked for at a place.
func TestAFileOpensWhereItWasLeft(t *testing.T) {
	t.Parallel()
	state := withState(t)
	d, root := closable(t, stateAt(state))
	openAll(t, d, "a.txt", "long.go")
	leaveAt(t, d)
	d.Send(cmdKey('w'))
	d.Settle()
	openAll(t, d, "long.go")
	isLeftAt(t, d, "from Files")

	d.Send(cmdKey('w'))
	d.Settle()
	d.Send(flatte.MenuEvent{ID: mRecentFiles})
	typeText(d, "long")
	d.Settle()
	d.Send(key(flatte.KeyEnter))
	isLeftAt(t, d, "through Recent Files")

	// A preview that another takes the place of.
	d.Send(cmdKey('w'))
	d.State().openTab("long.go", false, firstFx(d.State()))
	isLeftAt(t, d, "as a preview")
	d.State().openTab("b.txt", false, firstFx(d.State()))
	d.Settle()
	d.State().openTab("long.go", false, firstFx(d.State()))
	isLeftAt(t, d, "after another preview")

	// With another pane showing it elsewhere.
	d.Send(flatte.MenuEvent{ID: mSplit})
	d.Settle()
	d.State().openTab("a.txt", true, firstFx(d.State()))
	d.Settle()
	d.State().closeTab("long.go", firstFx(d.State()))
	d.State().openTab("long.go", true, firstFx(d.State()))
	isLeftAt(t, d, "beside another pane that has it")
	d.State().closeTab("long.go", firstFx(d.State()))
	d.State().closeTab("a.txt", firstFx(d.State()))
	d.Settle()

	d.State().openAt(place{path: "long.go", line: 90 + 1, col: 5}, firstFx(d.State()))
	d.Settle()
	d.Send(cmdKey('w'))
	d.State().openAt(place{path: "long.go", line: 5, col: 1}, firstFx(d.State()))
	d.Settle()
	if c := d.State().currentFile().doc.Cursor(); c.Line != 4 {
		t.Fatalf("asked for at line 5, the caret is at %+v", c)
	}
	d.State().closeTab("long.go", firstFx(d.State()))

	// After a restart.
	d.State().openTab("long.go", true, firstFx(d.State()))
	d.Settle()
	leaveAt(t, d)
	d.Send(cmdKey('w'))
	d.Settle()
	if !d.State().keepState() {
		t.Fatal(d.State().notice)
	}
	d.Close()
	d = launch(t, root, stateAt(state))
	d.Resize(160, 40)
	if d.State().tabbed("long.go") {
		t.Fatal("the closed tab came back by itself")
	}
	d.State().openTab("long.go", true, firstFx(d.State()))
	isLeftAt(t, d, "after a restart")
}

// Reopen Closed Tab steps back through the tabs closed, each to its place.
func TestReopenClosedTab(t *testing.T) {
	t.Parallel()
	state := withState(t)
	d, root := closable(t, stateAt(state))
	for _, name := range []string{"a.txt", "long.go", "b.txt", "c.txt"} {
		d.State().openTab(name, true, firstFx(d.State()))
		d.Settle()
	}
	reopen := cmdKey('t', flatte.ModShift)
	d.State().openTab("long.go", true, firstFx(d.State()))
	d.Settle()
	leaveAt(t, d)
	d.Send(cmdKey('w'))
	d.Settle()
	d.State().closeTab("a.txt", firstFx(d.State()))
	if got := tabPaths(d.State()); got != "b.txt c.txt" {
		t.Fatalf("tabs %q", got)
	}
	d.Send(reopen)
	d.Settle()
	if got := tabPaths(d.State()); got != "a.txt b.txt c.txt" || d.State().currentPath() != "a.txt" {
		t.Fatalf("tabs %q, shows %q", got, d.State().currentPath())
	}
	d.Send(reopen)
	isLeftAt(t, d, "reopened")
	if got := tabPaths(d.State()); got != "a.txt long.go b.txt c.txt" {
		t.Fatalf("tabs %q", got)
	}
	d.Send(reopen)
	if got := d.State().notice; got != "No closed tab to reopen" {
		t.Errorf("says %q", got)
	}

	// In the pane it had, not the one with the keyboard.
	d.Send(flatte.MenuEvent{ID: mSplit})
	d.Settle()
	s := d.State()
	s.openTab("c.txt", true, firstFx(s))
	d.Settle()
	right := s.activePane().viewID
	s.closeTab("c.txt", firstFx(s))
	s.activatePane(0)
	d.Settle()
	d.Send(reopen)
	d.Settle()
	if s.activePane().viewID != right || s.currentPath() != "c.txt" {
		t.Errorf("reopened %q in view %d, not %d", s.currentPath(), s.activePane().viewID, right)
	}

	// Settings, and what the menus say.
	s.openSettings(firstFx(s))
	d.Settle()
	d.Send(cmdKey('w'))
	d.Settle()
	pick(t, d, tabPrefix+"0", "Reopen Closed Tab")
	if s.currentPath() != settingsTab {
		t.Errorf("shows %q, not Settings", s.currentPath())
	}

	// After a restart.
	s.closeTab("c.txt", firstFx(s))
	d.Settle()
	if !s.keepState() {
		t.Fatal(s.notice)
	}
	d.Close()
	d = launch(t, root, stateAt(state))
	d.Resize(160, 40)
	d.Send(reopen)
	d.Settle()
	if d.State().currentPath() != "c.txt" || d.State().activePane().viewID != d.State().panes[1].viewID {
		t.Errorf("after a restart: %q in pane %d", d.State().currentPath(), d.State().pane)
	}
}

// A closed tab of a file since deleted is passed over, one renamed opens
// under its new name, and one opened by hand is no longer a closed one.
func TestClosedTabsFollowTheirFiles(t *testing.T) {
	t.Parallel()
	d, _ := closable(t)
	s := d.State()
	for _, name := range []string{"a.txt", "b.txt", "c.txt", "long.go"} {
		s.openTab(name, true, firstFx(s))
		d.Settle()
	}
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		s.closeTab(name, firstFx(s))
	}
	renameInFiles(t, d, "b.txt", "z.txt")
	s.openTab("c.txt", true, firstFx(s))
	d.Settle()
	d.Send(cmdKey('t', flatte.ModShift))
	d.Settle()
	if s.currentPath() != "z.txt" {
		t.Errorf("reopened %q", s.currentPath())
	}
}

// A diff closed before it was read reopens as the diff.
func TestADiffClosedWhileItLoadsReopens(t *testing.T) {
	t.Parallel()
	d := launch(t, gitWorkspace(t, map[string]string{"a.txt": "one\n"}, map[string]string{"a.txt": "two\n"}))
	openAll(t, d, "a.txt")
	s := d.State()
	s.openDiff("a.txt", "HEAD", true, firstFx(s))
	tab := s.currentFile().path
	if dv := s.shownDiff(); dv == nil || dv.computed {
		t.Fatal("the diff is there already")
	}
	s.closeTab(tab, firstFx(s))
	d.Send(flatte.MenuEvent{ID: mReopenTab})
	d.Settle()
	if got := s.currentFile().path; got != tab {
		t.Fatalf("reopened %q, want %q", got, tab)
	}
}

// Closed tabs are read back when the panes already have files too (a file
// opened before the state is applied, as the snapshot and light edit do):
// the saved panes are gone, so each reopens in the pane shown.
func TestClosedTabsAreReadWhenPanesHaveFiles(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n", "c.txt": "c\n"})
	fresh := testState(t, root)
	fresh.setActiveTabs([]paneTab{{path: "a.txt"}})
	fresh.applyState(restore.Workspace{Panes: []restore.Pane{{Tabs: []restore.Tab{{Path: "b.txt"}, {Path: "c.txt"}}}}, Closed: []restore.ClosedTab{{Path: "c.txt", Pane: 1}}}, false, flatte.Effects[State]{})
	if len(fresh.closedTabs) != 1 || fresh.closedTabs[0].path != "c.txt" {
		t.Fatalf("closed tabs after the state was applied: %+v", fresh.closedTabs)
	}
}
