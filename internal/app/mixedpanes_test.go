package app

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"
)

func rectEnding(s *State, suffix string) (string, layout.Rect, bool) {
	for id, r := range s.rects {
		if strings.HasSuffix(id, suffix) {
			return id, r, true
		}
	}
	return "", layout.Rect{}, false
}

func terminalTabRect(s *State, tm *terminal) (layout.Rect, bool) {
	p := s.terminalPane(tm)
	if p < 0 {
		return layout.Rect{}, false
	}
	i := slices.IndexFunc(s.panes[p].tabs, func(tab paneTab) bool { return tab.terminal == tm })
	if i < 0 {
		return layout.Rect{}, false
	}
	id := paneID(p) + tabPrefix + strconv.Itoa(i)
	if p == s.pane {
		id = tabPrefix + strconv.Itoa(i)
	}
	r, ok := s.rects[id]
	return r, ok
}

func TestFileTabJoinsTerminalPaneAndKeepsTerminal(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	s := d.State()
	d.Frame()
	s.splits = leafBox(0)
	tm, _ := withTerminal(t, d)
	d.Frame()

	fileTab, ok := tabRectAt(s, 0, 0)
	if !ok {
		t.Fatal("no file tab")
	}
	_, body, ok := rectEnding(s, idTermBody)
	if !ok {
		t.Fatal("no terminal body")
	}
	dragFrom(d, fileTab.X+1, fileTab.Y, body.X+body.W/2, body.Y+body.H/2)
	d.Frame()
	if len(s.splits.refs()) != 1 || !s.tabbed("README.md") {
		t.Fatalf("file tab did not join the terminal pane: leaves %+v", s.splits.refs())
	}
	if s.focused() != PaneEditor {
		t.Fatalf("joined file has focus %v", s.focused())
	}

	_, ok = terminalTabRect(s, tm)
	if !ok {
		t.Fatal("terminal tab disappeared from the shared pane")
	}
	text := frameText(d.Frame())
	if !strings.Contains(text, "README.md") || !strings.Contains(text, tm.name()) {
		t.Fatalf("both tab kinds are not shown together:\n%s", text)
	}

	d.Send(cmdKey('w'))
	d.Settle()
	if len(s.splits.refs()) != 1 || len(s.terms.list) != 1 || s.tabbed("README.md") || s.focused() != PaneTerminal {
		t.Fatalf("closing the last file removed or hid the terminal: leaves %+v, terminals %d, focus %v", s.splits.refs(), len(s.terms.list), s.focused())
	}
}

func TestTerminalTabJoinsEditorPaneAndUsesShownKind(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	s := d.State()
	d.Frame()
	s.splits = leafBox(0)
	tm, q := withTerminal(t, d)
	d.Frame()

	termTab, ok := terminalTabRect(s, tm)
	if !ok {
		t.Fatal("no terminal tab")
	}
	_, body, ok := rectEnding(s, idEditorBody)
	if !ok {
		t.Fatal("no editor body")
	}
	dragFrom(d, termTab.X+1, termTab.Y, body.X+body.W/2, body.Y+body.H/2)
	d.Frame()
	if len(s.splits.refs()) != 1 || len(s.terms.list) != 1 {
		t.Fatalf("terminal tab did not join the editor pane: %+v", s.splits.refs())
	}

	_, body, ok = rectEnding(s, idTermBody)
	if !ok {
		t.Fatal("the shown terminal has no body")
	}
	cols, rows := tm.screen.Size()
	grid := s.termGridSize(body, layout.PointRect{}, false)
	if cols != grid.W || rows != grid.H {
		t.Fatalf("terminal size %dx%d, pane body %dx%d", cols, rows, grid.W, grid.H)
	}

	fileTab, ok := s.rects[tabPrefix+"0"]
	if !ok {
		t.Fatal("no file tab in the shared strip")
	}
	d.Send(flatte.MouseEvent{X: fileTab.X + fileTab.W/2, Y: fileTab.Y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Settle()
	if s.focused() != PaneEditor {
		t.Fatalf("file tab switch left focus at %v", s.focused())
	}
	typeText(d, "mixed-file")
	if !strings.Contains(strings.Join(s.currentFile().doc.Text().LinesRange(nil, 0, s.currentFile().doc.Lines()), "\n"), "mixed-file") {
		t.Fatal("typing while the file is shown did not edit it")
	}

	terminalTab, ok := terminalTabRect(s, tm)
	if !ok {
		t.Fatal("no terminal tab in the shared strip")
	}
	d.Send(flatte.MouseEvent{X: terminalTab.X + terminalTab.W/2, Y: terminalTab.Y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Settle()
	if s.focused() != PaneTerminal {
		t.Fatalf("terminal tab switch left focus at %v", s.focused())
	}
	typeText(d, "mixed-terminal")
	if got := readQueue(q, "mixed-terminal"); !strings.Contains(got, "mixed-terminal") {
		t.Fatalf("typing while the terminal is shown sent %q", got)
	}
}

// mixedPane is one pane holding README.md and a terminal tab (dropped
// into it), the file shown.
func mixedPane(t *testing.T) (*flatest.Driver[State], *terminal) {
	t.Helper()
	d, _ := editing(t, "README.md")
	s := d.State()
	d.Frame()
	s.splits = leafBox(0)
	tm, _ := withTerminal(t, d)
	d.Frame()
	termTab, ok := terminalTabRect(s, tm)
	_, body, ok2 := rectEnding(s, idEditorBody)
	if !ok || !ok2 {
		t.Fatal("no terminal tab or editor body")
	}
	dragFrom(d, termTab.X+1, termTab.Y, body.X+body.W/2, body.Y+body.H/2)
	d.Frame()
	fileTab := s.rects[tabPrefix+"0"]
	d.Send(flatte.MouseEvent{X: fileTab.X + fileTab.W/2, Y: fileTab.Y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Settle()
	if len(s.panes) != 1 || len(s.activePane().tabs) != 2 || s.activePane().terminal() != nil {
		t.Fatalf("not one mixed pane showing the file: %d panes, tabs %+v", len(s.panes), s.activePane().tabs)
	}
	return d, tm
}

func TestMixedPaneShowingAFileKeepsNewTerminalHere(t *testing.T) {
	t.Parallel()
	d, _ := mixedPane(t)
	s := d.State()
	d.Frame()
	plus, ok := s.rects[idTermNew]
	if !ok {
		t.Fatal("a mixed pane showing its file has no New Terminal Here")
	}
	d.Send(flatte.MouseEvent{X: plus.X, Y: plus.Y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Send(flatte.MouseEvent{X: plus.X, Y: plus.Y, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	d.Settle()
	if len(s.panes) != 1 || len(s.activePane().tabs) != 3 || s.activePane().terminal() == nil {
		t.Fatalf("New Terminal Here did not open a tab in this pane: %d panes, tabs %+v", len(s.panes), s.activePane().tabs)
	}
}

func TestClosingAMixedPanesLastFileShowsItsTerminal(t *testing.T) {
	t.Parallel()
	d, tm := mixedPane(t)
	s := d.State()
	s.closeTab("README.md", flatte.Effects[State]{})
	d.Frame()
	if len(s.panes) != 1 || len(s.activePane().tabs) != 1 || s.activePane().terminal() != tm {
		t.Fatalf("after closing the file: %d panes, tabs %+v", len(s.panes), s.activePane().tabs)
	}
	if s.focused() != PaneTerminal {
		t.Fatalf("focus %v, want the terminal now shown", s.focused())
	}
}

func TestHidingTerminalsLeavesAMixedPanesShownTerminal(t *testing.T) {
	t.Parallel()
	d, tm := mixedPane(t)
	s := d.State()
	tab, _ := terminalTabRect(s, tm)
	d.Send(flatte.MouseEvent{X: tab.X + tab.W/2, Y: tab.Y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Settle()
	d.Send(flatte.MenuEvent{ID: mNewTerm}) // a terminal-only pane, now active
	d.Settle()
	if len(s.panes) != 2 || !s.activePane().terminalOnly() {
		t.Fatalf("want a terminal-only pane active: %d panes", len(s.panes))
	}
	s.hideTerminal()
	d.Frame()
	if s.pane != 0 || s.activePane().terminal() != tm || s.focused() != PaneTerminal {
		t.Fatalf("after hiding: pane %d shows %+v, focus %v", s.pane, s.activePane().shownTab(), s.focused())
	}
}

func TestMixedLayoutRestoresWithoutTerminals(t *testing.T) {
	t.Parallel()
	d, _ := mixedPane(t)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mNewTerm}) // and a terminal-only pane
	d.Settle()
	w := s.snapshot()
	if len(w.Panes) != 2 || w.Layout == nil {
		t.Fatalf("snapshot panes %d layout %v", len(w.Panes), w.Layout)
	}
	fresh := testState(t, s.root)
	fresh.applyState(w, false, flatte.Effects[State]{})
	if len(fresh.panes) != 1 || len(fresh.panes[0].tabs) != 1 || fresh.panes[0].tabs[0].path != "README.md" {
		t.Fatalf("restored without terminals: %+v", fresh.panes)
	}
	if refs := fresh.splits.refs(); len(refs) != 1 || refs[0].Pane != 0 {
		t.Fatalf("restored layout %+v", fresh.splits)
	}
}
