//go:build !windows

package app

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/term"
)

// noShells makes terminals start without a process.
func noShells(t *testing.T) {
	t.Helper()
	old := startTerm
	startTerm = func([]string, string, []string, int, int, *term.Queue) (*term.Proc, error) {
		return nil, errors.New("not in tests")
	}
	t.Cleanup(func() { startTerm = old })
}

func panesOf(s *State) string {
	var out []string
	for _, p := range s.splits.leavesOf(true) {
		var tabs []string
		for _, i := range s.terms.in(p) {
			n := strconv.Itoa(i)
			if s.terms.list[i] == s.terms.shownIn(p) {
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
	noShells(t)
	withState(t)
	d := launch(t, restoreRoot(t, map[string]string{"a.txt": "a\n"}))
	d.Resize(160, 50)
	d.Send(cmdJ())
	d.Settle()
	t.Cleanup(d.State().closeAllTerminals)
	return d, d.State()
}

// ⌘\ and ⇧⌘\ in a terminal split it; the menus offer the other sides; each
// pane draws its own terminal at its own size.
func TestSplitTerminals(t *testing.T) {
	d, s := termDriver(t)
	d.Send(cmdChord('\\'))
	d.Settle()
	if got := panesOf(s); got != "0* | 1*" || s.splits.at([]int{1}) == nil || s.splits.at([]int{1}).Down || s.split() {
		t.Fatalf("⌘\\: %q, tree %+v, editor split %v", got, s.splits, s.split())
	}
	d.Send(cmdChord('\\', flatte.ModShift))
	d.Settle()
	if got := panesOf(s); got != "0* | 1* | 2*" || !s.splits.at([]int{1, 1}).Down {
		t.Fatalf("⇧⌘\\: %q %+v", got, s.splits)
	}
	d.Send(flatte.MenuEvent{ID: mSplitLeft})
	d.Settle()
	if got := panesOf(s); got != "0* | 1* | 3* | 2*" {
		t.Fatalf("Split Left: %q", got)
	}
	d.Send(flatte.MenuEvent{ID: mSplitUp})
	d.Settle()
	if got := panesOf(s); got != "0* | 1* | 4* | 3* | 2*" {
		t.Fatalf("Split Up: %q", got)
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
	if n := strings.Count(text, "TERMINAL"); n != 1 {
		t.Errorf("%d captions", n)
	}
	// Closing a pane's last terminal closes the pane.
	for len(s.terms.list) > 1 {
		s.closeTerminal(s.terms.cur, true)
		d.Settle()
	}
	if len(s.splits.leavesOf(true)) != 1 || panesOf(s) != "0*" {
		t.Fatalf("closed down to %q, panes %v", panesOf(s), s.splits.leavesOf(true))
	}
	if c, _ := s.terms.list[0].screen.Size(); c <= c0 {
		t.Errorf("the last terminal stayed %d wide", c)
	}
}

// At most maxTermPanes.
func TestTerminalSplitLimit(t *testing.T) {
	d, s := termDriver(t)
	for range maxTermPanes + 2 {
		d.Send(cmdChord('\\'))
	}
	if n := len(s.splits.leavesOf(true)); n != maxTermPanes || len(s.terms.list) != maxTermPanes {
		t.Fatalf("%d panes, %d terminals", n, len(s.terms.list))
	}
}

// A press in another pane makes it active; the wheel scrolls the one under
// the pointer; + and the tab menu act in their own pane.
func TestTerminalPanesMouse(t *testing.T) {
	d, s := termDriver(t)
	d.Send(cmdChord('\\'))
	d.Settle()
	for i := range 2 {
		for n := range 60 {
			s.terms.list[i].feed([]byte(fmt.Sprintf("t%d line %d\r\n", i, n)))
		}
	}
	d.Settle()
	at := func(id string, button flatte.MouseButton) {
		t.Helper()
		d.Frame()
		r, ok := s.rects[id]
		if !ok {
			t.Fatalf("no rect for %s", id)
		}
		d.Send(flatte.MouseEvent{X: r.X + 2, Y: r.Y + 1, Button: button, Action: flatte.MousePress})
		d.Settle()
	}
	at(tid(0, idTermBody), flatte.MouseWheelUp)
	if s.terms.list[0].back == 0 || s.terms.list[1].back != 0 || s.terms.cur != 1 {
		t.Fatalf("wheel: back %d and %d, current %d", s.terms.list[0].back, s.terms.list[1].back, s.terms.cur)
	}
	at(tid(0, idTermBody), flatte.MouseLeft)
	d.Send(flatte.MouseEvent{Action: flatte.MouseRelease})
	if s.terms.cur != 0 || s.focused() != PaneTerminal {
		t.Fatalf("press: current %d focus %v", s.terms.cur, s.focused())
	}
	at(tid(1, idTermBody), flatte.MouseLeft)
	r := s.rects[tid(1, idTermBody)]
	d.Send(flatte.MouseEvent{X: r.X + 8, Y: r.Y + 1, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Send(flatte.MouseEvent{Action: flatte.MouseRelease})
	if s.terms.cur != 1 || s.terms.list[1].sel.Empty() || !s.terms.list[0].sel.Empty() {
		t.Fatalf("a drag in the second pane: current %d, selected %v %v", s.terms.cur, s.terms.list[0].sel, s.terms.list[1].sel)
	}
	_, y := textAt(t, d, "TERMINAL")
	line := strings.Split(frameText(d.Frame()), "\n")[y]
	d.Send(flatte.MouseEvent{X: len([]rune(line[:strings.Index(line, "+")])), Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Settle()
	if got := panesOf(s); got != "0 2* | 1*" {
		t.Fatalf("+ in the first pane: %q", got)
	}
	labels := func(items []flatte.MenuItem) (out []string) {
		for _, it := range items {
			out = append(out, it.Label)
		}
		return
	}
	if got := labels(ContextMenu(s, termTabPrefix+"2")); !slices.Contains(got, "Split") || !slices.Contains(got, "Move to New Split") {
		t.Fatalf("tab menu %q", got)
	}
	if got := labels(ContextMenu(s, termTabPrefix+"1")); slices.Contains(got, "Move to New Split") {
		t.Fatalf("a lone tab offers to move: %q", got)
	}
	d.Send(flatte.MenuEvent{ID: sideItems(actTermMove, strconv.Itoa(s.terms.list[0].id), false)[2].ID, Target: termTabPrefix + "0"})
	d.Settle()
	if got := panesOf(s); got != "2* | 0* | 1*" {
		t.Fatalf("moved down: %q", got)
	}
}

// A terminal's tab dragged to another pane moves there; to an edge, into a
// new pane.
func TestDraggingATerminalTab(t *testing.T) {
	d, s := termDriver(t)
	d.Send(cmdKey('t'))
	d.Settle()
	tab := s.rects[termTabPrefix+"0"]
	area := s.splitRects[splitBoxPrefix+"r.1"]
	dragFrom(d, tab.X+1, tab.Y, area.X+area.W-2, area.Y+area.H/2)
	if got := panesOf(s); got != "1* | 0*" {
		t.Fatalf("to the right edge: %q", got)
	}
	tab = s.rects[termTabPrefix+"0"]
	left := s.splitRects[splitBoxPrefix+"r.1.0"]
	dragFrom(d, tab.X+1, tab.Y, left.X+left.W/2, left.Y+left.H/2)
	if got := panesOf(s); got != "0* 1" || len(s.splits.leavesOf(true)) != 1 {
		t.Fatalf("back into the left pane: %q", got)
	}
	// A click alone moves nothing.
	tab = s.rects[termTabPrefix+"1"]
	dragFrom(d, tab.X+1, tab.Y, tab.X+1, tab.Y)
	if got := panesOf(s); got != "0 1*" {
		t.Fatalf("a click: %q", got)
	}
}

// The border between terminal panes drags.
func TestTerminalSplitBorder(t *testing.T) {
	d, s := termDriver(t)
	d.Send(cmdChord('\\'))
	d.Settle()
	before := s.splitRects[splitBoxPrefix+"r.1.0"]
	dragFrom(d, before.X+before.W, before.Y+2, before.X+before.W-10, before.Y+2)
	after := s.splitRects[splitBoxPrefix+"r.1.0"]
	if after.W != before.W-10 {
		t.Fatalf("width %d, was %d", after.W, before.W)
	}
}

// Splits come back with the terminals; a broken layout is one pane.
func TestTerminalSplitsAreRestored(t *testing.T) {
	d, s := termDriver(t)
	d.Send(cmdChord('\\'))
	d.Send(cmdKey('t'))
	d.Settle()
	w := s.snapshot()
	if len(w.TermShown) != 2 || w.Terms[2].Pane != 1 || w.Layout == nil || w.Splits != nil || w.TermSplits != nil {
		t.Fatalf("snapshot %+v %+v", w.Terms, w.TermShown)
	}
	for _, broken := range []bool{false, true} {
		dir := withState(t)
		root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
		v := w
		v.Terms = slices.Clone(w.Terms)
		want := "0* | 1 2*"
		if broken {
			v.Terms[0].Pane = 7
			want = "0 1 2*"
		}
		restore.Save(dir, root, v)
		d2 := launch(t, root)
		if got := panesOf(d2.State()); got != want {
			t.Errorf("broken %v: %q, want %q", broken, got, want)
		}
		d2.State().closeAllTerminals()
	}
}

// The editor splits to all four sides, pages too; a tab's menu splits with
// that tab.
func TestEditorSplitsFourWays(t *testing.T) {
	withState(t)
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
	d.Send(flatte.MenuEvent{ID: menu[i].Items[2].ID, Target: tabPrefix + "0"}) // Down
	d.Settle()
	if !s.split() || !s.splits.Down || s.currentFile().path != "a.txt" {
		t.Fatalf("split %v down %v showing %q", s.split(), s.splits.Down, s.currentFile().path)
	}
	// A page splits too.
	d2 := launch(t, root)
	d2.Resize(160, 50)
	d2.Send(flatte.MenuEvent{ID: mSettings})
	d2.Send(flatte.MenuEvent{ID: mSplitDown})
	d2.Settle()
	if s := d2.State(); !s.split() || s.currentFile().path != settingsTab {
		t.Fatalf("settings: split %v showing %q", s.split(), s.currentFile().path)
	}
}

// Many tabs keep a readable width and scroll: the shown one is brought into
// view, the wheel moves the strip either way.
func TestTabStripScrolls(t *testing.T) {
	withState(t)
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
		v, r := s.rects[idTabs+".view"], s.tabRects[i]
		return r.X >= v.X && r.X+r.W <= v.X+v.W
	}
	d.Settle()
	if !inView(11) || inView(0) || s.tabRects[3].W < 16 {
		t.Fatalf("last in view %v, first %v, a tab is %d wide", inView(11), inView(0), s.tabRects[3].W)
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
	// Scrolled away on purpose stays; showing another tab reveals it.
	d.Send(flatte.MenuEvent{ID: mPrevTab})
	d.Settle()
	if s.currentFile().path != names[10] || !inView(10) {
		t.Fatalf("showing %q, in view %v", s.currentFile().path, inView(10))
	}
	// Sideways scrolling elsewhere does nothing.
	r := s.rects[idEditorBar]
	d.Send(flatte.MouseEvent{X: r.X - 5, Y: r.Y + 3, Button: flatte.MouseWheelRight, Action: flatte.MousePress})
	if s.activePane().scroll != 0 {
		t.Error("sideways scrolled the code")
	}
}
