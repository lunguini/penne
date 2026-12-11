package app

import (
	"bytes"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
)

// approx reports a and b equal but for float rounding over many steps.
func approx(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

// viewTop is how far the view's top is below the file's start, in lines
// of real height: the rows above its top row and how far into it.
func viewTop(v paneView) float64 {
	top := v.top()
	r := vrow{line: v.nextLine(0)}
	h := 0.0
	for r.before(top) {
		h += v.rowSpan(r, true)
		next, moved := v.step(r, 1)
		if moved == 0 {
			break
		}
		r = next
	}
	return h + v.pane.frac
}

// endTop is viewTop at the file's end: every row's height but the view's.
func endTop(v paneView) float64 {
	r := vrow{line: v.nextLine(0)}
	h := 0.0
	for {
		h += v.rowSpan(r, true)
		next, moved := v.step(r, 1)
		if moved == 0 {
			break
		}
		r = next
	}
	return max(h-v.viewLines(), 0)
}

// tallDoc is a Markdown file with a heading, a picture taller than the
// view (tallView), a code block, a table and prose around them.
func tallDoc(t *testing.T) map[string]string {
	t.Helper()
	var pic bytes.Buffer
	if err := pngEncode(&pic, 160, 800); err != nil { // as tall as a picture shows (360pt)
		t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString("# Title\n\nintro " + strings.Repeat("and more words ", 30) + "\n\n![tall](tall.png)\n\n")
	for i := range 20 {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	b.WriteString("\n## Code\n\n```go\nx := 1\n```\n\n| a | b |\n| --- | --- |\n| 1 | 2 |\n| 3 | 4 |\n\n")
	for i := range 20 {
		fmt.Fprintf(&b, "after %d\n", i)
	}
	return map[string]string{"a.md": b.String(), "tall.png": pic.String()}
}

// tallState opens files' path live as a window shows it, in a cell
// driver: 16pt lines over a body of 8pt columns, about 15 rows tall,
// pictures loaded. Drive it with Handle: the cell driver's own layout
// would turn it back into a terminal.
func tallState(t *testing.T, files map[string]string, path string, wrap bool) *State {
	t.Helper()
	d := openMarkdown(t, files, path)
	d.Resize(120, 20)
	d.Settle()
	s := d.State()
	if wrap {
		s.settings.cfg.Editor.SoftWrap = true
		s.wrapChanged()
	}
	s.line = 16
	body := s.editorBody
	if s.pointRects == nil {
		s.pointRects = map[string]layout.PointRect{}
	}
	s.pointRects[idEditorBody] = layout.PointRect{W: float64(body.W) * 8, H: float64(body.H) * 16}
	s.syncMarkdown(flatte.Effects[State]{}, true)
	if !s.paneView(s.pane).tall() {
		t.Fatal("not a tall view")
	}
	return s
}

func handle(s *State, ev flatte.Event) { Handle(s, ev, flatte.Effects[State]{}) }

// eachWrap runs f on a tall view of tallDoc with soft wrap off, then on.
func eachWrap(t *testing.T, f func(t *testing.T, s *State, wrap bool)) {
	t.Parallel()
	for _, wrap := range []bool{false, true} {
		t.Run(fmt.Sprintf("wrap=%v", wrap), func(t *testing.T) {
			t.Parallel()
			f(t, tallState(t, tallDoc(t), "a.md", wrap), wrap)
		})
	}
}

// The wheel and trackpad move a tall view by exactly the distance asked,
// through a picture taller than the view (stopping part way into it),
// headings, fences and a table, down to the file's end and back to its
// start, with no jump at an element and no bounce at either end.
func TestTallWheelMovesByRealHeight(t *testing.T) {
	eachWrap(t, func(t *testing.T, s *State, wrap bool) {
		v := s.paneView(s.pane)
		if room := v.pictureRoom(4); room <= v.viewLines() {
			t.Fatalf("picture %v lines, want taller than the view's %v", room, v.viewLines())
		}
		end := endTop(v)
		const step = 0.37
		prev, inPicture := viewTop(v), false
		for i := 0; prev < end-1e-9; i++ {
			if i > 2000 {
				t.Fatalf("stuck at %v of %v", prev, end)
			}
			handle(s, trackpad(s, idEditorBody, step))
			at := viewTop(v)
			if want := min(prev+step, end); !approx(at, want) {
				t.Fatalf("step %d: view at %v, want %v (top %+v frac %v)", i, at, want, v.top(), v.pane.frac)
			}
			if v.top().line == 4 && v.pane.frac > 2 {
				inPicture = true
			}
			prev = at
		}
		if !inPicture {
			t.Error("never stopped part way into the picture")
		}
		handle(s, trackpad(s, idEditorBody, 5)) // no bounce past the end
		if at := viewTop(v); !approx(at, end) {
			t.Errorf("past the end: view at %v, want %v", at, end)
		}
		for i := 0; prev > 1e-9; i++ {
			if i > 2000 {
				t.Fatalf("stuck going up at %v", prev)
			}
			handle(s, trackpad(s, idEditorBody, -step))
			at := viewTop(v)
			if want := max(prev-step, 0); !approx(at, want) {
				t.Fatalf("up step %d: view at %v, want %v", i, at, want)
			}
			prev = at
		}
		// A mouse wheel's notch moves wheelLines lines, through the picture too.
		handle(s, flatte.MouseEvent{X: s.editorBody.X + 5, Y: s.editorBody.Y + 1, Button: flatte.MouseWheelDown, Action: flatte.MousePress, Target: idEditorBody, TargetRect: s.editorBody})
		if at := viewTop(v); !approx(at, wheelLines) {
			t.Errorf("a notch moved the view to %v, want %v", at, float64(wheelLines))
		}
	})
}

// Page Down and Up move a tall view by its height less a line, and the
// caret with it, through the picture to the file's end and back; the
// caret's row is in view after each page.
func TestTallPagesByViewHeight(t *testing.T) {
	eachWrap(t, func(t *testing.T, s *State, wrap bool) {
		v := s.paneView(s.pane)
		page, end := v.viewLines()-1, endTop(v)
		for i := 0; ; i++ {
			if i > 40 {
				t.Fatal("Page Down never reached the end")
			}
			before := viewTop(v)
			handle(s, key(flatte.KeyPageDown))
			at := viewTop(v)
			if !v.caretShown() {
				t.Fatalf("page %d: caret %+v out of view (top %+v frac %v)", i, s.currentFile().doc.Cursor(), v.top(), v.pane.frac)
			}
			if at < before+min(page, end-before)-1e-6 {
				t.Fatalf("page %d moved the view %v → %v, want at least a page (%v)", i, before, at, page)
			}
			if approx(at, end) && s.currentFile().doc.Cursor().Line == s.currentFile().doc.Lines()-1 {
				break
			}
		}
		for i := 0; ; i++ {
			if i > 40 {
				t.Fatal("Page Up never reached the start")
			}
			before := viewTop(v)
			handle(s, key(flatte.KeyPageUp))
			at := viewTop(v)
			if !v.caretShown() {
				t.Fatalf("page up %d: caret %+v out of view", i, s.currentFile().doc.Cursor())
			}
			if at > before-min(page, before)+1e-6 {
				t.Fatalf("page up %d moved the view %v → %v, want at least a page", i, before, at)
			}
			if at == 0 && s.currentFile().doc.Cursor() == (buffer.Pos{}) {
				break
			}
		}
		// ⌘↓ shows the file's end, ⌘↑ its start.
		handle(s, flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModSuper})
		if at := viewTop(v); !approx(at, end) || !v.caretShown() {
			t.Errorf("⌘↓: view at %v, want the end %v", at, end)
		}
		handle(s, flatte.KeyEvent{Key: flatte.KeyUp, Mod: flatte.ModSuper})
		if at := viewTop(v); at != 0 || !v.caretShown() {
			t.Errorf("⌘↑: view at %v, want 0", at)
		}
	})
}

// The arrows walk the caret through a tall view's rows and the view keeps
// its row in view, moving only toward it; typing at the end and undoing it
// keep it in view too.
func TestTallCaretStaysInView(t *testing.T) {
	eachWrap(t, func(t *testing.T, s *State, wrap bool) {
		v := s.paneView(s.pane)
		f := s.currentFile()
		for i := 0; f.doc.Cursor().Line < f.doc.Lines()-1; i++ {
			if i > 500 {
				t.Fatal("↓ never reached the end")
			}
			before := viewTop(v)
			handle(s, key(flatte.KeyDown))
			if !v.caretShown() {
				t.Fatalf("↓ to %+v: caret out of view (top %+v frac %v)", f.doc.Cursor(), v.top(), v.pane.frac)
			}
			if viewTop(v) < before-1e-9 {
				t.Fatalf("↓ to %+v scrolled up", f.doc.Cursor())
			}
		}
		if at := viewTop(v); !approx(at, endTop(v)) {
			t.Errorf("caret on the last line: view at %v, want the end %v", at, endTop(v))
		}
		for i := 0; f.doc.Cursor().Line > 0; i++ {
			if i > 500 {
				t.Fatal("↑ never reached the start")
			}
			before := viewTop(v)
			handle(s, key(flatte.KeyUp))
			if !v.caretShown() {
				t.Fatalf("↑ to %+v: caret out of view", f.doc.Cursor())
			}
			if viewTop(v) > before+1e-9 {
				t.Fatalf("↑ to %+v scrolled down", f.doc.Cursor())
			}
		}
		// Typing a new line at the end, then undoing it.
		handle(s, flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModSuper})
		handle(s, key(flatte.KeyEnter))
		typeKeys(s, "more")
		if !v.caretShown() || !approx(viewTop(v), endTop(v)) {
			t.Errorf("typing at the end: view at %v, end %v", viewTop(v), endTop(v))
		}
		s.editHistory(false, flatte.Effects[State]{})
		if !v.caretShown() {
			t.Error("undo left the caret out of view")
		}
	})
}

// typeKeys types text into s, a key at a time.
func typeKeys(s *State, text string) {
	for _, r := range text {
		handle(s, char(r))
	}
}

// The scroll bar measures a tall view by real heights: its thumb at the
// top, and at the bottom at the file's end; dragging it lands the view in
// proportion, and pressing the track's ends goes to the file's ends.
// Wrapped lines' rows are estimated from their length (tallHeights), so
// with soft wrap the bar is within a line or two of the real heights.
func TestTallScrollBarByRealHeight(t *testing.T) {
	eachWrap(t, func(t *testing.T, s *State, wrap bool) {
		v := s.paneView(s.pane)
		end := endTop(v)
		slack := 1 / s.line // lines: the bar rounds to points
		if wrap {
			slack = 2
		}
		offset, visible, total := v.tallBar()
		if offset != 0 || math.Abs(float64(total)/s.line-(end+v.viewLines())) > slack || visible != int(v.viewLines()*s.line) {
			t.Fatalf("bar at the start: offset %d visible %d total %d, want 0, %v, %v", offset, visible, total, v.viewLines()*s.line, (end+v.viewLines())*s.line)
		}
		for _, at := range []float64{3.2, end / 3, end / 2, end - 1} {
			v.tallBarTo(at)
			if got := viewTop(v); math.Abs(got-at) > slack {
				t.Errorf("bar to %v: view at %v", at, got)
			}
			if offset, _, _ := v.tallBar(); math.Abs(float64(offset)/s.line-at) > slack+1/s.line {
				t.Errorf("view at %v: thumb at %d points, want %v", at, offset, at*s.line)
			}
		}
		s.scrollBy(1000)
		if offset, visible, total := v.tallBar(); offset != total-visible {
			t.Errorf("at the end the thumb is at %d, want %d", offset, total-visible)
		}
		// Presses on the track: its bottom is the end, its top the start.
		bar := layout.Rect{X: s.editorBody.X + s.editorBody.W, Y: s.editorBody.Y, W: 1, H: s.editorBody.H}
		s.rects[idEditorBar] = bar
		press := func(y float64) {
			px := float64(bar.X) + 0.5
			py := float64(bar.Y) + y
			handle(s, flatte.MouseEvent{X: bar.X, Y: int(py), PreciseX: px, PreciseY: py, HasPrecise: true, Button: flatte.MouseLeft, Action: flatte.MousePress, Target: idEditorBar, TargetRect: bar})
			handle(s, flatte.MouseEvent{X: bar.X, Y: int(py), PreciseX: px, PreciseY: py, HasPrecise: true, Button: flatte.MouseLeft, Action: flatte.MouseRelease, Target: idEditorBar, TargetRect: bar})
		}
		press(0)
		if at := viewTop(v); at != 0 {
			t.Errorf("press at the track's top: view at %v", at)
		}
		press(float64(bar.H) - 0.01)
		if at := viewTop(v); !approx(at, end) {
			t.Errorf("press at the track's bottom: view at %v, want %v", at, end)
		}
		press(float64(bar.H) / 2)
		if at, want := viewTop(v), end/2; math.Abs(at-want) > slack+0.01 {
			t.Errorf("press at the track's middle: view at %v, want %v", at, want)
		}
	})
}

// A jump (go to line, a search result, Back) puts its line half a view
// below the top by real height, as source mode does by lines; one into
// the picture's room is held at the end.
func TestTallJumpCentresByRealHeight(t *testing.T) {
	eachWrap(t, func(t *testing.T, s *State, wrap bool) {
		v := s.paneView(s.pane)
		f := s.currentFile()
		for _, line := range []int{8, 12, 30} {
			s.jumps = map[string]place{"a.md": {path: "a.md", line: line + 1}}
			s.jump(f.openFile)
			c := v.rowOf(f.doc.Cursor())
			y, ok := v.tallBelow(v.top(), c, 1000)
			half := float64(max(s.editorRows, 1) / 2)
			if !ok || !v.caretShown() || !approx(y-v.pane.frac, half) && !approx(viewTop(v), endTop(v)) {
				t.Errorf("jump to line %d: its row %v lines down, want %v (view at %v)", line, y-v.pane.frac, half, viewTop(v))
			}
		}
	})
}

// Switching a tall view to its source and back keeps the same top line,
// and source mode is never left part way into more than a line.
func TestTallToggleKeepsTheTopLine(t *testing.T) {
	eachWrap(t, func(t *testing.T, s *State, wrap bool) {
		v := s.paneView(s.pane)
		v.placeTall(vrow{line: 4}, 7.5) // part way into the picture
		s.toggleMarkdown()
		if f := s.currentFile(); s.liveShown() || f.scroll != 4 || f.frac != 0 {
			t.Fatalf("as source: top %d+%v, want line 4", f.scroll, f.frac)
		}
		s.scrollBy(0.5)
		if f := s.currentFile(); f.scroll != 4 || f.frac != 0.5 {
			t.Fatalf("source scrolled to %d+%v, want 4+0.5", f.scroll, f.frac)
		}
		s.toggleMarkdown()
		if f := s.currentFile(); !s.liveShown() || f.scroll != 4 || !approx(f.frac, 0.5) {
			t.Errorf("live again: top %d+%v, want 4+0.5", f.scroll, f.frac)
		}
	})
}

// A tall view part way into a picture draws its grid in a Scroll moved up
// by that much, in points.
func TestTallViewDrawsPartWayIntoARow(t *testing.T) {
	eachWrap(t, func(t *testing.T, s *State, wrap bool) {
		v := s.paneView(s.pane)
		v.placeTall(vrow{line: 4}, 7.25)
		root := View(s, flatte.RenderContext{Width: s.frameW, Height: s.frameH, Graphical: true}).Root
		if got := fmt.Sprintf("%#v", root); !strings.Contains(got, "OffsetPoints:116") {
			t.Errorf("no Scroll moved by 7.25 lines (116pt) in the frame")
		}
	})
}
