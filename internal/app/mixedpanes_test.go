package app

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/restore"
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

func TestHidingTerminalsHidesEveryTerminalTab(t *testing.T) {
	t.Parallel()
	d, tm := mixedPane(t) // README.md and a terminal in one pane
	s := d.State()
	tab, _ := terminalTabRect(s, tm)
	d.Send(flatte.MouseEvent{X: tab.X + tab.W/2, Y: tab.Y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Settle()
	d.Send(flatte.MenuEvent{ID: mNewTerm}) // and a terminal-only pane, now active
	d.Settle()
	if len(s.panes) != 2 || !s.activePane().terminalOnly() {
		t.Fatalf("want a terminal-only pane active: %d panes", len(s.panes))
	}
	d.Send(flatte.MenuEvent{ID: mToggleTerm}) // the terminal button
	d.Settle()
	d.Frame()
	// The terminal-only pane is gone, and the mixed pane shows its file
	// with no terminal tab in its strip.
	if s.pane != 0 || s.activePane().terminal() != nil || s.activePane().shownPath() == "" || s.focused() != PaneEditor {
		t.Fatalf("after hiding: pane %d shows %+v, focus %v", s.pane, s.activePane().shownTab(), s.focused())
	}
	if _, ok := terminalTabRect(s, tm); ok {
		t.Fatal("a terminal tab is still drawn in the mixed pane")
	}
	if strings.Contains(frameText(d.Frame()), "›") {
		t.Fatalf("a terminal tab is drawn:\n%s", frameText(d.Frame()))
	}
	// Stepping through tabs passes the hidden terminal.
	shown := s.activePane().shown
	s.stepTab(1, flatte.Effects[State]{})
	if s.activePane().shown != shown || !s.tabHidden(s.activePane().tabs[1-shown]) {
		t.Fatalf("stepping showed tab %d", s.activePane().shown)
	}
	// The button again brings every terminal back, the mixed pane's too.
	d.Send(flatte.MenuEvent{ID: mToggleTerm})
	d.Settle()
	d.Frame()
	if !s.terms.open || len(s.workspaceTree().leaves()) != 2 || s.panes[0].terminal() != tm {
		t.Fatalf("after showing: open %v, %d panes shown, mixed pane shows %+v", s.terms.open, len(s.workspaceTree().leaves()), s.panes[0].shownTab())
	}
	if _, ok := terminalTabRect(s, tm); !ok {
		t.Fatal("the mixed pane's terminal tab did not come back")
	}
}

func TestTabPressesSkipHiddenTerminalIndices(t *testing.T) {
	t.Parallel()
	d, tm := mixedPane(t)
	s := d.State()
	r, ok := terminalTabRect(s, tm)
	if !ok {
		t.Fatal("terminal tab missing")
	}
	clickXY(d, r.X+1, r.Y)
	s.activePane().tabs = append(s.activePane().tabs, paneTab{path: "long.txt"}) // after the terminal, at index 2
	s.showPaneTab(0, 2, flatte.Effects[State]{})
	s.hideTerminal()
	d.Settle()
	d.Frame()
	if tabs := s.activeTabs(); len(tabs) != 3 || tabs[1].terminal != tm || tabs[2].path != "long.txt" || !s.tabHidden(tabs[1]) {
		t.Fatalf("expected a hidden terminal between files: %+v", tabs)
	}
	r, ok = tabRectAt(s, s.pane, 0)
	if !ok {
		t.Fatal("first file tab missing")
	}
	clickXY(d, r.X+1, r.Y)
	r, ok = tabRectAt(s, s.pane, 2)
	if !ok {
		t.Fatal("last file tab missing")
	}
	clickXY(d, r.X+1, r.Y)
	if s.currentFile().path != "long.txt" {
		t.Fatalf("click selected %q", s.currentFile().path)
	}
	d.Send(flatte.MouseEvent{X: r.X + 1, Y: r.Y, Button: flatte.MouseMiddle, Action: flatte.MousePress})
	d.Settle()
	if tabs := s.activeTabs(); len(tabs) != 2 || tabs[1].terminal != tm || s.currentFile().path != "README.md" {
		t.Fatalf("closing last file affected the hidden terminal: %+v, shown %q", tabs, s.currentFile().path)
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

// A layout saved while one terminal sat in two tabs restores it once: the
// first tab that names it keeps it, later ones are dropped.
func TestRestoredTerminalIsPlacedOnce(t *testing.T) {
	t.Parallel()
	tm := &terminal{}
	placed := map[*terminal]bool{}
	first := tabsIn([]restore.Tab{{Terminal: 1}}, []*terminal{tm}, placed)
	second := tabsIn([]restore.Tab{{Terminal: 1}, {Path: "a.go"}}, []*terminal{tm}, placed)
	if len(first) != 1 || first[0].terminal != tm {
		t.Fatalf("first pane %+v", first)
	}
	if len(second) != 1 || second[0].path != "a.go" {
		t.Fatalf("second pane kept the terminal again: %+v", second)
	}
}

// TestCloseTabClosesTheShownTerminalWhateverHasFocus: ⌘W closes what the
// active pane shows, not the file tab behind its terminal.
func TestCloseTabClosesTheShownTerminalWhateverHasFocus(t *testing.T) {
	t.Parallel()
	d, tm := mixedPane(t) // README.md and a terminal in one pane
	s := d.State()
	tab, _ := terminalTabRect(s, tm)
	d.Send(flatte.MouseEvent{X: tab.X + tab.W/2, Y: tab.Y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Settle()
	if s.activePane().terminal() != tm {
		t.Fatal("the terminal tab did not show")
	}
	s.focus.Select(int(PaneTree)) // the user went to Files
	d.Send(flatte.MenuEvent{ID: mCloseTab})
	d.Settle()
	if s.tabIndex("README.md") < 0 {
		t.Fatal("⌘W closed README.md, hidden behind the terminal")
	}
	if slices.Contains(s.terms.list, tm) {
		t.Fatal("⌘W left the shown terminal open")
	}
}

// TestClosingTheLastFileBesideHiddenTerminalsShowsNoTerminal: with the
// terminals hidden, closing a mixed pane's last file leaves its terminal
// hidden (it comes back with the terminals) instead of focusing it unseen.
func TestClosingTheLastFileBesideHiddenTerminalsShowsNoTerminal(t *testing.T) {
	t.Parallel()
	d, tm := mixedPane(t) // README.md and a terminal in one pane
	s := d.State()
	s.hideTerminal()
	d.Settle()
	if s.terms.open || s.activePane().shownPath() != "README.md" {
		t.Fatalf("hiding: open %v, shows %+v", s.terms.open, s.activePane().shownTab())
	}
	d.Send(flatte.MenuEvent{ID: mCloseTab})
	d.Settle()
	d.Frame()
	if s.focused() == PaneTerminal || s.tabHidden(s.activePane().shownTab()) {
		t.Fatalf("closing the file showed the hidden terminal: focus %v, shown %+v", s.focused(), s.activePane().shownTab())
	}
	d.Send(flatte.MenuEvent{ID: mToggleTerm}) // the terminals again
	d.Settle()
	if s.panes[s.terminalPane(tm)].terminal() != tm {
		t.Fatal("the terminal did not come back")
	}
}

// TestActivateNthSkipsHiddenTerminalPanes: ⌘1…⌘4 count the panes drawn.
func TestActivateNthSkipsHiddenTerminalPanes(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mSplit})
	d.Settle()
	withTerminal(t, d) // a terminal-only pane
	d.Send(flatte.MenuEvent{ID: mToggleTerm})
	d.Settle()
	if s.terms.open || len(s.workspaceTree().leaves()) != 2 {
		t.Fatalf("want two file panes drawn: open %v, %d drawn", s.terms.open, len(s.workspaceTree().leaves()))
	}
	for n := range 4 {
		s.activateNth(n)
		if s.activePane().terminalOnly() || s.focused() == PaneTerminal {
			t.Fatalf("⌘%d made the hidden terminal pane active (focus %v)", n+1, s.focused())
		}
	}
}
