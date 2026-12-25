package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/term"
)

// linkDriver has a.txt in the editor, with the keyboard, over a terminal
// whose output, scrolled, names sub/b.txt:2.
func linkDriver(t *testing.T, window bool) *flatest.Driver[State] {
	t.Helper()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n", "sub/b.txt": "one\ntwo\n"})
	d := flatest.StartWith(App(testState(t, root)), flatest.Options{Width: 160, Height: 50, Graphical: window})
	t.Cleanup(d.Close)
	d.Settle()
	openAll(t, d, "a.txt")
	s := d.State()
	tm := &terminal{id: 1, screen: term.NewScreen(80, 10, term.NewQueue()), dir: root}
	p := s.ensureTerminalLeaf()
	s.terms.list, s.terms.open = append(s.terms.list, tm), true
	s.panes[p].tabs = append(s.panes[p].tabs, paneTab{terminal: tm})
	s.panes[p].shown = len(s.panes[p].tabs) - 1
	s.showTerminal(tm)
	d.Settle()
	for i := range 60 {
		tm.feed([]byte(fmt.Sprintf("line %d\r\n", i)))
	}
	tm.feed([]byte("sub/b.txt:2: wrong\r\n"))
	s.focusEditor()
	d.Settle()
	if s.panes[s.pane].terminal() != nil {
		t.Fatal("the terminal's pane is the active one")
	}
	return d
}

func linkOpened(t *testing.T, d *flatest.Driver[State], how string) {
	t.Helper()
	d.Settle()
	if f := d.State().currentFile(); f.path != "sub/b.txt" || !f.ready() || f.doc.Cursor().Line != 1 {
		t.Fatalf("%s: %q shows (%q)", how, f.path, d.State().notice)
	}
}

// A press on a link opens it though another pane had the keyboard; a
// terminal, which sends no ⌘ with a press, has ⌃ and ⌥ for it.
func TestALinkOpensFromATerminalNotFocused(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		window bool
		mod    flatte.Mod
	}{{true, flatte.ModSuper}, {false, flatte.ModSuper}, {false, flatte.ModCtrl}, {false, flatte.ModAlt}} {
		d := linkDriver(t, tc.window)
		x, y := textAt(t, d, "b.txt:2: wrong")
		d.Send(flatte.MouseEvent{X: x + 1, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: 1, Mod: tc.mod})
		linkOpened(t, d, fmt.Sprintf("window %v, %v", tc.window, tc.mod))
	}
}

func TestATerminalsMenuOpensTheLinkUnderIt(t *testing.T) {
	t.Parallel()
	d := linkDriver(t, false)
	s := d.State()
	press := func(text string) flatte.MouseEvent {
		x, y := textAt(t, d, text)
		return flatte.MouseEvent{X: x + 1, Y: y, Button: flatte.MouseRight, Action: flatte.MousePress, Target: paneTarget(s, s.terminalPane(s.terms.current()), idTermBody)}
	}
	if items := ContextMenuAt(s, press("line 59").Target, press("line 59")); strings.HasPrefix(items[0].Label, "Open") {
		t.Fatalf("a link where there is none: %q", labelsOnly(items))
	}
	at := press("b.txt:2: wrong")
	items := ContextMenuAt(s, at.Target, at)
	if items[0].Label != "Open sub/b.txt:2" {
		t.Fatalf("menu %q", labelsOnly(items))
	}
	s.terms.current().feed([]byte("more\r\nmore\r\n")) // the output goes on under the menu
	d.Send(flatte.MenuEvent{ID: items[0].ID, Target: at.Target})
	linkOpened(t, d, "the menu")
}
