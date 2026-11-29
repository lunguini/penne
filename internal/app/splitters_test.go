//go:build !windows

package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"
)

func drag(d *flatest.Driver[State], x0, y0, x1, y1 int) {
	d.Send(flatte.MouseEvent{X: x0, Y: y0, Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: 1})
	d.Send(flatte.MouseEvent{X: (x0 + x1) / 2, Y: (y0 + y1) / 2, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Send(flatte.MouseEvent{X: x1, Y: y1, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Send(flatte.MouseEvent{X: x1, Y: y1, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
}

// borderX is the column of the n-th │ on the FILES line.
func borderX(t *testing.T, d *flatest.Driver[State], n int) (x, y int) {
	t.Helper()
	_, y = textAt(t, d, "FILES")
	line := []rune(strings.Split(frameText(d.Frame()), "\n")[y])
	for i, r := range line {
		if r == '│' {
			if n == 0 {
				return i, y
			}
			n--
		}
	}
	t.Fatalf("no border %d on line %q", n, string(line))
	return 0, 0
}

func TestDraggingTheTerminalBorderResizesIt(t *testing.T) {
	t.Parallel()
	d := flatest.StartWith(App(testState(t, copyFixture(t))), flatest.Options{Width: 120, Height: 40})
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	d.Send(cmdJ())
	before := s.rects[idTermBody].H
	x, y := textAt(t, d, "TERMINAL")
	drag(d, x, y, x, y-6) // up: taller
	d.Frame()
	if got := s.rects[idTermBody].H; got != before+6 {
		t.Fatalf("terminal body height %d → %d, want +6", before, got)
	}
	if s.terms.rows != s.rects[idTermBody].H {
		t.Fatalf("terminal size is %d rows, body is %d", s.terms.rows, s.rects[idTermBody].H)
	}
	// Way down: the editor and terminal pane keep their minimum sizes.
	_, y = textAt(t, d, "TERMINAL")
	drag(d, x, y, x, y+100)
	d.Frame()
	if got := s.rects[idTermBody].H; got < minSplitLines-1 {
		t.Fatalf("dragged down to %d rows, want at least %d", got, minSplitLines-1)
	}
	_, y = textAt(t, d, "TERMINAL")
	drag(d, x, y, x, 0)
	if s.editorRows < minEditorRows {
		t.Fatalf("the editor was squeezed to %d rows", s.editorRows)
	}
	// Double-click evens the two boxes.
	_, y = textAt(t, d, "TERMINAL")
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: 2})
	d.Frame()
	if a, b := s.splits.Kids[0].weight(), s.splits.Kids[1].weight(); a != b {
		t.Fatalf("double-click shares %v and %v, want even", a, b)
	}
	s.closeAllTerminals()
}

func TestTerminalHeaderResizesTheBorderAboveItsPane(t *testing.T) {
	t.Parallel()
	d, s := termDriver(t)
	d.Send(flatte.MenuEvent{ID: mSplitDown})
	d.Settle()
	d.Frame()
	p := s.terminalPane(s.terms.current())
	before := s.rects[paneTarget(s, p, idTermBody)].H
	path, _ := s.splits.pathOf(p)
	pane := s.splitRects[splitBoxPrefix+pathString(path)]
	x, y := pane.X+2, pane.Y+1
	header := paneTarget(s, p, idTermHeader)
	beforeWeight := s.splits.Kids[p].weight()
	s.mouse(flatte.MouseEvent{X: x, Y: y, Target: header, Button: flatte.MouseLeft, Action: flatte.MousePress}, flatte.Effects[State]{})
	s.mouse(flatte.MouseEvent{X: x, Y: y - 3, Target: header, Button: flatte.MouseLeft, Action: flatte.MouseMotion}, flatte.Effects[State]{})
	s.mouse(flatte.MouseEvent{X: x, Y: y - 3, Target: header, Button: flatte.MouseLeft, Action: flatte.MouseRelease}, flatte.Effects[State]{})
	d.Frame()
	if got := s.rects[paneTarget(s, p, idTermBody)].H; got <= before || s.splits.Kids[p].weight() <= beforeWeight {
		t.Fatalf("terminal pane %d body height %d, was %d; weight %v, was %v", p, got, before, s.splits.Kids[p].weight(), beforeWeight)
	}
	s.closeAllTerminals()
}

// Kept serial: it uses a real PTY.
func TestTerminalResizeSignalsAfterMovingToEditorEdge(t *testing.T) {
	shell := withShell(t, `trap 'stty size; echo RESIZED' WINCH; read x; echo EXITED`)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
	d := launch(t, root, shell)
	t.Cleanup(d.Close)
	d.Resize(160, 50)
	openAll(t, d, "a.txt", "b.txt")
	s := d.State()
	d.Send(cmdChord('\\'))
	d.Settle()
	d.Send(cmdJ())
	d.Frame()
	tm := s.terms.current()
	beforeCols, _ := tm.screen.Size()
	tab, _ := terminalTabRect(s, tm)
	path, _ := s.splits.pathOfRef(splitRef{Pane: 0})
	editor := s.splitRects[splitBoxPrefix+pathString(path)]
	drag(d, tab.X+1, tab.Y, editor.X+editor.W-1, editor.Y+editor.H/2)
	d.Frame()
	afterCols, _ := tm.screen.Size()
	if afterCols >= beforeCols {
		t.Fatalf("terminal width did not follow the move: %d → %d", beforeCols, afterCols)
	}
	d.Send(key(flatte.KeyEnter))
	settle(t, d)
	if text := tm.screen.Text(); !strings.Contains(text, "RESIZED") {
		t.Fatalf("shell did not receive SIGWINCH after the move:\n%s", text)
	}
	s.closeAllTerminals()
}

func TestHiddenTerminalLeavesKeepEditorBorderRouting(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	d := launch(t, root)
	d.Resize(160, 50)
	openAll(t, d, "a.txt")
	s := d.State()
	d.Send(cmdJ())
	d.Settle()
	s.activatePane(0)
	d.Send(cmdChord('\\'))
	d.Settle()
	s.hideTerminal()
	d.Frame()
	editors := &s.splits.Kids[0]
	beforeLeft, beforeRight := editors.Kids[0].Weight, editors.Kids[1].Weight
	terminalWeight := s.splits.Kids[1].Weight
	left := s.splitRects[splitBoxPrefix+"r.0"]
	pull(d, left.X+left.W, left.Y+left.H/2, left.X+left.W+8, left.Y+left.H/2)
	d.Settle()
	if s.splits.Kids[1].Weight != terminalWeight {
		t.Fatalf("editor border changed the hidden terminal weight: %v → %v", terminalWeight, s.splits.Kids[1].Weight)
	}
	if editors.Kids[0].Weight == beforeLeft || editors.Kids[1].Weight == beforeRight {
		t.Fatalf("editor border did not change its own shares: %+v", editors.Kids)
	}
	s.closeAllTerminals()
}

func TestDraggingSidebarBordersResizesThem(t *testing.T) {
	t.Parallel()
	d := flatest.StartWith(App(testState(t, copyFixture(t))), flatest.Options{Width: 140, Height: 30})
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	tree0, sess0 := s.rects[idTreePane].W, s.rects[idSessionsPane].W
	x, y := borderX(t, d, 0)
	drag(d, x, y+3, x+10, y+3)
	d.Frame()
	if got := s.rects[idTreePane].W; got != tree0+10 {
		t.Fatalf("files width %d → %d, want +10", tree0, got)
	}
	x, y = borderX(t, d, 1)
	drag(d, x, y+3, x-8, y+3) // left: the agents pane grows
	d.Frame()
	if got := s.rects[idSessionsPane].W; got != sess0+8 {
		t.Fatalf("agents width %d → %d, want +8", sess0, got)
	}
	x, y = borderX(t, d, 0)
	drag(d, x, y+3, 0, y+3)
	d.Frame()
	if got := s.rects[idTreePane].W; got != minTreeW {
		t.Fatalf("files width %d, want the minimum %d", got, minTreeW)
	}
	// A drag that starts on a border never selects text or opens files.
	if s.codeDrag.held || s.currentFile().path != "" {
		t.Fatalf("drag leaked: selecting=%v file=%q", s.codeDrag.held, s.currentFile().path)
	}
}

func TestPaneSplitterStartsAtTwoCells(t *testing.T) {
	t.Parallel()
	d := flatest.StartWith(App(testState(t, copyFixture(t))), flatest.Options{Width: 120, Height: 40})
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	before := s.rects[idTreePane].W
	x, y := borderX(t, d, 0)
	drag(d, x, y+3, x+1, y+3)
	d.Frame()
	if got := s.rects[idTreePane].W; got != before {
		t.Fatalf("one-cell motion resized files from %d to %d", before, got)
	}
	drag(d, x, y+3, x+2, y+3)
	d.Frame()
	if got := s.rects[idTreePane].W; got != before+2 {
		t.Fatalf("two-cell motion resized files to %d, want %d", got, before+2)
	}
}

// In a window a splitter is the gap between the panes, with no line of its
// own: the window shows through.
func TestSplittersAreGaps(t *testing.T) {
	t.Parallel()
	for _, n := range []layout.Node{vsplit("v", true), hsplit("h", true)} {
		c, ok := n.(layout.Col)
		if !ok || len(c.Children) != 0 || c.Box.Fill != layout.FillNone || c.Box.Resize == layout.ResizeNone {
			t.Fatalf("splitter %+v", n)
		}
		if w, h := c.W, c.H; w != layout.Points(paneGapPoints) && h != layout.Points(paneGapPoints) {
			t.Errorf("splitter %v×%v, want a %dpt gap", w, h, paneGapPoints)
		}
	}
}
