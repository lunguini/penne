package app

import (
	"slices"
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/restore"
)

func TestCmdJLeavesMixedPanesVisible(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
	d := launch(t, root)
	d.Resize(160, 50)
	openAll(t, d, "a.txt", "b.txt")
	s := d.State()
	d.Send(cmdChord('\\'))
	d.Settle()
	d.Send(cmdJ())
	d.Send(cmdKey('t'))
	d.Settle()
	d.Frame()
	tm := s.terms.list[1]
	tab, ok := terminalTabRect(s, tm)
	if !ok {
		t.Fatal("no terminal tab")
	}
	_, body, ok := rectEnding(s, paneTarget(s, 0, idEditorBody))
	if !ok {
		t.Fatal("no editor pane body")
	}
	dragFrom(d, tab.X+1, tab.Y, body.X+body.W/2, body.Y+body.H/2)
	if s.terminalPane(tm) != 0 || s.panes[0].terminalOnly() {
		t.Fatalf("terminal did not join editor pane: %+v", s.panes[0])
	}
	if !s.terms.open || s.panes[0].terminal() != tm {
		t.Fatalf("mixed pane setup: open %v shown %v", s.terms.open, s.panes[0].terminal())
	}

	// Focus the remaining terminal-only pane, then hide it.
	other := s.terminalPane(s.terms.list[0])
	r := s.rects[paneTarget(s, other, idTermBody)]
	d.Send(flatte.MouseEvent{X: r.X + 2, Y: r.Y + 1, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Settle()
	if s.pane != other || s.focused() != PaneTerminal {
		t.Fatalf("terminal-only pane did not take focus: pane %d focus %v", s.pane, s.focused())
	}
	d.Send(cmdJ())
	d.Settle()
	if s.terms.open || s.focused() != PaneEditor || s.pane == other {
		t.Fatalf("hide: open %v focus %v pane %d", s.terms.open, s.focused(), s.pane)
	}
	if !slices.Contains(s.workspaceTree().leaves(), 0) || slices.Contains(s.workspaceTree().leaves(), other) {
		t.Fatalf("hidden tree leaves %v", s.workspaceTree().leaves())
	}
	d.Send(cmdJ())
	d.Settle()
	if !s.terms.open || s.terminalPane(tm) != 0 {
		t.Fatalf("show lost mixed pane: open %v pane %d", s.terms.open, s.terminalPane(tm))
	}
}

func TestLegacyWorkspaceLayoutsMigrate(t *testing.T) {
	t.Parallel()
	for _, shared := range []bool{true, false} {
		t.Run(map[bool]string{true: "shared-tree", false: "separate-trees"}[shared], func(t *testing.T) {
			dir := withState(t)
			root := restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
			w := restore.Workspace{
				Panes: []restore.Pane{
					{Tabs: []restore.Tab{{Path: "a.txt"}}, Path: "a.txt"},
					{Tabs: []restore.Tab{{Path: "b.txt"}}, Path: "b.txt"},
				},
				Pane: 1, TermOpen: true,
				Terms:     []restore.Term{{Dir: root, Pane: 0}, {Dir: root, Pane: 1}},
				TermShown: []int{0, 1},
			}
			if shared {
				w.Layout = &restore.Split{Down: true, Kids: []restore.Split{
					{Pane: 0, Weight: 2}, {Pane: 1, Weight: 1},
					{Pane: 0, Term: true, Weight: 1}, {Pane: 1, Term: true, Weight: 1},
				}}
			} else {
				w.Splits = &restore.Split{Kids: []restore.Split{{Pane: 0, Weight: 2}, {Pane: 1, Weight: 1}}}
				w.TermSplits = &restore.Split{Down: true, Kids: []restore.Split{{Pane: 0}, {Pane: 1}}}
			}
			if err := restore.Save(dir, root, w); err != nil {
				t.Fatal(err)
			}
			d := launch(t, root, stateAt(dir))
			d.Frame()
			s := d.State()
			if got, want := s.splits.leaves(), []int{0, 1, 2, 3}; !slices.Equal(got, want) {
				t.Fatalf("migrated tree %v, want %v", got, want)
			}
			if len(s.terms.list) != 2 || len(s.terminalOnlyPanes()) != 2 {
				t.Fatalf("restored %d terminals in %v panes", len(s.terms.list), s.terminalOnlyPanes())
			}
			saved := s.snapshot()
			if saved.Layout == nil || saved.Splits != nil || saved.TermSplits != nil || len(saved.TermShown) != 0 {
				t.Fatalf("new snapshot kept old fields: %+v", saved)
			}
			d.Close()
		})
	}
}
