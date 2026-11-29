package app

import (
	"slices"
	"testing"
)

func TestWorkspaceTreeIndexesEachPaneOnce(t *testing.T) {
	t.Parallel()
	b := leafBox(0)
	if !b.insertRef(splitRef{Pane: 0}, splitRef{Pane: 1}, true, false) {
		t.Fatal("insert pane below")
	}
	if !b.insertRef(splitRef{Pane: 1}, splitRef{Pane: 2}, false, false) {
		t.Fatal("insert pane beside")
	}
	if got, want := b.refs(), []splitRef{{Pane: 0}, {Pane: 1}, {Pane: 2}}; !slices.Equal(got, want) {
		t.Fatalf("leaves %+v, want %+v", got, want)
	}
	if p, ok := b.pathOf(1); !ok || !slices.Equal(p, []int{1, 0}) {
		t.Fatalf("path of pane 1 %v, %v", p, ok)
	}
	b.removeRef(splitRef{Pane: 1})
	if got, want := b.refs(), []splitRef{{Pane: 0}, {Pane: 1}}; !slices.Equal(got, want) {
		t.Fatalf("after close %+v", got)
	}
}

func TestTerminalOnlyPaneProjection(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.panes = []paneState{
		{viewID: 1, tabs: []paneTab{{path: "a.go"}}, shown: 0},
		{viewID: 2, tabs: []paneTab{{terminal: &terminal{}}}, shown: 0},
		{viewID: 3, tabs: []paneTab{{terminal: &terminal{}}}, shown: 0},
	}
	s.splits = splitBox{Down: true, Kids: []splitBox{
		{Down: false, Kids: []splitBox{leafBox(0), leafBox(1)}},
		leafBox(2),
	}}
	if s.firstTerminalPane() != 1 || s.topRightTerminalPane() != 1 {
		t.Fatalf("terminal caption panes: first %d, top-right %d", s.firstTerminalPane(), s.topRightTerminalPane())
	}
	if path, i, ok := s.borderBeforeTerminal(2); !ok || len(path) != 0 || i != 1 {
		t.Fatalf("border before lower terminal: %v %d %v", path, i, ok)
	}
	if got := s.withoutTerminalOnly(s.splits).leaves(); !slices.Equal(got, []int{0}) {
		t.Fatalf("visible panes while closed: %v", got)
	}
	if got := s.splits.leaves(); !slices.Equal(got, []int{0, 1, 2}) {
		t.Fatalf("opening changed the stored panes: %v", got)
	}
}
