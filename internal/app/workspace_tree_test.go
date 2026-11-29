package app

import (
	"slices"
	"testing"
)

func TestWorkspaceTreeMixedLeaves(t *testing.T) {
	t.Parallel()
	b := leafBox(0)
	if !b.insertRef(splitRef{Pane: 0}, splitRef{Term: true, Pane: 0}, true, false) {
		t.Fatal("insert terminal below editor")
	}
	if !b.insertRef(splitRef{Term: true, Pane: 0}, splitRef{Pane: 1}, false, false) {
		t.Fatal("insert editor beside terminal")
	}
	want := []splitRef{{Pane: 0}, {Term: true, Pane: 0}, {Pane: 1}}
	if got := b.refs(); !slices.Equal(got, want) {
		t.Fatalf("leaves %+v, want %+v", got, want)
	}
	if p, ok := b.pathOfRef(splitRef{Term: true, Pane: 0}); !ok || !slices.Equal(p, []int{1, 0}) {
		t.Fatalf("terminal path %v, %v", p, ok)
	}

	b.removeRef(splitRef{Term: true, Pane: 0})
	if got := b.refs(); !slices.Equal(got, []splitRef{{Pane: 0}, {Pane: 1}}) {
		t.Fatalf("after terminal removal %+v", got)
	}
	b.removeRef(splitRef{Pane: 0})
	if got := b.refs(); !slices.Equal(got, []splitRef{{Pane: 0}}) {
		t.Fatalf("editor indexes were not renumbered independently: %+v", got)
	}
}

func TestWorkspaceTreeTerminalCorners(t *testing.T) {
	t.Parallel()
	b := splitBox{Down: true, Kids: []splitBox{
		{Down: false, Kids: []splitBox{leafBox(0), termLeafBox(0)}},
		termLeafBox(1),
	}}
	if got := b.firstTerminal(); got != 0 {
		t.Fatalf("first terminal %d", got)
	}
	if got := b.topRightTerminal(); got != 0 {
		t.Fatalf("top-right terminal %d", got)
	}
	if !b.terminalOnTop(0) || b.terminalOnTop(1) {
		t.Fatalf("terminal top edges: 0=%v 1=%v", b.terminalOnTop(0), b.terminalOnTop(1))
	}
}
