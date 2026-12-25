package app

import (
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/restore"
)

// pull presses at (x0, y0), moves to (x1, y1) and lets go there.
func pull(d *flatest.Driver[State], x0, y0, x1, y1 int) {
	d.Send(flatte.MouseEvent{X: x0, Y: y0, Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: 1})
	d.Send(flatte.MouseEvent{X: x1, Y: y1, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Send(flatte.MouseEvent{X: x1, Y: y1, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
}

// treeBorder is the column of the border right of the files pane, and a
// line on it.
func treeBorder(s *State) (x, y int) {
	r := s.rects[idTreePane]
	return r.X + r.W, r.Y + r.H/2
}

// savedState is root's kept state.
func savedState(t *testing.T, dir, root string) restore.Workspace {
	t.Helper()
	abs, _ := filepath.Abs(root)
	w, ok, err := restore.Load(dir, abs)
	if !ok || err != nil {
		t.Fatalf("no state kept: %v %v", ok, err)
	}
	return w
}

// saveState keeps w as root's state.
func saveState(t *testing.T, dir, root string, w restore.Workspace) {
	t.Helper()
	abs, _ := filepath.Abs(root)
	if err := restore.Save(dir, abs, w); err != nil {
		t.Fatal(err)
	}
}

// inWindow tells the app it is laid out in a window, as a window's layout
// does.
func inWindow(d *flatest.Driver[State]) {
	d.Send(flatte.LayoutEvent{Rects: maps.Clone(d.State().rects), Line: 17})
	d.Frame()
	// A frame that a line height changes is measured again, in cells.
	Handle(d.State(), flatte.LayoutEvent{Rects: maps.Clone(d.State().rects), Line: 17}, flatte.Effects[State]{})
}

// A drag is kept when it ends, not at the next autosave; the size comes
// back after a relaunch, and a double-click's default is kept too.
func TestDraggedSizesAreKeptWhenTheDragEnds(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	d := launch(t, root, stateAt(dir))
	s := d.State()
	before := s.rects[idTreePane].W
	x, y := treeBorder(s)
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: 1})
	d.Send(flatte.MouseEvent{X: x + 9, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Settle()
	abs, _ := filepath.Abs(root)
	if _, ok, _ := restore.Load(dir, abs); ok {
		t.Fatal("state written while dragging")
	}
	d.Send(flatte.MouseEvent{X: x + 9, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	d.Settle()
	if w := savedState(t, dir, root); int(w.TreeW) != before+9 {
		t.Fatalf("kept files width %d, want %d", w.TreeW, before+9)
	}

	d.Send(flatte.QuitRequest{})
	d = launch(t, root, stateAt(dir))
	d.Frame()
	s = d.State()
	if got := s.rects[idTreePane].W; got != before+9 {
		t.Fatalf("relaunched files width %d, want %d", got, before+9)
	}
	x, y = treeBorder(s)
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: 2})
	d.Settle()
	if w := savedState(t, dir, root); w.TreeW != 0 {
		t.Fatalf("double-click kept files width %d, want the default", w.TreeW)
	}
}

// A border between split panes is kept when its drag ends too.
func TestDraggedSplitSharesAreKeptWhenTheDragEnds(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	d := launch(t, root, stateAt(dir))
	openAll(t, d, "a.txt")
	d.Send(cmdChord('\\'))
	d.Settle()
	d.Frame()
	s := d.State()
	left := s.splitRects[splitBoxPrefix+"r.0"]
	pull(d, left.X+left.W, left.Y+left.H/2, left.X+left.W+10, left.Y+left.H/2)
	d.Settle()
	w := savedState(t, dir, root)
	if w.Layout == nil || len(w.Layout.Kids) != 2 || !(w.Layout.Kids[0].Weight > w.Layout.Kids[1].Weight) {
		t.Fatalf("kept layout %+v", w.Layout)
	}
	if got := float64(w.Layout.Kids[0].Weight); got != s.splits.Kids[0].Weight {
		t.Fatalf("kept share %v, shown %v", got, s.splits.Kids[0].Weight)
	}
}

// A window and a terminal keep sizes of their own: their cells differ,
// and a terminal is often much smaller.
func TestWindowAndTerminalKeepTheirOwnSizes(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	d := launch(t, root, stateAt(dir))
	d.State().sizes.treeW, d.State().sizes.termRows = 20, 6
	d.Send(flatte.QuitRequest{})

	d = launch(t, root, stateAt(dir))
	inWindow(d)
	s := d.State()
	if s.sizes.treeW != 0 {
		t.Fatalf("the window took the terminal's files width %d", s.sizes.treeW)
	}
	s.sizes.treeW, s.sizes.sessionsW = 40, 33
	d.Send(flatte.QuitRequest{})
	w := savedState(t, dir, root)
	if w.Sizes != (restore.Sizes{TreeW: 20}) || w.Window == nil || *w.Window != (restore.Sizes{TreeW: 40, SessionsW: 33}) {
		t.Fatalf("kept terminal %+v window %+v", w.Sizes, w.Window)
	}

	d = launch(t, root, stateAt(dir))
	if z := d.State().sizes.paneSizes; z != (paneSizes{treeW: 20}) {
		t.Fatalf("terminal sizes %+v", z)
	}
	inWindow(d)
	if z := d.State().sizes.paneSizes; z != (paneSizes{treeW: 40, sessionsW: 33}) {
		t.Fatalf("window sizes %+v", z)
	}
	if got := d.State().rects[idTreePane].W; got != 40 {
		t.Fatalf("window files width %d, want 40", got)
	}
}

// A state without a window's sizes gives the terminal's to both.
func TestOlderStateSizesServeBoth(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	saveState(t, dir, root, restore.Workspace{Sizes: restore.Sizes{TreeW: 31}})
	d := launch(t, root, stateAt(dir))
	if d.State().sizes.treeW != 31 {
		t.Fatalf("terminal files width %d", d.State().sizes.treeW)
	}
	inWindow(d)
	if d.State().sizes.treeW != 31 {
		t.Fatalf("window files width %d", d.State().sizes.treeW)
	}
	// The window's layout may come before the state loads.
	d = flatest.Start(App(testState(t, root, stateAt(dir))), 160)
	t.Cleanup(d.Close)
	inWindow(d)
	d.Settle()
	if z := d.State().sizes; z.treeW != 31 || z.other.treeW != 31 || !z.window {
		t.Fatalf("sizes %+v", z)
	}
}

// Sizes kept in a larger frame are fitted to a smaller one: every pane
// keeps its minimum and the editor its room, and the kept size comes back
// when the frame has room again.
func TestRestoredSizesFitASmallerFrame(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
	saveState(t, dir, root, restore.Workspace{ShowSessions: true,
		Sizes: restore.Sizes{TreeW: 150, SessionsW: 150, TermRows: 80},
		Tabs:  []restore.Tab{{Path: "a.txt"}}, Path: "a.txt",
		Panes: []restore.Pane{{Tabs: []restore.Tab{{Path: "a.txt"}}, Path: "a.txt"}, {Tabs: []restore.Tab{{Path: "b.txt"}}, Path: "b.txt"}},
		Pane:  1,
		Splits: &restore.Split{Kids: []restore.Split{
			{Pane: 0, Weight: 1000},
			{Pane: 1, Weight: 1},
		}},
	})
	d := flatest.StartWith(App(testState(t, root, stateAt(dir))), flatest.Options{Width: 120, Height: 30})
	t.Cleanup(d.Close)
	d.Settle()
	d.Frame()
	d.Frame()
	s := d.State()
	tree, sess := s.rects[idTreePane].W, s.rects[idSessionsPane].W
	if tree < minTreeW || sess < minSessionsW || 120-tree-sess-2 < minEditorCols {
		t.Fatalf("files %d, agents %d: the editor has %d columns", tree, sess, 120-tree-sess-2)
	}
	if got := s.termRows(30); got < minTermRows || 30-got-8 < minEditorRows {
		t.Fatalf("terminal rows %d of 30", got)
	}
	for _, id := range []string{"r.0", "r.1"} {
		if w := s.splitRects[splitBoxPrefix+id].W; w < minSplitCols {
			t.Fatalf("pane %s is %d columns, want at least %d (%+v)", id, w, minSplitCols, s.splits)
		}
	}
	if s.sizes.treeW != 150 || s.sizes.sessionsW != 150 {
		t.Fatalf("the kept sizes changed: %+v", s.sizes)
	}
	// Shares the frame has room for are left as they were.
	ws := s.splits
	d.Frame()
	if !splitsEqual(s.splits, ws) {
		t.Fatalf("fitted again: %+v, was %+v", s.splits, ws)
	}
	d.Resize(400, 120)
	if got := s.rects[idTreePane].W; got != 150 {
		t.Fatalf("files width %d in a larger frame, want the kept 150", got)
	}
}

// A size too small to show a pane is raised to its minimum.
func TestRestoredSizesKeepTheirMinimum(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	saveState(t, dir, root, restore.Workspace{ShowSessions: true, Sizes: restore.Sizes{TreeW: 2, SessionsW: 1, TermRows: 1}})
	d := launch(t, root, stateAt(dir))
	d.Frame()
	s := d.State()
	if s.rects[idTreePane].W != minTreeW || s.rects[idSessionsPane].W != minSessionsW || s.termRows(24) != minTermRows {
		t.Fatalf("files %d, agents %d, terminal %d", s.rects[idTreePane].W, s.rects[idSessionsPane].W, s.termRows(24))
	}
}

// A size or share that cannot be one reads as the default, with no error;
// the rest of the state still comes back.
func TestBadSizesFallBackToTheDefaults(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
	fresh := launch(t, restoreRoot(t, map[string]string{"a.txt": "a\n"}))
	fresh.Frame()
	tree, sess := fresh.State().rects[idTreePane].W, fresh.State().rects[idSessionsPane].W

	abs, _ := filepath.Abs(root)
	if err := os.WriteFile(restore.File(dir, abs), []byte(`{"version":1,"root":`+quote(abs)+`,
		"tabs":[{"path":"a.txt"}],"path":"a.txt","showSessions":true,
		"TreeW":"wide","SessionsW":-40,"TermRows":2.5,"window":{"TreeW":{}},
		"panes":[{"tabs":[{"path":"a.txt"}],"path":"a.txt","view":{}},{"tabs":[{"path":"b.txt"}],"path":"b.txt","view":{}}],"pane":0,
		"splits":{"kids":[{"pane":0,"weight":"half"},{"pane":1,"weight":-1}]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root, stateAt(dir))
	d.Frame()
	s := d.State()
	if s.notice != "" || s.currentFile().path != "a.txt" || len(s.panes) != 2 {
		t.Fatalf("notice %q, showing %q in %d panes", s.notice, s.currentFile().path, len(s.panes))
	}
	if s.sizes.paneSizes != (paneSizes{}) || s.sizes.other != (paneSizes{}) {
		t.Fatalf("sizes %+v", s.sizes)
	}
	if s.rects[idTreePane].W != tree || s.rects[idSessionsPane].W != sess {
		t.Fatalf("files %d agents %d, want the defaults %d %d", s.rects[idTreePane].W, s.rects[idSessionsPane].W, tree, sess)
	}
	if a, b := s.splitRects[splitBoxPrefix+"r.0"].W, s.splitRects[splitBoxPrefix+"r.1"].W; a-b > 1 || b-a > 1 {
		t.Fatalf("split panes %d and %d columns, want even", a, b)
	}
}

func quote(s string) string {
	b := []byte{'"'}
	for _, r := range s {
		if r == '"' || r == '\\' {
			b = append(b, '\\')
		}
		b = append(b, string(r)...)
	}
	return string(append(b, '"'))
}

// A hidden pane keeps its size, kept across a relaunch, for when it shows
// again.
func TestHiddenPanesKeepTheirSize(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	d := launch(t, root, stateAt(dir))
	s := d.State()
	x, y := treeBorder(s)
	pull(d, x, y, x+7, y)
	d.Frame()
	want := s.rects[idTreePane].W
	d.Send(flatte.MenuEvent{ID: mToggleFiles})
	d.Frame()
	if s.toolOn(toolFiles) {
		t.Fatal("the files pane did not hide")
	}
	d.Send(flatte.QuitRequest{})
	if w := savedState(t, dir, root); !w.HideTree || int(w.TreeW) != want || w.TermRows != 0 || w.TermOpen {
		t.Fatalf("kept %+v", w)
	}

	d = launch(t, root, stateAt(dir))
	s = d.State()
	if s.toolOn(toolFiles) || s.sizes.treeW != want {
		t.Fatalf("relaunched: hidden %v, width %d", !s.toolOn(toolFiles), s.sizes.treeW)
	}
	d.Send(flatte.MenuEvent{ID: mToggleFiles})
	d.Frame()
	if got := s.rects[idTreePane].W; got != want {
		t.Fatalf("shown again %d columns, want %d", got, want)
	}
}
