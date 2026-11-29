package app

import (
	"slices"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/restore"
)

func TestWorkspaceTreeMovesBothPaneKinds(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
	d := launch(t, root)
	d.Resize(160, 50)
	openAll(t, d, "a.txt", "b.txt")
	s := d.State()
	d.Send(cmdChord('\\'))
	d.Settle()
	d.Send(cmdJ())
	d.Settle()
	d.Frame()

	before := s.splits.refs()
	termTab := s.rects[termTabPrefix+"0"]
	editorPath, _ := s.splits.pathOfRef(splitRef{Pane: 0})
	editorRect := s.splitRects[splitBoxPrefix+pathString(editorPath)]
	dragFrom(d, termTab.X+1, termTab.Y, editorRect.X+editorRect.W/2, editorRect.Y+editorRect.H/2)
	if !slices.Equal(s.splits.refs(), before) {
		t.Fatalf("a terminal tab entered an editor strip: %+v", s.splits.refs())
	}

	termTab = s.rects[termTabPrefix+"0"]
	dragFrom(d, termTab.X+1, termTab.Y, editorRect.X+editorRect.W-1, editorRect.Y+editorRect.H/2)
	want := []splitRef{{Pane: 0}, {Pane: 0, Term: true}, {Pane: 1}}
	if got := s.splits.refs(); !slices.Equal(got, want) || s.splits.Down {
		t.Fatalf("terminal between editors: %+v, want %+v", got, want)
	}

	tm := s.terms.current()
	if tm == nil || tm.pane != 0 {
		t.Fatalf("moved terminal pane %v", tm)
	}
	s.hideTerminal()
	d.Frame()
	if !slices.Equal(s.splits.refs(), want) {
		t.Fatalf("hiding changed saved leaves: %+v", s.splits.refs())
	}
	if got := s.workspaceTree().refs(); !slices.Equal(got, []splitRef{{Pane: 0}, {Pane: 1}}) {
		t.Fatalf("hidden terminal boxes were not pruned: %+v", got)
	}
	d.Send(cmdJ())
	d.Settle()
	d.Frame()
	if !s.terms.open || s.focused() != PaneTerminal {
		t.Fatalf("⌘J did not reopen and focus terminals: open %v focus %v", s.terms.open, s.focused())
	}
	if _, ok := s.rects[tid(tm.pane, idTermBody)]; !ok {
		t.Fatal("the terminal body did not return")
	}
	body := s.rects[tid(tm.pane, idTermBody)]
	grid := s.termGridSize(body, layout.PointRect{}, false)
	if cols, rows := tm.screen.Size(); cols != grid.W || rows != grid.H {
		t.Fatalf("moved terminal size %dx%d, body grid %dx%d", cols, rows, grid.W, grid.H)
	}
	s.focus.Select(int(PaneEditor))
	d.Send(flatte.MouseEvent{X: body.X + 2, Y: body.Y + 1, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Settle()
	if s.focused() != PaneTerminal {
		t.Fatalf("clicking the terminal pane left focus on %v", s.focused())
	}

	// ⌘J hides and restores terminals in the mixed tree.
	d.Send(cmdJ())
	d.Settle()
	if s.focused() != PaneEditor || s.terms.open {
		t.Fatalf("⌘J did not hide the workspace terminals: focus %v, open %v", s.focused(), s.terms.open)
	}
	d.Send(cmdJ())
	d.Settle()
	if s.focused() != PaneTerminal || !s.terms.open {
		t.Fatalf("⌘J did not reopen the workspace terminals: focus %v, open %v", s.focused(), s.terms.open)
	}
	d.Send(cmdChord('1'))
	d.Send(cmdChord('2'))
	d.Settle()
	if s.pane != 1 {
		t.Fatalf("⌘2 selected editor pane %d", s.pane)
	}
	d.Send(cmdChord('w'))
	d.Settle()
	if len(s.panes) != 1 || !s.terms.open || !slices.Equal(s.splits.refs(), []splitRef{{Pane: 0}, {Pane: 0, Term: true}}) {
		t.Fatalf("closing an editor split lost the terminal: panes %d, tree %+v", len(s.panes), s.splits.refs())
	}

	// The last editor tab can move to a terminal edge and back across kinds.
	d.Frame()
	editorTab := s.rects[tabPrefix+"0"]
	termPath, _ := s.splits.pathOfRef(splitRef{Pane: 0, Term: true})
	termRect := s.splitRects[splitBoxPrefix+pathString(termPath)]
	dragFrom(d, editorTab.X+1, editorTab.Y, termRect.X+termRect.W-1, termRect.Y+termRect.H/2)
	if len(s.splits.leavesOf(false)) != 1 || len(s.splits.leavesOf(true)) != 1 {
		t.Fatalf("editor tab did not split beside the terminal: %+v", s.splits.refs())
	}

	d.Frame()
	termTab = s.rects[termTabPrefix+"0"]
	editorPath, _ = s.splits.pathOfRef(splitRef{Pane: 0})
	editorRect = s.splitRects[splitBoxPrefix+pathString(editorPath)]
	dragFrom(d, termTab.X+1, termTab.Y, editorRect.X+editorRect.W-1, editorRect.Y+editorRect.H/2)
	if len(s.splits.leavesOf(false)) != 1 || len(s.splits.leavesOf(true)) != 1 {
		t.Fatalf("terminal tab did not move to an editor edge: %+v", s.splits.refs())
	}
	body = s.rects[tid(tm.pane, idTermBody)]
	grid = s.termGridSize(body, layout.PointRect{}, false)
	if cols, rows := tm.screen.Size(); cols != grid.W || rows != grid.H {
		t.Fatalf("terminal resize after move is %dx%d, body grid %dx%d", cols, rows, grid.W, grid.H)
	}

	s.closeTerminal(s.terms.cur, false)
	d.Frame()
	if len(s.splits.leavesOf(true)) != 0 {
		t.Fatalf("closing the last terminal left leaves: %+v", s.splits.refs())
	}
}

func TestLegacyWorkspaceSplitsMigrateToLayout(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
	w := restore.Workspace{
		Tabs: []restore.Tab{{Path: "b.txt"}}, Path: "b.txt",
		Panes: []restore.Pane{
			{Tabs: []restore.Tab{{Path: "a.txt"}}, Path: "a.txt"},
			{Tabs: []restore.Tab{{Path: "b.txt"}}, Path: "b.txt"},
		},
		Pane: 1,
		Splits: &restore.Split{Kids: []restore.Split{
			{Pane: 0, Weight: 2}, {Pane: 1, Weight: 1},
		}},
		Sizes:    restore.Sizes{TermRows: 7},
		TermOpen: true,
		Terms:    []restore.Term{{Dir: root, Pane: 0}, {Dir: root, Pane: 1}},
		TermSplits: &restore.Split{Down: true, Kids: []restore.Split{
			{Pane: 0, Weight: 1}, {Pane: 1, Weight: 1},
		}},
		TermShown: []int{0, 1},
	}
	if err := restore.Save(dir, root, w); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root, stateAt(dir))
	d.Frame()
	s := d.State()
	want := []splitRef{{Pane: 0}, {Pane: 1}, {Pane: 0, Term: true}, {Pane: 1, Term: true}}
	if got := s.splits.refs(); !slices.Equal(got, want) || !s.splits.Down {
		t.Fatalf("migrated tree %+v, want %+v", got, want)
	}
	if s.splits.Kids[1].Weight < 8 || len(s.terms.panes) != 2 {
		t.Fatalf("terminal migration weight/panes: %+v, %d", s.splits.Kids[1], len(s.terms.panes))
	}
	saved := s.snapshot()
	if saved.Layout == nil || saved.Splits != nil || saved.TermSplits != nil || saved.TermRows != 0 {
		t.Fatalf("new snapshot kept legacy fields: %+v", saved)
	}
	d.Close()
	if err := restore.Save(dir, root, saved); err != nil {
		t.Fatal(err)
	}
	d = launch(t, root, stateAt(dir))
	d.Frame()
	if got := d.State().splits.refs(); !slices.Equal(got, want) {
		t.Fatalf("restored new layout %+v, want %+v", got, want)
	}
}
