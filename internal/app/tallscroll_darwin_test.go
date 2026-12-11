package app

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"
)

// tallWindowDoc is a Markdown file with every tall thing a live view
// draws: headings, wrapped prose, a picture taller than the view, a
// Mermaid diagram, a long table and a code block.
func tallWindowDoc() string {
	var b strings.Builder
	b.WriteString("# Tall things\n\n")
	b.WriteString(strings.Repeat("Prose that wraps across the view, with **bold** and `code` in it. ", 12) + "\n\n")
	b.WriteString("![a tall picture](tall.png)\n\n## A diagram\n\n```mermaid\ngraph TD\n  A --> B\n  B --> C\n  C --> D\n  D --> E\n```\n\n")
	b.WriteString("## A table\n\n| Name | Value |\n| --- | ---: |\n")
	for i := range 30 {
		fmt.Fprintf(&b, "| row %d | %d |\n", i, i*7)
	}
	b.WriteString("\n```go\nx := 1\ny := 2\n```\n\n")
	for i := range 12 {
		fmt.Fprintf(&b, "### Part %d\n\n%s\n\n", i, strings.Repeat("More words to wrap. ", 10+i))
	}
	return b.String()
}

// tallPNG is a w×h picture of bands.
func tallPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{uint8(y * 255 / h), 120, uint8(255 - y*255/h), 255})
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// tallWindow opens tallWindowDoc live in a window of 120×24 cells with a
// real window's layout (its CoreText prose measure, so prose wraps by
// points), its picture and diagram drawn, and returns its state and a
// function that draws a frame as the window does.
func tallWindow(t *testing.T) (*State, func()) {
	t.Helper()
	wl := realWindowLayout(t)
	root := restoreRoot(t, map[string]string{"a.md": tallWindowDoc()})
	if err := os.WriteFile(filepath.Join(root, "tall.png"), tallPNG(t, 300, 900), 0o644); err != nil {
		t.Fatal(err)
	}
	d := flatest.StartWith(App(testState(t, root)), flatest.Options{Width: 120, Height: 24, Graphical: true})
	t.Cleanup(d.Close)
	d.Settle()
	d.Send(cmdKey('p'))
	typeText(d, "a.md")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	s := d.State()
	body := s.editorBody
	d.Send(flatte.LayoutEvent{Frame: layout.Rect{W: s.frameW, H: s.frameH}, Line: wl.Line, Faces: wl.Faces, MeasureProse: wl.MeasureProse,
		Rects: map[string]layout.Rect{idEditorBody: body}, PointRects: map[string]layout.PointRect{idEditorBody: {W: float64(body.W) * wl.Faces[layout.FaceCode].Column, H: float64(body.H) * wl.Line}}})
	d.Settle()
	s.syncMarkdown(flatte.Effects[State]{}, true) // the picture and diagram, drawn now
	m := windowMetrics
	m.MeasureProse = wl.MeasureProse
	var delivered map[string]layout.PointRect
	frame := func() { delivered, _, _, _ = windowFrame(s, wl, m, delivered) }
	frame()
	v := s.paneView(s.pane)
	if !v.tall() || !v.prose() || !v.softWrap() {
		t.Fatalf("not a tall prose view: tall %v prose %v wrap %v", v.tall(), v.prose(), v.softWrap())
	}
	var picture, diagram, table bool
	for i := range s.currentFile().doc.Lines() {
		_, pic := v.picture(i)
		picture = picture || pic && v.pictureRoom(i) > v.viewLines()
		diagram = diagram || v.diagram(i) != nil && v.diagram(i).img != nil
		table = table || v.table(i) != nil && v.pictureRoom(i) > v.viewLines()/2
	}
	if !picture || !diagram || !table {
		t.Fatalf("drawn: a picture taller than the view %v, a diagram %v, a tall table %v", picture, diagram, table)
	}
	return s, frame
}

// In a window with the real prose measure, every way a live view scrolls
// follows the rows' real heights: the trackpad moves it exactly as far as
// asked through the picture, the diagram and the table to the end and
// back; Page Down reaches the end with the caret in view each page; the
// arrows walk every row with it in view; a jump lands its line half a
// view down; and the scroll bar's ends are the file's.
func TestTallWindowScrollsByRealHeight(t *testing.T) {
	s, frame := tallWindow(t)
	v := s.paneView(s.pane)
	end := endTop(v)
	if end <= v.viewLines() {
		t.Fatalf("the file is %v lines past the view: want more", end)
	}
	const step = 0.37
	prev := viewTop(v)
	for i := 0; prev < end-1e-9; i++ {
		if i > 5000 {
			t.Fatalf("stuck at %v of %v", prev, end)
		}
		handle(s, trackpad(s, idEditorBody, step))
		frame()
		at := viewTop(v)
		if want := min(prev+step, end); !approx(at, want) {
			t.Fatalf("step %d: view at %v, want %v (top %+v frac %v)", i, at, want, v.top(), v.pane.frac)
		}
		prev = at
	}
	if offset, visible, total := v.tallBar(); offset != total-visible {
		t.Errorf("at the end the thumb is at %d, want %d", offset, total-visible)
	}
	for i := 0; prev > 1e-9; i++ {
		if i > 5000 {
			t.Fatalf("stuck going up at %v", prev)
		}
		handle(s, trackpad(s, idEditorBody, -step))
		frame()
		at := viewTop(v)
		if want := max(prev-step, 0); !approx(at, want) {
			t.Fatalf("up step %d: view at %v, want %v", i, at, want)
		}
		prev = at
	}
	f := s.currentFile()
	for i := 0; !(approx(viewTop(v), end) && f.doc.Cursor().Line == f.doc.Lines()-1); i++ {
		if i > 100 {
			t.Fatal("Page Down never reached the end")
		}
		handle(s, key(flatte.KeyPageDown))
		frame()
		if !v.caretShown() {
			t.Fatalf("page %d: caret %+v out of view", i, f.doc.Cursor())
		}
	}
	handle(s, flatte.KeyEvent{Key: flatte.KeyUp, Mod: flatte.ModSuper})
	frame()
	for i := 0; f.doc.Cursor().Line < f.doc.Lines()-1; i++ {
		if i > 2000 {
			t.Fatal("↓ never reached the end")
		}
		before := viewTop(v)
		handle(s, key(flatte.KeyDown))
		frame()
		if !v.caretShown() || viewTop(v) < before-1e-9 {
			t.Fatalf("↓ to %+v: caret shown %v, view %v → %v", f.doc.Cursor(), v.caretShown(), before, viewTop(v))
		}
	}
	for _, line := range []int{6, 30, 50} {
		s.jumps = map[string]place{"a.md": {path: "a.md", line: line + 1}}
		s.jump(f.openFile)
		frame()
		y, ok := v.tallBelow(v.top(), v.rowOf(f.doc.Cursor()), 1000)
		if half := float64(max(s.editorRows, 1) / 2); !ok || !v.caretShown() || !approx(y-v.pane.frac, half) && !approx(viewTop(v), end) {
			t.Errorf("jump to line %d: its row %v lines down, want %v", line, y-v.pane.frac, half)
		}
	}
}
