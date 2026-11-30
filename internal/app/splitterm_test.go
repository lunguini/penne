package app

import (
	"slices"
	"testing"
)

// Dragging one of a pane's terminals to its edge splits it into a pane of
// its own: each terminal is in one tab of one pane, and closing them all
// leaves no terminal pane behind (the dragged tab was added to its new
// pane twice, so closing one left a tab of a closed terminal).
func TestTerminalDraggedToAnEdgeSplitsOnce(t *testing.T) {
	t.Parallel()
	for _, edge := range []string{"right", "bottom"} {
		t.Run(edge, func(t *testing.T) {
			t.Parallel()
			d, _ := editing(t, "README.md")
			s := d.State()
			d.Frame()
			first, _ := withTerminal(t, d)
			second, _ := withTerminal(t, d)
			d.Frame()
			tab, ok := terminalTabRect(s, second)
			_, body, ok2 := rectEnding(s, idTermBody)
			if !ok || !ok2 {
				t.Fatal("no terminal tab or body")
			}
			x, y := body.X+body.W-1, body.Y+body.H/2
			if edge == "bottom" {
				x, y = body.X+body.W/2, body.Y+body.H-1
			}
			dragFrom(d, tab.X+1, tab.Y, x, y)
			d.Frame()
			if n := len(s.terminalOnlyPanes()); n != 2 {
				t.Fatalf("%d terminal panes after the split", n)
			}
			for _, tm := range []*terminal{first, second} {
				count := 0
				for _, p := range s.panes {
					count += len(slices.DeleteFunc(slices.Clone(p.tabs), func(tab paneTab) bool { return tab.terminal != tm }))
				}
				if count != 1 {
					t.Fatalf("terminal %d in %d tabs", slices.Index(s.terms.list, tm), count)
				}
			}
			for len(s.terms.list) > 0 {
				s.closeTerminal(0, true)
				d.Frame()
			}
			if n := len(s.terminalOnlyPanes()); n != 0 {
				t.Fatalf("%d terminal panes left with no terminals", n)
			}
		})
	}
}

// A terminal pane's first tab starts at the pane's left edge, as an
// editor pane's does (a caption's inset was left in front of it).
func TestTerminalTabsLineUpWithEditorTabs(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	s := d.State()
	d.Frame()
	tm, _ := withTerminal(t, d)
	d.Frame()
	termTab, ok := terminalTabRect(s, tm)
	_, header, ok2 := rectEnding(s, idTermHeader)
	if !ok || !ok2 {
		t.Fatal("no terminal tab or header")
	}
	if termTab.X != header.X {
		t.Errorf("terminal tab at x %d, its bar starts at %d", termTab.X, header.X)
	}
}
