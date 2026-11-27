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
	withShell(t, `read x`)
	d := flatest.StartWith(App(New(fixture)), flatest.Options{Width: 120, Height: 40})
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	d.Send(cmdJ())
	before := s.rects[idTermPanel].H
	x, y := textAt(t, d, "TERMINAL")
	drag(d, x, y, x, y-6) // up: taller
	d.Frame()
	if got := s.rects[idTermPanel].H; got != before+6 {
		t.Fatalf("panel height %d → %d, want +6", before, got)
	}
	if s.terms.rows != s.rects[idTermPanel].H-1 {
		t.Fatalf("the shell's size (%d rows) did not follow the panel (%d)", s.terms.rows, s.rects[idTermPanel].H-1)
	}
	// Way down: no smaller than the minimum; way up: the editor keeps its rows.
	_, y = textAt(t, d, "TERMINAL")
	drag(d, x, y, x, y+100)
	d.Frame()
	if got := s.rects[idTermPanel].H - 1; got != minTermRows {
		t.Fatalf("dragged down to %d rows, want the minimum %d", got, minTermRows)
	}
	_, y = textAt(t, d, "TERMINAL")
	drag(d, x, y, x, 0)
	if s.editorRows < minEditorRows {
		t.Fatalf("the editor was squeezed to %d rows", s.editorRows)
	}
	// Double-click puts it back.
	_, y = textAt(t, d, "TERMINAL")
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: 2})
	d.Frame()
	if got := s.rects[idTermPanel].H; got != before {
		t.Fatalf("double-click: height %d, want the default %d", got, before)
	}
	s.closeAllTerminals()
}

func TestDraggingSidebarBordersResizesThem(t *testing.T) {
	d := flatest.StartWith(App(New(fixture)), flatest.Options{Width: 140, Height: 30})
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
	if s.codeDrag.held || s.file.path != "" {
		t.Fatalf("drag leaked: selecting=%v file=%q", s.codeDrag.held, s.file.path)
	}
}

func TestPaneSplitterStartsAtTwoCells(t *testing.T) {
	d := flatest.StartWith(App(New(fixture)), flatest.Options{Width: 120, Height: 40})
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
