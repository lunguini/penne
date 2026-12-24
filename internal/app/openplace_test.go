package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
)

// overTerminal is a workspace with a.txt open over a terminal that has the
// keyboard.
func overTerminal(t *testing.T) (*flatest.Driver[State], *terminal) {
	t.Helper()
	root := gitWorkspace(t, map[string]string{"a.txt": "alpha\n", "b.txt": "one\nneedle\n"}, map[string]string{"b.txt": "one\nneedle 2\n"})
	d := openWorkspace(t, root, 160)
	d.Resize(160, 45)
	openAll(t, d, "a.txt")
	tm, _ := withTerminal(t, d)
	d.Frame()
	return d, tm
}

// Whatever opens a file, the terminal that had the keyboard stays in view.
func TestFilesOpenBesideTheTerminal(t *testing.T) {
	t.Parallel()
	for name, way := range map[string]struct {
		open func(t *testing.T, d *flatest.Driver[State], tm *terminal)
		tab  string // what opens, "" for a page
	}{
		"tree": {func(t *testing.T, d *flatest.Driver[State], _ *terminal) {
			x, y := textPos(t, d, "b.txt", 0, 0, 40)
			d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: 1})
		}, "b.txt"},
		"link": {func(_ *testing.T, d *flatest.Driver[State], _ *terminal) {
			d.State().openAt(place{path: "b.txt", line: 2}, flatte.Effects[State]{})
		}, "b.txt"},
		"already open": {func(_ *testing.T, d *flatest.Driver[State], _ *terminal) {
			d.State().openAt(place{path: "a.txt", line: 1}, flatte.Effects[State]{})
		}, "a.txt"},
		"launcher": {func(_ *testing.T, d *flatest.Driver[State], _ *terminal) {
			d.Send(flatte.MenuEvent{ID: mGoToFile})
			typeText(d, "b.txt")
			d.Settle()
			d.Send(key(flatte.KeyEnter))
		}, "b.txt"},
		"review": {func(_ *testing.T, d *flatest.Driver[State], _ *terminal) {
			d.Send(flatte.MenuEvent{ID: mChangedFiles})
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, tm := overTerminal(t)
			s := d.State()
			fileView, termPane := s.panes[0].viewID, s.terminalPane(tm)
			way.open(t, d, tm)
			d.Settle()
			if s.panes[termPane].terminal() != tm || len(s.panes[termPane].tabs) != 1 {
				t.Fatalf("the terminal's pane holds %+v", s.panes[termPane].tabs)
			}
			if s.activePane().viewID != fileView || s.focused() != PaneEditor || len(s.panes) != 2 {
				t.Fatalf("active pane %d, focus %v, %d panes", s.pane, s.focused(), len(s.panes))
			}
			if got := s.currentFile().path; way.tab != "" && got != way.tab || way.tab == "" && !isPage(got) {
				t.Fatalf("shows %q", got)
			}
			n := 0
			for _, p := range s.panes {
				for _, tab := range p.tabs {
					if tab.path == "a.txt" {
						n++
					}
				}
			}
			if n != 1 {
				t.Fatalf("a.txt is open %d times", n)
			}
		})
	}
}

// With only a terminal in view a file gets a pane of its own over it.
func TestFileSplitsOffATerminalAlone(t *testing.T) {
	t.Parallel()
	d, tm := overTerminal(t)
	s := d.State()
	s.activatePane(0)
	s.closeTab("a.txt", flatte.Effects[State]{})
	d.Settle()
	if len(s.panes) != 1 || s.activePane().terminal() != tm {
		t.Fatalf("want the terminal alone: %d panes", len(s.panes))
	}
	openAll(t, d, "b.txt")
	d.Frame()
	if len(s.panes) != 2 || s.panes[s.terminalPane(tm)].terminal() != tm || s.currentFile().path != "b.txt" {
		t.Fatalf("%d panes, shows %q", len(s.panes), s.currentFile().path)
	}
	if order := s.splits.leaves(); order[0] != s.pane {
		t.Fatalf("the file's pane is not first: %v, active %d", order, s.pane)
	}
	if !strings.Contains(frameText(d.Frame()), "needle") {
		t.Fatalf("not drawn:\n%s", frameText(d.Frame()))
	}
	openAll(t, d, "a.txt") // the next one joins it
	if len(s.panes) != 2 {
		t.Fatalf("%d panes", len(s.panes))
	}
}

// A pane with both kinds counts as what it shows: a file joins it while it
// shows a file, and goes elsewhere while it shows its terminal, but for a
// file that is already one of its tabs.
func TestMixedPaneWhileItShowsItsTerminal(t *testing.T) {
	t.Parallel()
	d, tm := mixedPane(t)
	s := d.State()
	openAll(t, d, "long.txt")
	if len(s.panes) != 1 || len(s.activePane().tabs) != 3 {
		t.Fatalf("showing a file: %d panes, tabs %+v", len(s.panes), s.activePane().tabs)
	}
	s.showTerminal(tm)
	openAll(t, d, "README.md")
	if len(s.panes) != 1 || s.currentFile().path != "README.md" {
		t.Fatalf("its own tab: %d panes, shows %q", len(s.panes), s.currentFile().path)
	}
	s.showTerminal(tm)
	strip := len(s.activePane().tabs)
	openAll(t, d, "docs/notes.md")
	p := s.terminalPane(tm)
	if len(s.panes) != 2 || s.panes[p].terminal() != tm || len(s.panes[p].tabs) != strip || s.currentFile().path != "docs/notes.md" {
		t.Fatalf("showing the terminal: %d panes, strip %+v, shows %q", len(s.panes), s.panes[p].tabs, s.currentFile().path)
	}
}

// A file can be asked for before the first layout, with a terminal in the
// active pane: the penne command, a restored workspace.
func TestOpenBesideATerminalBeforeTheFirstLayout(t *testing.T) {
	t.Parallel()
	s := testState(t, restoreRoot(t, map[string]string{"a.txt": "a\n"}))
	s.panes = []paneState{{viewID: 1, shown: -1}, {viewID: 2, tabs: []paneTab{{terminal: &terminal{}}}}}
	s.splits, s.pane, s.terms.open = splitBox{Kids: []splitBox{{Pane: 0}, {Pane: 1}}}, 1, true
	s.leaveTerminalPane("a.txt")
	if s.pane != 0 {
		t.Fatalf("active pane %d, want the files'", s.pane)
	}
}
