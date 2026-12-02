package app

import (
	"errors"
	"strings"
	"testing"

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

// In a window a fence the caret is off renders its diagram off the loop,
// once per source, and shows it under its closing line; with the caret in
// it the source alone shows. One that does not parse shows an error line
// naming the file's line.
func TestMarkdownMermaidUnderItsFence(t *testing.T) {
	t.Parallel()
	d := openMarkdown(t, map[string]string{"a.md": mermaidDoc}, "a.md")
	s := d.State()
	s.line = 16
	d.Resize(160, 50)
	d.Settle()
	s.line = 16 // the terminal driver's layout set it back
	if len(s.diagrams) != 2 {
		t.Fatalf("diagrams = %d, want the two sources", len(s.diagrams))
	}
	v := s.paneView(s.pane)
	if m := v.diagram(5); m == nil || m.img == nil {
		t.Fatalf("no diagram under the first fence: %+v", m)
	}
	if m := v.diagram(12); m == nil || m.img != nil || m.errLine != 2 {
		t.Fatalf("the broken fence: %+v", m)
	}
	below := v.pictures()
	if _, ok := below[5].(layout.Col); !ok {
		t.Errorf("under the first fence: %T, want its picture", below[5])
	}
	label, ok := below[12].(layout.Label)
	if !ok || len(label.Runs) != 1 || !strings.Contains(label.Runs[0].Text, "Mermaid, line 12: ") {
		t.Errorf("under the broken fence: %#v", below[12])
	}
	if room := v.pictureRoom(12); room != 1 {
		t.Errorf("an error line takes %v lines, want 1", room)
	}
	body := s.editorBody
	if s.pointRects == nil {
		s.pointRects = map[string]layout.PointRect{}
	}
	s.pointRects[idEditorBody] = layout.PointRect{W: float64(body.W) * 8, H: float64(body.H) * 16}
	m := v.diagram(5)
	if room, want := v.pictureRoom(5), float64(m.img.Bounds().Dy())/diagramDensity/16; room != want || !v.hasBelow(5) || v.hasBelow(4) {
		t.Errorf("room under the diagram = %v lines, want %v (its height at half its pixels)", room, want)
	}
	// The caret in the fence shows its source alone.
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 3}, false)
	if v.diagram(5) != nil || v.pictures()[5] != nil {
		t.Error("the diagram stayed while its source is edited")
	}
	if v.diagram(12) == nil {
		t.Error("the other fence lost its diagram")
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
