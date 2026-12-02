//go:build !windows

package app

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/term"
)

func terminalCwdFixture(t *testing.T) (*State, *terminal, string, flatte.Effects[State], *[]func()) {
	t.Helper()
	root := restoreRoot(t, map[string]string{"sub/dir/x.go": "package p\n"})
	s := testScannedState(t, root, "")
	p := s.ensureTerminalLeaf()
	queue := term.NewQueue()
	tm := &terminal{id: 0, screen: term.NewScreen(80, 10, queue), in: queue, dir: s.rootAbs()}
	shellDir := filepath.Join(s.rootAbs(), "sub", "dir")
	proc := newFakeProc(queue)
	proc.directory = shellDir
	tm.proc = proc
	tm.screen.Feed([]byte(fmt.Sprintf("\x1b]7;file://host%s\a", filepath.ToSlash(s.rootAbs()))))
	s.terms.list = append(s.terms.list, tm)
	s.terms.cur, s.terms.nextID, s.terms.open = 0, 1, true
	s.panes[p].tabs = append(s.panes[p].tabs, paneTab{terminal: tm})
	s.panes[p].shown = len(s.panes[p].tabs) - 1
	s.showTerminal(tm)
	s.deps.zmxPath = func() string { return "" }
	fx, bodies := queuedEffects(t, s)
	t.Cleanup(s.closeAllTerminals)
	return s, tm, shellDir, fx, bodies
}

func TestTerminalSplitStartsInShellDirectory(t *testing.T) {
	t.Parallel()
	s, tm, shellDir, fx, _ := terminalCwdFixture(t)
	started := ""
	s.deps.startTerm = func(_ []string, dir string, _ []string, _ int, _ int, in *term.Queue) (term.Process, error) {
		started = dir
		proc := newFakeProc(in)
		proc.directory = dir
		return proc, nil
	}

	items := s.terminalTabMenu(slices.Index(s.terms.list, tm))
	split := slices.IndexFunc(items, func(item flatte.MenuItem) bool { return item.Label == "Split" })
	if split < 0 || len(items[split].Items) == 0 {
		t.Fatalf("terminal split menu: %+v", items)
	}
	s.act(items[split].Items[0].ID, fx)
	if started != shellDir {
		t.Fatalf("split started in %q, want the shell directory %q", started, shellDir)
	}
}

func TestTerminalCopyFolderPathUsesShellDirectory(t *testing.T) {
	t.Parallel()
	s, tm, shellDir, _, _ := terminalCwdFixture(t)
	items := s.terminalTabMenu(slices.Index(s.terms.list, tm))
	item := slices.IndexFunc(items, func(item flatte.MenuItem) bool { return item.Label == "Copy Folder Path" })
	if item < 0 {
		t.Fatalf("no Copy Folder Path menu item: %+v", items)
	}
	_, got, ok := strings.Cut(items[item].ID, actSep)
	if !ok || got != shellDir {
		t.Fatalf("Copy Folder Path carries %q, want %q", got, shellDir)
	}
}

func TestTerminalLinkLookupUsesShellDirectory(t *testing.T) {
	t.Parallel()
	s, tm, _, fx, bodies := terminalCwdFixture(t)
	tm.screen.Feed([]byte("x.go:1"))
	s.openLink(tm, flatte.MouseEvent{X: 1, Y: 0}, fx)
	runQueued(bodies)
	if _, ok := s.files["sub/dir/x.go"]; !ok {
		t.Fatalf("link lookup did not open the shell-relative file: notice %q", s.notice)
	}
}

func panesOf(s *State) string {
	var out []string
	for _, p := range s.terminalOnlyPanes() {
		var tabs []string
		for j, tab := range s.panes[p].tabs {
			if tab.terminal == nil {
				continue
			}
			n := fmt.Sprint(slices.Index(s.terms.list, tab.terminal))
			if j == s.panes[p].shown {
				n += "*"
			}
			tabs = append(tabs, n)
		}
		out = append(out, strings.Join(tabs, " "))
	}
	return strings.Join(out, " | ")
}

func termDriver(t *testing.T) (*flatest.Driver[State], *State) {
	t.Helper()
	d := launch(t, restoreRoot(t, map[string]string{"a.txt": "a\n"}))
	d.Resize(160, 50)
	d.Send(cmdJ())
	d.Settle()
	t.Cleanup(d.State().closeAllTerminals)
	return d, d.State()
}

func TestSplitTerminals(t *testing.T) {
	t.Parallel()
	d, s := termDriver(t)
	if panesOf(s) != "0*" || len(s.panes) != 2 {
		t.Fatalf("first terminal pane %q, panes %+v", panesOf(s), s.panes)
	}
	d.Send(cmdChord('\\'))
	d.Settle()
	if got := panesOf(s); got != "0* | 1*" || !s.splits.Down {
		t.Fatalf("⌘\\: %q, tree %+v", got, s.splits)
	}
	d.Send(cmdChord('\\', flatte.ModShift))
	d.Settle()
	if got := panesOf(s); got != "0* | 1* | 2*" {
		t.Fatalf("⇧⌘\\: %q %+v", got, s.splits)
	}
	d.Send(flatte.MenuEvent{ID: mSplitLeft})
	d.Settle()
	d.Send(flatte.MenuEvent{ID: mSplitUp})
	d.Settle()
	if len(s.terminalOnlyPanes()) != 5 || len(s.terms.list) != 5 {
		t.Fatalf("split panes %v, terminals %d", s.terminalOnlyPanes(), len(s.terms.list))
	}
	c0, r0 := s.terms.list[0].screen.Size()
	c1, r1 := s.terms.list[1].screen.Size()
	if c1 >= s.frameW/2 || r1 >= r0 || c0 >= s.frameW/2 {
		t.Errorf("sizes %dx%d and %dx%d", c0, r0, c1, r1)
	}
	s.terms.list[0].feed([]byte("first here"))
	s.terms.list[1].feed([]byte("second here"))
	text := frameText(d.Frame())
	if !strings.Contains(text, "first here") || !strings.Contains(text, "second here") {
		t.Errorf("not both drawn:\n%s", text)
	}
	if strings.Contains(text, "TERMINAL") { // the tabs start each bar, as an editor's do
		t.Error("a terminal pane has a caption")
	}
	for len(s.terms.list) > 1 {
		s.closeTerminal(s.terms.cur, true)
		d.Settle()
	}
	if len(s.terminalOnlyPanes()) != 1 || panesOf(s) != "0*" {
		t.Fatalf("closed down to %q, panes %v", panesOf(s), s.terminalOnlyPanes())
	}
	if c, _ := s.terms.list[0].screen.Size(); c <= c0 {
		t.Errorf("the last terminal stayed %d wide", c)
	}
}

func TestTerminalSplitLimit(t *testing.T) {
	t.Parallel()
	d, s := termDriver(t)
	for range maxTermPanes + 2 {
		d.Send(cmdChord('\\'))
	}
	if n := len(s.terminalOnlyPanes()); n != maxTermPanes || len(s.terms.list) != maxTermPanes {
		t.Fatalf("%d terminal panes, %d terminals", n, len(s.terms.list))
	}
}

func TestTerminalPanesMouseAndNewTerminalHere(t *testing.T) {
	t.Parallel()
	d, s := termDriver(t)
	d.Send(cmdChord('\\'))
	d.Settle()
	p0, p1 := s.terminalPane(s.terms.list[0]), s.terminalPane(s.terms.list[1])
	for i := range 2 {
		for n := range 60 {
			s.terms.list[i].feed([]byte(fmt.Sprintf("t%d line %d\r\n", i, n)))
		}
	}
	d.Settle()
	at := func(p int, button flatte.MouseButton) {
		t.Helper()
		d.Frame()
		id := paneTarget(s, p, idTermBody)
		r, ok := s.rects[id]
		if !ok {
			t.Fatalf("no rect for %s", id)
		}
		d.Send(flatte.MouseEvent{X: r.X + 2, Y: r.Y + 1, Button: button, Action: flatte.MousePress})
		d.Settle()
	}
	at(p0, flatte.MouseWheelUp)
	if s.terms.list[0].back == 0 || s.terms.list[1].back != 0 || s.terms.cur != 1 {
		t.Fatalf("wheel: back %d and %d, current %d", s.terms.list[0].back, s.terms.list[1].back, s.terms.cur)
	}
	at(p0, flatte.MouseLeft)
	d.Send(flatte.MouseEvent{Action: flatte.MouseRelease})
	if s.terms.cur != 0 || s.focused() != PaneTerminal {
		t.Fatalf("press: current %d focus %v", s.terms.cur, s.focused())
	}
	at(p1, flatte.MouseLeft)
	r := s.rects[paneTarget(s, p1, idTermBody)]
	d.Send(flatte.MouseEvent{X: r.X + 8, Y: r.Y + 1, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Send(flatte.MouseEvent{Action: flatte.MouseRelease})
	if s.terms.cur != 1 || s.terms.list[1].sel.Empty() || !s.terms.list[0].sel.Empty() {
		t.Fatalf("drag in second pane: current %d, selected %v %v", s.terms.cur, s.terms.list[0].sel, s.terms.list[1].sel)
	}
	items := ContextMenu(s, tabTarget(s, p0, 0))
	if !slices.ContainsFunc(items, func(it flatte.MenuItem) bool { return it.Label == "New Terminal Here" }) {
		t.Fatalf("terminal tab menu %q", labelsOnly(items))
	}
	item := slices.IndexFunc(items, func(it flatte.MenuItem) bool { return it.Label == "New Terminal Here" })
	d.Send(flatte.MenuEvent{ID: items[item].ID, Target: tabTarget(s, p0, 0)})
	d.Settle()
	if len(s.terms.list) != 3 || s.terminalPane(s.terms.current()) != p0 {
		t.Fatalf("new terminal was not added here: %d, pane %d", len(s.terms.list), s.terminalPane(s.terms.current()))
	}
}

func labelsOnly(items []flatte.MenuItem) (out []string) {
	for _, item := range items {
		out = append(out, item.Label)
	}
	return
}

func TestDraggingTerminalTabIntoEditorPane(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	s := d.State()
	d.Frame()
	s.splits = leafBox(0)
	tm, _ := withTerminal(t, d)
	d.Frame()
	tab, ok := terminalTabRect(s, tm)
	if !ok {
		t.Fatal("no terminal tab")
	}
	_, body, ok := rectEnding(s, idEditorBody)
	if !ok {
		t.Fatal("no editor body")
	}
	dragFrom(d, tab.X+1, tab.Y, body.X+body.W/2, body.Y+body.H/2)
	d.Frame()
	if len(s.panes) != 1 || len(s.splits.refs()) != 1 || len(s.panes[0].tabs) != 2 || s.panes[0].terminal() != tm {
		t.Fatalf("terminal tab did not join the editor pane: panes %+v tree %+v", s.panes, s.splits)
	}
	if s.focused() != PaneTerminal {
		t.Fatalf("terminal has focus %v", s.focused())
	}
}

func TestTerminalTabsRestoreInMixedPanes(t *testing.T) {
	t.Parallel()
	d, s := termDriver(t)
	p := s.terminalPane(s.terms.current())
	s.panes[p].tabs = append(s.panes[p].tabs, paneTab{path: "a.txt"})
	s.panes[p].shown = 0
	s.pane = p
	s.showTerminal(s.panes[p].terminal())
	d.Settle()
	w := s.snapshot()
	if w.Layout == nil || len(w.Panes) != len(s.panes) || w.Panes[p].Tabs[0].Terminal == 0 {
		t.Fatalf("mixed snapshot: %+v", w.Panes)
	}
	dir := withState(t)
	if err := restore.Save(dir, s.rootAbs(), w); err != nil {
		t.Fatal(err)
	}
	d.Close()
	d2 := launch(t, s.root, stateAt(dir))
	d2.Settle()
	restored := d2.State()
	if len(restored.terms.list) != len(s.terms.list) {
		t.Fatalf("restored %d terminals, want %d", len(restored.terms.list), len(s.terms.list))
	}
	mixed := false
	for _, pane := range restored.panes {
		hasFile := false
		hasTerm := false
		for _, tab := range pane.tabs {
			hasFile = hasFile || tab.terminal == nil && tab.path == "a.txt"
			hasTerm = hasTerm || tab.terminal != nil
		}
		mixed = mixed || hasFile && hasTerm
	}
	if !mixed {
		t.Fatalf("mixed pane did not restore: %+v", restored.panes)
	}
}

func TestEditorSplitsFourWays(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
	for id, want := range map[string]struct{ down, first bool }{
		mSplit: {false, false}, mSplitDown: {true, false}, mSplitLeft: {false, true}, mSplitUp: {true, true},
	} {
		d := launch(t, root)
		d.Resize(160, 50)
		openAll(t, d, "a.txt")
		d.Send(flatte.MenuEvent{ID: id})
		d.Settle()
		s := d.State()
		if !s.split() || s.splits.Down != want.down || (s.splits.leaves()[0] == s.pane) != want.first {
			t.Errorf("%s: split %v %+v active %d", id, s.split(), s.splits, s.pane)
		}
	}
	d := launch(t, root)
	d.Resize(160, 50)
	openAll(t, d, "a.txt", "b.txt")
	s := d.State()
	menu := ContextMenu(s, tabPrefix+"0")
	i := slices.IndexFunc(menu, func(m flatte.MenuItem) bool { return m.Label == "Split" })
	if i < 0 || len(menu[i].Items) != 4 {
		t.Fatalf("tab menu %+v", menu)
	}
	d.Send(flatte.MenuEvent{ID: menu[i].Items[2].ID, Target: tabPrefix + "0"})
	d.Settle()
	if !s.split() || !s.splits.Down || s.currentFile().path != "a.txt" {
		t.Fatalf("split %v down %v showing %q", s.split(), s.splits.Down, s.currentFile().path)
	}
	d2 := launch(t, root)
	d2.Resize(160, 50)
	d2.Send(flatte.MenuEvent{ID: mSettings})
	d2.Send(flatte.MenuEvent{ID: mSplitDown})
	d2.Settle()
	if s := d2.State(); !s.split() || s.currentFile().path != settingsTab {
		t.Fatalf("settings: split %v showing %q", s.split(), s.currentFile().path)
	}
}

func TestTabStripScrolls(t *testing.T) {
	t.Parallel()
	files := map[string]string{}
	var names []string
	for i := range 12 {
		n := fmt.Sprintf("some_file_%02d.txt", i)
		files[n], names = "x\n", append(names, n)
	}
	d := launch(t, restoreRoot(t, files))
	d.Resize(130, 40)
	openAll(t, d, names...)
	s := d.State()
	inView := func(i int) bool {
		v, r := s.rects[idTabs+".view"], tabRects(s)[i]
		return r.X >= v.X && r.X+r.W <= v.X+v.W
	}
	d.Settle()
	if !inView(11) || inView(0) || tabRects(s)[3].W < 16 {
		t.Fatalf("last in view %v, first %v, a tab is %d wide", inView(11), inView(0), tabRects(s)[3].W)
	}
	d.Send(flatte.MouseEvent{X: s.rects[idTabs+".view"].X + 2, Y: s.rects[idTabs+".view"].Y, Button: flatte.MouseWheelLeft, Action: flatte.MousePress})
	d.Settle()
	after := s.activePane().tabScroll.off
	for range 60 {
		d.Send(flatte.MouseEvent{X: s.rects[idTabs+".view"].X + 2, Y: s.rects[idTabs+".view"].Y, Button: flatte.MouseWheelUp, Action: flatte.MousePress})
	}
	d.Settle()
	if after <= 0 || s.activePane().tabScroll.off != 0 || !inView(0) || s.currentFile().path != names[11] {
		t.Fatalf("wheel: %d then %d, showing %q", after, s.activePane().tabScroll.off, s.currentFile().path)
	}
	d.Send(flatte.MenuEvent{ID: mPrevTab})
	d.Settle()
	if s.currentFile().path != names[10] || !inView(10) {
		t.Fatalf("showing %q, in view %v", s.currentFile().path, inView(10))
	}
	r := s.rects[idEditorBar]
	d.Send(flatte.MouseEvent{X: r.X - 5, Y: r.Y + 3, Button: flatte.MouseWheelRight, Action: flatte.MousePress})
	if s.activePane().scroll != 0 {
		t.Error("sideways scrolled the code")
	}
}

// Terminals hidden with the button stay hidden across a relaunch, shells
// and tabs kept, and a pane of files and terminals that showed one when
// they were hidden shows it again when they are shown.
func TestHiddenTerminalsSurviveARelaunch(t *testing.T) {
	t.Parallel()
	d, s := termDriver(t)
	p := s.terminalPane(s.terms.current())
	s.panes[p].tabs = append(s.panes[p].tabs, paneTab{path: "a.txt"})
	s.pane = p
	s.showTerminal(s.panes[p].terminal())
	d.Settle()
	shownTerm := slices.Index(s.terms.list, s.panes[p].terminal())
	s.hideTerminal()
	d.Settle()
	w := s.snapshot()
	if w.TermOpen || w.Panes[p].Hidden != shownTerm+1 {
		t.Fatalf("hidden snapshot: open %v, pane %+v", w.TermOpen, w.Panes[p])
	}
	dir := withState(t)
	if err := restore.Save(dir, s.rootAbs(), w); err != nil {
		t.Fatal(err)
	}
	d.Close()
	d2 := launch(t, s.root, stateAt(dir))
	d2.Settle()
	r := d2.State()
	if r.terms.open || len(r.terms.list) != len(s.terms.list) {
		t.Fatalf("relaunched: open %v, %d terminals", r.terms.open, len(r.terms.list))
	}
	mixed := slices.IndexFunc(r.panes, func(pane paneState) bool { return pane.hidden != nil })
	if mixed < 0 || r.panes[mixed].terminal() != nil {
		t.Fatalf("no pane remembers its terminal: %+v", r.panes)
	}
	d2.Send(flatte.MenuEvent{ID: mToggleTerm})
	d2.Settle()
	if !r.terms.open || r.panes[mixed].terminal() == nil || slices.Index(r.terms.list, r.panes[mixed].terminal()) != shownTerm {
		t.Fatalf("shown again: open %v, pane shows %+v", r.terms.open, r.panes[mixed].shownTab())
	}
}
