package app

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
)

const mermaidDoc = "# Diagrams\n\n```mermaid\nflowchart LR\n  A --> B\n```\n\nmiddle\n\n```mermaid\nflowchart TD\n  A -->\n```\n\nend\n"

// A source draws at twice its size in the palette's colours; one that does
// not parse names its line, one too large is refused before it renders.
func TestRenderDiagram(t *testing.T) {
	t.Parallel()
	ink := diagramInkOf(darkPalette())
	img, err := renderDiagram("flowchart LR\n  A --> B\n", ink)
	if err != nil || img == nil || img.Bounds().Dx() < 2 || img.Bounds().Dy() < 2 {
		t.Fatalf("render = %v, %v", img, err)
	}
	if _, _, _, a := img.At(0, 0).RGBA(); a != 0 {
		t.Errorf("the diagram's ground is not clear: alpha %d", a)
	}
	_, err = renderDiagram("flowchart TD\n  A -->\n", ink)
	if m := diagramOf(nil, err); m.errLine != 2 || m.err == "" || !m.done {
		t.Errorf("parse error = %+v (%v)", m, err)
	}
	_, err = renderDiagram("flowchart LR\n"+strings.Repeat("  A --> B\n", maxDiagramBytes/10), ink)
	if !errors.Is(err, errDiagramTooLarge) {
		t.Errorf("an oversized source rendered: %v", err)
	}
	if m := diagramOf(nil, err); m.err != errDiagramTooLarge.Error() || m.errLine != 0 {
		t.Errorf("too large = %+v", m)
	}
	if diagramInkOf(lightPalette()) == ink {
		t.Error("light and dark diagrams share their colours")
	}
}

// mermaidWindow is mermaidDoc open live in a window, its diagrams drawn
// and its fences collapsed as a frame finds them.
func mermaidWindow(t *testing.T) (*flatest.Driver[State], *State) {
	t.Helper()
	d := openMarkdown(t, map[string]string{"a.md": mermaidDoc}, "a.md")
	s := d.State()
	s.line = 16
	d.Resize(160, 50)
	d.Settle()
	s.line = 16 // the terminal driver's layout set it back
	if s.pointRects == nil {
		s.pointRects = map[string]layout.PointRect{}
	}
	s.pointRects[idEditorBody] = layout.PointRect{W: float64(s.editorBody.W) * 8, H: float64(s.editorBody.H) * 16}
	s.syncCollapsed()
	return d, s
}

// In a window a fence the caret is off renders its diagram off the loop,
// once per source; drawn, the fence's lines collapse and the diagram
// shows under the line before them. One that does not parse keeps its
// source, an error line naming the file's line under it.
func TestMarkdownMermaidInPlaceOfItsFence(t *testing.T) {
	t.Parallel()
	_, s := mermaidWindow(t)
	if len(s.diagrams) != 2 {
		t.Fatalf("diagrams = %d, want the two sources", len(s.diagrams))
	}
	v := s.paneView(s.pane)
	doc := s.currentFile().doc
	if c := doc.Collapsed(); len(c) != 1 || c[0].Start != 2 || c[0].End != 5 {
		t.Fatalf("collapsed = %+v, want the first fence alone", c)
	}
	if got := v.visibleLines(0, 6); !slices.Equal(got, []int{0, 1, 6, 7, 8, 9}) {
		t.Fatalf("rows show lines %v", got)
	}
	if m := v.diagram(1); m == nil || m.img == nil {
		t.Fatalf("no diagram under the line before the first fence: %+v", m)
	}
	if v.diagram(5) != nil {
		t.Error("the collapsed fence's last line still has its diagram")
	}
	if m := v.diagram(12); m == nil || m.img != nil || m.errLine != 2 {
		t.Fatalf("the broken fence: %+v", m)
	}
	below := v.pictures()
	if _, ok := below[1].(layout.Col); !ok {
		t.Errorf("under the line before the first fence: %T, want its picture", below[1])
	}
	m := v.diagram(1)
	if room, want := v.pictureRoom(1), float64(m.img.Bounds().Dy())/diagramDensity/16; room != want || v.rowHeight(1) != 1+want || !v.hasBelow(1) || v.hasBelow(0) {
		t.Errorf("room under the diagram = %v lines, want %v (its height at half its pixels)", room, want)
	}
	if room := v.pictureRoom(12); room != 1 {
		t.Errorf("an error line takes %v lines, want 1", room)
	}
	// The caret in the fence shows its source alone.
	doc.SetCursor(buffer.Pos{Line: 3}, false)
	s.syncCollapsed()
	if _, pic := v.pictures()[1].(layout.Col); len(doc.Collapsed()) != 0 || v.diagram(1) != nil || pic || v.rowHeight(1) != 1+v.fenceLabelRoom(1) {
		t.Error("the diagram stayed while its source is edited")
	}
	if v.diagram(12) == nil {
		t.Error("the other fence lost its error line")
	}
}

// The arrows walk into a collapsed fence: down from the line before it to
// its first line, up from the line after it to its last, its source shown
// again; out of it, it collapses.
func TestMarkdownMermaidCaretWalk(t *testing.T) {
	t.Parallel()
	d, s := mermaidWindow(t)
	doc := s.currentFile().doc
	walk := func(k flatte.Key, want int, collapsed bool) {
		t.Helper()
		d.Send(key(k))
		s.line = 16
		s.syncCollapsed()
		if got := doc.Cursor().Line; got != want {
			t.Fatalf("caret on line %d, want %d", got, want)
		}
		if got := len(doc.Collapsed()) == 1; got != collapsed {
			t.Fatalf("on line %d collapsed = %v, want %v", want, got, collapsed)
		}
	}
	doc.SetCursor(buffer.Pos{Line: 1}, false)
	walk(flatte.KeyDown, 2, false)
	walk(flatte.KeyUp, 1, true)
	doc.SetCursor(buffer.Pos{Line: 6}, false)
	walk(flatte.KeyUp, 5, false)
	walk(flatte.KeyDown, 6, true)
	// A page goes past it.
	doc.SetCursor(buffer.Pos{Line: 0}, false)
	s.vertical(3, false)
	if got := doc.Cursor().Line; got != 7 {
		t.Errorf("three rows down from the top land on %d, want 7", got)
	}
}

// A press on the diagram puts the caret into its fence; one on the line it
// hangs under stays on that line.
func TestMarkdownMermaidClickDiagram(t *testing.T) {
	t.Parallel()
	_, s := mermaidWindow(t)
	v := s.paneView(s.pane)
	doc := s.currentFile().doc
	press := func(lines float64) flatte.MouseEvent {
		return flatte.MouseEvent{Target: idEditorBody, TargetRect: s.editorBody, Button: flatte.MouseLeft, Action: flatte.MousePress,
			X: s.editorBody.X + 10, Y: s.editorBody.Y + int(lines), PreciseX: float64(s.editorBody.X + 10), PreciseY: float64(s.editorBody.Y) + lines, HasPrecise: true}
	}
	heading := v.rowHeight(0)
	if s.clickDiagram(press(heading + 0.5)) {
		t.Fatal("a press on the line above the diagram entered it")
	}
	if !s.clickDiagram(press(heading + 1 + v.pictureRoom(1)/2)) {
		t.Fatal("a press on the diagram was not taken")
	}
	s.syncCollapsed()
	if got := doc.Cursor().Line; got != 2 || len(doc.Collapsed()) != 0 {
		t.Fatalf("caret on %d, collapsed %+v: want the fence's first line, its source shown", got, doc.Collapsed())
	}
}

// Whatever puts the caret inside a collapsed fence (a search hit, go to
// line, a selection) shows it, and a selection over it copies its source.
func TestMarkdownMermaidRevealAndCopy(t *testing.T) {
	t.Parallel()
	_, s := mermaidWindow(t)
	doc := s.currentFile().doc
	doc.SetCursor(buffer.Pos{Line: 4, Col: 2}, false)
	s.ensureVisible()
	if doc.Folded(4) {
		t.Fatal("a caret placed in the fence left it collapsed")
	}
	s.syncCollapsed()
	doc.SetCursor(buffer.Pos{Line: 1}, false)
	s.syncCollapsed()
	doc.SetCursor(buffer.Pos{Line: 6}, true)
	s.syncCollapsed()
	if len(doc.Collapsed()) != 1 {
		t.Fatal("a selection over the fence revealed it")
	}
	if got := s.selectionOrLine(); got != "\n```mermaid\nflowchart LR\n  A --> B\n```\n" {
		t.Errorf("copied %q, want the fence's source", got)
	}
}

// Editing a fence's source renders nothing while the caret is in it; off
// it, the new source renders and the old one is dropped. A diagram that
// finishes after its fence is gone is not kept.
func TestMarkdownMermaidFollowsEdits(t *testing.T) {
	t.Parallel()
	d := openMarkdown(t, map[string]string{"a.md": mermaidDoc}, "a.md")
	s := d.State()
	s.line = 16
	d.Resize(160, 50)
	d.Settle()
	s.line = 16
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 4, Col: len("  A --> B")}, false)
	typeText(d, " --> C")
	d.Settle()
	s.line = 16
	for k := range s.diagrams {
		if strings.Contains(k.src, "C") {
			t.Fatalf("rendered while the caret is in the fence: %q", k.src)
		}
	}
	if _, ok := s.diagrams[diagramKey{src: "flowchart LR\n  A --> B\n", ink: s.diagramInk()}]; ok {
		t.Error("the edited fence's old diagram was kept")
	}
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 14}, false)
	d.Resize(160, 50) // an event: Handle syncs
	d.Settle()
	k := diagramKey{src: "flowchart LR\n  A --> B --> C\n", ink: s.diagramInk()}
	if m := s.diagrams[k]; m == nil || !m.done || m.img == nil {
		t.Fatalf("the edited source did not render: %+v", m)
	}
	delete(s.diagrams, k) // dropped before its render folds
	s.foldDiagram(k, nil, nil)
	if s.diagrams[k] != nil {
		t.Error("a render folded into a dropped diagram")
	}
}

// A terminal leaves a mermaid fence as a code block and renders nothing.
func TestMarkdownMermaidInATerminal(t *testing.T) {
	t.Parallel()
	d := openMarkdown(t, map[string]string{"a.md": mermaidDoc}, "a.md")
	d.Settle()
	s := d.State()
	if len(s.diagrams) != 0 {
		t.Fatalf("a terminal rendered diagrams: %d", len(s.diagrams))
	}
	if v := s.paneView(s.pane); v.diagram(5) != nil || v.pictures() != nil {
		t.Error("a terminal shows a diagram")
	}
	flatest.AssertGoldenFrame(t, "testdata/mermaid.golden", d.Frame())
}
