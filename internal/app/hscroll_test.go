package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"
)

func openText(t *testing.T, text string, options ...testOption) *flatest.Driver[State] {
	t.Helper()
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "w.txt"), []byte(text), 0o644)
	d := openWorkspace(t, root, 120, options...)
	selectPath(t, d, "w.txt")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	return d
}

func swipe(s *State, target string, cols float64) flatte.MouseEvent {
	m := trackpad(s, target, cols)
	m.Button = flatte.MouseWheelRight
	if cols < 0 {
		m.Button = flatte.MouseWheelLeft
	}
	return m
}

const wide = "start" + "0123456789012345678901234567890123456789" + "0123456789012345678901234567890123456789" + "0123456789012345678901234567890123456789" + "0123456789012345678901234567890123456789" + "the-end"

func TestEditorScrollsSideways(t *testing.T) {
	t.Parallel()
	d := openText(t, wide+"\nshort\n")
	s := d.State()
	f := s.currentFile()
	if strings.Contains(frameText(d.Frame()), "the-end") {
		t.Fatal("the line fits")
	}
	d.Send(swipe(s, idEditorBody, 2.5))
	d.Send(swipe(s, idEditorBody, 2.5))
	if f.left != 5 {
		t.Fatalf("after 5 columns: %d", f.left)
	}
	text := frameText(d.Frame())
	if strings.Contains(text, "start0") || !strings.Contains(text, "   1   0123") {
		t.Fatalf("line numbers stay, the text moves:\n%s", text)
	}
	d.Send(swipe(s, idEditorBody, 1e4))
	if want := len(wide) + 1 - s.textCols(); f.left != want || !strings.Contains(frameText(d.Frame()), "the-end") {
		t.Fatalf("at the end: %d, want %d", f.left, want)
	}
	// A press lands on the character drawn there.
	g := gutterWidth(f.doc.Lines())
	d.Send(click(s.editorBody.X+g+3, s.editorBody.Y))
	if got := f.doc.Cursor().Col; got != f.left+3 {
		t.Errorf("press: column %d, want %d", got, f.left+3)
	}
	if x, _, ok := s.caretCell(); !ok || x != g+3 {
		t.Errorf("caret at %d %v", x, ok)
	}
	// Shorter lines in view keep the place, and it can come back.
	d.Send(swipe(s, idEditorBody, -1e4))
	if f.left != 0 {
		t.Errorf("back: %d", f.left)
	}
	d.Send(flatte.MouseEvent{X: s.editorBody.X + 9, Y: s.editorBody.Y, Button: flatte.MouseWheelDown, Mod: flatte.ModShift, Action: flatte.MousePress})
	if f.left != wheelCols || f.scroll != 0 {
		t.Errorf("shift and the wheel: %d, scroll %d", f.left, f.scroll)
	}
}

func TestEditorFollowsTheCaretSideways(t *testing.T) {
	t.Parallel()
	d := openText(t, wide+"\nshort\n")
	s := d.State()
	f := s.currentFile()
	d.Send(key(flatte.KeyEnd))
	if x, _, ok := s.caretCell(); !ok || x >= s.editorBody.W || f.left == 0 {
		t.Fatalf("End: caret %d %v, left %d", x, ok, f.left)
	}
	d.Send(key(flatte.KeyDown))
	if _, _, ok := s.caretCell(); !ok {
		t.Error("the caret on a shorter line is out of view")
	}
	d.Send(key(flatte.KeyHome))
	if f.left != 0 {
		t.Errorf("Home: left %d", f.left)
	}
	// A drag past the edge scrolls.
	d.Send(click(s.editorBody.X+12, s.editorBody.Y))
	d.Send(flatte.MouseEvent{X: s.editorBody.X + s.editorBody.W, Y: s.editorBody.Y, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	if f.left != 1 {
		t.Errorf("drag past the edge: left %d", f.left)
	}
}

func TestSidewaysBar(t *testing.T) {
	t.Parallel()
	d := openText(t, wide+"\n")
	s := d.State()
	thumbs := func() int { return len(s.barX().(layout.Row).Children) }
	if thumbs() != 2 { // the thumb, and the room after it
		t.Fatalf("bar %d", thumbs())
	}
	s.rects[idEditorBarX] = layout.Rect{X: 0, W: 100, H: 1}
	s.scrollToBarX(flatte.MouseEvent{X: 100})
	if want := len(wide) + 1 - s.textCols(); s.activePane().left != want {
		t.Errorf("dragged to the end: %d, want %d", s.activePane().left, want)
	}
	s.scrollToBarX(flatte.MouseEvent{X: 0})
	if s.activePane().left != 0 {
		t.Errorf("dragged back: %d", s.activePane().left)
	}
	if d := openText(t, "short\n"); len(d.State().barX().(layout.Row).Children) != 0 {
		t.Error("a bar with nothing cut off")
	}
}

func TestDiffScrollsSideways(t *testing.T) {
	t.Parallel()
	for _, width := range []int{100, 220} { // unified, side by side
		root := gitWorkspace(t, map[string]string{"a.txt": "old\n"}, map[string]string{"a.txt": wide + wide + "\n"})
		d := openWorkspace(t, root, width)
		dv := openForDiff(t, d, "a.txt")
		s := d.State()
		d.Send(swipe(s, idEditorBody, 5))
		if text := frameText(d.Frame()); dv.left != 5 || strings.Contains(text, "start0") {
			t.Fatalf("width %d: left %d\n%s", width, dv.left, text)
		}
		d.Send(swipe(s, idEditorBody, 1e4))
		if text := frameText(d.Frame()); !strings.Contains(text, "the-end") {
			t.Errorf("width %d: the end is out of reach at %d\n%s", width, dv.left, text)
		}
	}
}

func TestInactivePaneScrollsSideways(t *testing.T) {
	t.Parallel()
	d := openText(t, wide+"\n")
	s := d.State()
	s.splitEditor(dropRight)
	d.Frame()
	d.Settle()
	other := 1 - s.pane
	m, r := swipe(s, paneID(other)+idEditorBody, 6), s.paneBodies[other]
	m.X, m.Y, m.PreciseX, m.PreciseY, m.TargetRect = r.X+9, r.Y+1, float64(r.X)+9, float64(r.Y)+1, r
	d.Send(m)
	if s.panes[other].left != 6 || s.activePane().left != 0 {
		t.Fatalf("other %d, active %d", s.panes[other].left, s.activePane().left)
	}
	s.activatePane(other)
	if s.activePane().left != 6 {
		t.Errorf("made active: %d", s.activePane().left)
	}
}

func TestShiftCells(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		in   string
		n    int
		want string
	}{{"abc", 0, "abc"}, {"abc", 2, "c"}, {"abc", 3, ""}, {"abc", 9, ""}, {"a世b", 1, "世b"}, {"a世b", 2, " b"}, {"\x1b[31mabc\x1b[0m", 1, "bc"}} {
		if got := ansi.Strip(shiftCells(c.in, c.n)); got != c.want {
			t.Errorf("%q by %d: %q, want %q", c.in, c.n, got, c.want)
		}
	}
}
