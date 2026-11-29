package app

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/restore"
)

func dragFrom(d *flatest.Driver[State], x0, y0, x1, y1 int) {
	d.Send(flatte.MouseEvent{X: x0, Y: y0, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Settle()
	d.Send(flatte.MouseEvent{X: x1, Y: y1, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Settle()
	d.Send(flatte.MouseEvent{X: x1, Y: y1, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	d.Settle()
}

// The editor splits right and down, nested; ⌘1… follow reading order; a
// held border resizes; the layout comes back after a relaunch.
func TestEditorSplitsNestAndResize(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": numbered(40, nil), "b.txt": "b\n", "c.txt": "c\n"})
	d := launch(t, root, stateAt(dir))
	d.Resize(160, 50)
	openAll(t, d, "a.txt")
	s := d.State()
	d.Send(cmdChord('\\')) // a | a
	d.Send(cmdChord('\\', flatte.ModShift))
	d.Settle()
	if len(s.panes) != 3 || !slices.Equal(s.splits.leaves(), []int{0, 1, 2}) || s.splits.Kids[1].leaf() || !s.splits.Kids[1].Down {
		t.Fatalf("right then down: %+v", s.splits)
	}
	d.Send(cmdChord('1'))
	if s.pane != 0 {
		t.Fatalf("⌘1: pane %d", s.pane)
	}
	d.Send(cmdChord('3'))
	if s.pane != 2 {
		t.Fatalf("⌘3: pane %d", s.pane)
	}

	// Drag the border between the left pane and the stack to the right.
	left := s.splitRects[splitBoxPrefix+"r.0"]
	x, y := left.X+left.W, left.Y+left.H/2
	before := s.splits.Kids[0].Weight
	dragFrom(d, x, y, x+8, y)
	if w := s.splits.Kids[0].Weight; !(w > before) {
		t.Fatalf("border dragged right: left weight %v, was %v", w, before)
	}
	if got := s.splitRects[splitBoxPrefix+"r.0"].W; got < left.W+6 {
		t.Errorf("left pane %d columns, want about %d", got, left.W+8)
	}

	// Relaunch: the same arrangement and shares.
	want := s.splits
	d.Send(flatte.QuitRequest{})
	d = launch(t, root, stateAt(dir))
	if got := d.State().splits; !splitsEqual(got, want) || len(d.State().panes) != 3 {
		t.Fatalf("after relaunch %+v, want %+v", got, want)
	}
}

func splitsEqual(a, b splitBox) bool {
	if a.Down != b.Down || len(a.Kids) != len(b.Kids) || a.weight() != b.weight() || a.leaf() && a.Pane != b.Pane {
		return false
	}
	for i := range a.Kids {
		if !splitsEqual(a.Kids[i], b.Kids[i]) {
			return false
		}
	}
	return true
}

// A tab dragged onto a pane's edge makes a split there with it; dragged
// into another pane, it moves there, and a pane left without tabs closes.
func TestDraggingATabSplitsAndMoves(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n", "c.txt": "c\n"})
	d := launch(t, root)
	d.Resize(160, 50)
	openAll(t, d, "a.txt", "b.txt", "c.txt")
	s := d.State()
	area := s.splitRects[splitBoxPrefix+"r"]
	tab := s.tabRects[1] // b.txt
	// Onto the right edge of the editor.
	dragFrom(d, tab.X+1, tab.Y, area.X+area.W-2, area.Y+area.H/2)
	if len(s.panes) != 2 || s.splits.Down || s.currentFile().path != "b.txt" || tabPaths(s) != "b.txt" {
		t.Fatalf("dropped on the right edge: %d panes, showing %q, tabs %q", len(s.panes), s.currentFile().path, tabPaths(s))
	}
	if left := s.panes[s.splits.leaves()[0]]; len(left.tabs) != 2 || left.tabs[0].path != "a.txt" || left.tabs[1].path != "c.txt" {
		t.Fatalf("the left pane kept %+v", left.tabs)
	}
	// b.txt back into the left pane: the right one, empty, closes.
	leftRect := s.splitRects[splitBoxPrefix+"r.0"]
	tab = s.tabRects[0]
	dragFrom(d, tab.X+1, tab.Y, leftRect.X+leftRect.W/2, leftRect.Y+leftRect.H/2)
	if s.split() || tabPaths(s) != "a.txt c.txt b.txt" || s.currentFile().path != "b.txt" {
		t.Fatalf("dropped into the other pane: split %v, tabs %q showing %q", s.split(), tabPaths(s), s.currentFile().path)
	}
	// A lone tab cannot split from its own pane.
	d2 := launch(t, root)
	d2.Resize(160, 50)
	openAll(t, d2, "a.txt")
	s2 := d2.State()
	a2 := s2.splitRects[splitBoxPrefix+"r"]
	t2 := s2.tabRects[0]
	dragFrom(d2, t2.X+1, t2.Y, a2.X+a2.W-2, a2.Y+a2.H/2)
	if s2.split() {
		t.Error("a lone tab split from its own pane")
	}
}

// Panes whose files were never opened (restored tabs load lazily) still
// show their tabs and their file after a tab drop, never the welcome view.
func TestDroppedTabsLeaveNoPaneOnTheWelcome(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n", "c.txt": "c\n"})
	abs, _ := filepath.Abs(root)
	if err := restore.Save(dir, abs, restore.Workspace{
		Tabs: []restore.Tab{{Path: "a.txt"}, {Path: "b.txt"}, {Path: "c.txt"}}, Path: "c.txt",
	}); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root, stateAt(dir))
	d.Resize(160, 50)
	s := d.State()
	if s.currentFile().path != "c.txt" || s.files["a.txt"] != nil {
		t.Fatalf("restored showing %q, a.txt loaded %v", s.currentFile().path, s.files["a.txt"] != nil)
	}
	area := s.splitRects[splitBoxPrefix+"r"]
	tab := s.tabRects[2] // c.txt, the shown one: b.txt shows in its place
	dragFrom(d, tab.X+1, tab.Y, area.X+area.W-2, area.Y+area.H/2)
	if !s.split() {
		t.Fatal("no split")
	}
	if strings.Contains(frameText(d.Frame()), "Open a file to start") {
		t.Fatalf("a pane shows the welcome view:\n%s", frameText(d.Frame()))
	}
	left := s.panes[s.splits.leaves()[0]]
	if f := s.files[left.shownPath()]; left.shownPath() != "b.txt" || f == nil || !f.ready() {
		t.Fatalf("the left pane shows %q (loaded %v)", left.shownPath(), f != nil && f.ready())
	}
	// Activating it shows its file, not an empty one.
	d.Send(cmdChord('1'))
	d.Settle()
	if s.currentFile().path != "b.txt" || !s.currentFile().ready() {
		t.Fatalf("⌘1 shows %q ready %v", s.currentFile().path, s.currentFile().ready())
	}
}

// Only the focused pane's active tab carries the accent edge; the other
// panes', and the editor's when focus is elsewhere, are neutral.
func TestOnlyTheFocusedPanesTabIsAccented(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	d := launch(t, root)
	openAll(t, d, "a.txt")
	s := d.State()
	d.Send(cmdChord('\\'))
	d.Settle()
	edges := func() map[string]layout.Fill {
		out := map[string]layout.Fill{}
		var walk func(n layout.Node)
		walk = func(n layout.Node) {
			if r, ok := n.(layout.Row); ok && r.Box.Edge == layout.SideTop && strings.Contains(r.ID, tabPrefix) {
				out[r.ID] = r.Box.EdgeFill
			}
			if c, ok := n.(interface{ GetChildren() []layout.Node }); ok {
				for _, k := range c.GetChildren() {
					walk(k)
				}
			}
		}
		walk(View(s, flatte.RenderContext{Width: 160, Height: 40, Graphical: true}).Root)
		return out
	}
	other := panePrefix + "0:" + tabPrefix + "0"
	if e := edges(); len(e) != 2 || e[tabPrefix+"0"] != layout.FillNone || e[other] != layout.FillBorder {
		t.Fatalf("focused split: %v", e)
	}
	s.focus.Select(int(PaneTree))
	if e := edges(); e[tabPrefix+"0"] != layout.FillBorder || e[other] != layout.FillBorder {
		t.Fatalf("focus in the files: %v", e)
	}
}

func TestSplitPaneCaretFollowsTextEditedInOtherPane(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "alpha beta omega\n"})
	d := launch(t, root)
	openAll(t, d, "a.txt")
	s := d.State()
	d.Send(cmdChord('\\'))
	d.Settle()
	if s.pane != 1 {
		t.Fatalf("split activated pane %d", s.pane)
	}
	s.currentFile().doc.SetCursor(buffer.Pos{Col: 13}, false) // inside omega
	s.activatePane(0)
	s.currentFile().doc.SetCursor(buffer.Pos{Col: 6}, false) // before beta
	typeText(d, "x ")
	d.Settle()

	s.activatePane(1)
	if got := s.currentFile().doc.Cursor(); got != (buffer.Pos{Col: 15}) {
		t.Fatalf("inactive caret moved to %v, want it on omega at column 15", got)
	}

	s.currentFile().doc.SetCursor(buffer.Pos{}, false)
	typeText(d, "q ")
	s.activatePane(0)
	if got := s.currentFile().doc.Cursor(); got != (buffer.Pos{Col: 10}) {
		t.Fatalf("pane 0 caret after pane 1 edit: %v, want column 10", got)
	}
	s.activatePane(1)
	if got := s.currentFile().doc.Cursor(); got != (buffer.Pos{Col: 2}) {
		t.Fatalf("pane 1 caret after its edit: %v, want column 2", got)
	}
	d.Send(cmdChord('z'))
	d.Settle()
	if got := s.currentFile().doc.Text().String(); got != "alpha x beta omega" {
		t.Fatalf("undo in pane 1: %q", got)
	}
	s.activatePane(0)
	if got := s.currentFile().doc.Cursor(); got != (buffer.Pos{Col: 8}) {
		t.Fatalf("pane 0 caret after undo in pane 1: %v, want column 8", got)
	}
	s.activatePane(1)
	d.Send(cmdChord('z', flatte.ModShift))
	d.Settle()
	if got := s.currentFile().doc.Text().String(); got != "q alpha x beta omega" {
		t.Fatalf("redo in pane 1: %q", got)
	}
}

func TestPaneActivationStartsANewUndoStep(t *testing.T) {
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "abc\n"})
	d := launch(t, root, stateAt(dir))
	openAll(t, d, "a.txt")
	s := d.State()
	d.Send(cmdChord('\\'))
	d.Settle()
	s.activatePane(0)
	s.currentFile().doc.SetCursor(buffer.Pos{}, false)
	typeText(d, "xy")
	s.activatePane(1)
	s.activatePane(0)
	typeText(d, "z")
	d.Send(cmdChord('z'))
	d.Settle()
	if got := s.currentFile().doc.Text().String(); got != "xyabc" {
		t.Fatalf("undo crossed a pane activation: %q", got)
	}
}

func TestSplitPanesKeepIndependentCaretsAndScroll(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": numbered(100, nil)})
	d := launch(t, root)
	d.Resize(160, 50)
	openAll(t, d, "a.txt")
	s := d.State()
	d.Send(cmdChord('\\'))
	d.Settle()

	s.currentFile().doc.SetCursor(buffer.Pos{Line: 60, Col: 2}, false)
	s.activePane().scroll = 45
	s.activatePane(0)
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 4, Col: 1}, false)
	s.activePane().scroll = 3
	s.activatePane(1)
	if got := s.currentFile().doc.Cursor(); got != (buffer.Pos{Line: 60, Col: 2}) || s.activePane().scroll != 45 {
		t.Fatalf("pane 1: cursor %v scroll %d", got, s.activePane().scroll)
	}
	s.activatePane(0)
	if got := s.currentFile().doc.Cursor(); got != (buffer.Pos{Line: 4, Col: 1}) || s.activePane().scroll != 3 {
		t.Fatalf("pane 0: cursor %v scroll %d", got, s.activePane().scroll)
	}
}

func TestTrashClosesTabShownInInactivePane(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
	d := launch(t, root)
	openAll(t, d, "a.txt", "b.txt", "a.txt")
	s := d.State()
	d.Send(cmdChord('\\'))
	d.Settle()
	openAll(t, d, "b.txt")
	if s.pane == 0 || s.panes[0].shownPath() != "a.txt" || s.activePane().shownPath() != "b.txt" {
		t.Fatalf("setup: active %d panes %+v", s.pane, s.panes)
	}

	s.closeTrashed(&treeOperation{kind: treeTrash, root: root, from: "a.txt"}, flatte.Effects[State]{})
	for i, pane := range s.panes {
		if pane.shownPath() == "a.txt" || slices.ContainsFunc(pane.tabs, func(tab paneTab) bool { return tab.terminal == nil && tab.path == "a.txt" }) {
			t.Fatalf("pane %d retained the trashed tab: %+v", i, pane)
		}
	}
	if s.files["a.txt"] != nil || s.tabbed("a.txt") {
		t.Fatalf("trashed file remained: tabs=%+v files=%v", s.panes, s.files)
	}
}

// Every pane draws to its own size, whichever one is active: a full-height
// pane shows all its lines beside two stacked ones, and a pane's scroll
// place survives a visit to a pane of another height.
func TestPanesDrawAtTheirOwnSize(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": numbered(100, nil), "b.txt": "b\nb\nb\n"})
	d := launch(t, root)
	d.Resize(160, 50)
	openAll(t, d, "a.txt")
	s := d.State()
	d.Send(cmdChord('\\'))
	d.Send(cmdChord('\\', flatte.ModShift)) // a | (a / a)
	d.Settle()
	openAll(t, d, "b.txt") // the bottom right pane shows a short file
	leftCol := func() (last string, rows int) {
		t.Helper()
		lines := strings.Split(frameText(d.Frame()), "\n")
		x := s.splitRects[splitBoxPrefix+"r.0"]
		for _, l := range lines {
			cells := []rune(l)
			cell := strings.TrimSpace(string(cells[min(x.X, len(cells)):min(x.X+6, len(cells))]))
			if n, err := strconv.Atoi(cell); err == nil {
				last = strconv.Itoa(n)
				rows++
			}
		}
		return last, rows
	}
	d.Send(cmdChord('1'))
	d.Settle()
	wantLast, want := leftCol()
	if full := s.editorRows; want < full || want < 30 {
		t.Fatalf("active left pane shows %d lines of %d rows", want, full)
	}
	for _, k := range []rune{'2', '3'} {
		d.Send(cmdChord(k))
		d.Settle()
		if last, rows := leftCol(); rows != want || last != wantLast {
			t.Errorf("pane %c active: the left pane shows %d lines to %s, want %d to %s", k, rows, last, want, wantLast)
		}
	}

	// The wheel over the inactive left pane stops where its last line is at
	// its own bottom.
	r := s.splitRects[splitBoxPrefix+"r.0"]
	for range 60 {
		d.Send(flatte.MouseEvent{X: r.X + 10, Y: r.Y + 10, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
	}
	d.Settle()
	if last, rows := leftCol(); rows != want || last != strconv.Itoa(s.files[s.panes[0].shownPath()].doc.Lines()) {
		t.Errorf("scrolled to the end: %d lines to %s", rows, last)
	}

	// A short pane at its end stays there when a taller one was active.
	d.Send(cmdChord('2'))
	d.Settle()
	s.scrollBy(1000)
	at := s.activePane().scroll
	d.Send(cmdChord('1'))
	d.Settle()
	d.Send(cmdChord('2'))
	if s.activePane().scroll != at {
		t.Errorf("scroll %d after visiting the tall pane, was %d", s.activePane().scroll, at)
	}
}
