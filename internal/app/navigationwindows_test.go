package app

import (
	"testing"
)

// The open texts every window has are one table, by path on disk: a file
// edited and unsaved in another window is read as that window has it.
func TestNavigationSourcesReadEveryWindow(t *testing.T) {
	t.Parallel()
	d, _, first, second, _ := sharedWindows(t)
	openIn(t, d, first, "y.txt")
	focusWindow(d, first)
	typeIn(d, "typed")
	y := first.s.files["y.txt"]
	if y == nil || !y.doc.Dirty() {
		t.Fatal("y.txt is not edited")
	}
	if got := second.s.navigationSources()[first.s.diskPath("y.txt")]; got.String() != y.doc.Text().String() {
		t.Fatalf("the other window's text of y.txt: %q, want %q", got, y.doc.Text())
	}
}
