package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"regexp"
	"slices"
	"strconv"

	mermaid "github.com/zkrebbekx/go-mermaid"
	"github.com/zkrebbekx/go-mermaid/raster"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/markdown"
)

// The diagrams a live Markdown tab shows in place of its ```mermaid fences
// in a window, while the caret is off the fence: the fence's lines
// collapse (editor.View.SetCollapsed) and the diagram hangs under the line
// before them; on it, its source alone shows, as for any code block. A
// fence that fails to draw keeps its source, the error under it. Each renders once per source and colours, off
// the loop, kept while some fence shows that source (syncMarkdown).

// mdDiagram is a diagram: rendering, rendered (img), or failed (err, and
// errLine, the line of the source it names; 0 for none).
type mdDiagram struct {
	shownPicture
	err     string
	errLine int
	done    bool
}

// diagramKey is a diagram's source in one set of colours: an entry never
// goes stale, as an edited fence names another key.
type diagramKey struct {
	src string
	ink diagramInk
}

// diagramInk is the palette colours a diagram is drawn in.
type diagramInk struct {
	fill, stroke, text, edge, note string
}

// diagramInkOf is p's colours for a diagram, as drawn on the editor's
// ground: nodes on the raised surface with control borders, text and
// edges in the text colours, notes on the warning tint (the library draws
// them yellow whatever the theme).
func diagramInkOf(p *theme.Palette) diagramInk {
	hex := func(c color.NRGBA) string {
		c = theme.Over(c, p.Content)
		return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
	}
	return diagramInk{
		fill: hex(p.Raised), stroke: hex(p.ControlBorder), text: hex(p.Text),
		edge: hex(p.TextSecondary), note: hex(p.WarningTint),
	}
}

// diagramInk is the colours diagrams draw in now: the window's theme in
// its appearance, as the terminals'.
func (s *State) diagramInk() diagramInk {
	p := s.termPalette()
	return diagramInkOf(&p)
}

// Diagram limits keep one fence from taking unbounded time or memory.
const (
	maxDiagramBytes  = 32 << 10
	maxDiagramPixels = 16 << 20 // at diagramDensity
	diagramDensity   = 2        // pixels a point: sharp on a Retina screen
)

var errDiagramTooLarge = errors.New("too large to draw")

// mermaidNote is the fill the library gives a sequence diagram's notes.
var mermaidNote = []byte(`fill="#FFF5AD"`)

var viewBoxRe = regexp.MustCompile(`<svg\b[^>]*\bviewBox="[-0-9.]+ [-0-9.]+ ([0-9.]+) ([0-9.]+)"`)

// renderDiagram draws src in ink at diagramDensity on a clear ground.
func renderDiagram(src string, ink diagramInk) (img image.Image, err error) {
	if len(src) > maxDiagramBytes {
		return nil, errDiagramTooLarge
	}
	defer func() { // the rasterizer has no recover of its own
		if r := recover(); r != nil {
			img, err = nil, fmt.Errorf("%w: %v", mermaid.ErrRender, r)
		}
	}()
	svg, err := mermaid.Render(src, mermaid.WithCustomTheme("penne-"+ink.fill+ink.stroke+ink.text+ink.edge, mermaid.Palette{
		NodeFill: ink.fill, NodeStroke: ink.stroke, Text: ink.text, Edge: ink.edge,
	}), mermaid.WithTransparentBackground())
	if err != nil {
		return nil, err
	}
	if m := viewBoxRe.FindSubmatch(svg); m != nil {
		w, _ := strconv.ParseFloat(string(m[1]), 64)
		h, _ := strconv.ParseFloat(string(m[2]), 64)
		if w*h*diagramDensity*diagramDensity > maxDiagramPixels {
			return nil, errDiagramTooLarge
		}
	}
	svg = bytes.ReplaceAll(svg, mermaidNote, []byte(`fill="`+ink.note+`"`))
	data, err := raster.RasterizeSVG(svg, diagramDensity)
	if err != nil {
		return nil, err
	}
	img, _, err = image.Decode(bytes.NewReader(data))
	return img, err
}

// failedDiagram is err as a diagram shows it.
func failedDiagram(err error) *mdDiagram {
	var pe *mermaid.ParseError
	if errors.As(err, &pe) {
		return &mdDiagram{err: pe.Msg, errLine: pe.Line, done: true}
	}
	msg := err.Error()
	switch {
	case errors.Is(err, errDiagramTooLarge):
		msg = errDiagramTooLarge.Error()
	case errors.Is(err, mermaid.ErrUnsupported):
		msg = "unsupported diagram type"
	}
	return &mdDiagram{err: msg, done: true}
}

// syncDiagrams marks v's diagrams kept and, when start (in a window),
// starts each one a fence the caret is off shows: off the loop, or at
// once when eager (the snapshot has no loop).
func (s *State) syncDiagrams(v paneView, ink diagramInk, keep map[diagramKey]bool, fx flatte.Effects[State], start, eager bool) {
	d := v.file.live.doc
	for i := range d.Lines {
		l := d.Lines[i].Diagram
		if l.Source == "" {
			continue
		}
		key := diagramKey{src: l.Source, ink: ink}
		keep[key] = true
		if !start || s.diagrams[key] != nil || v.editingDrawn(l.From, i) {
			continue
		}
		if s.diagrams == nil {
			s.diagrams = map[diagramKey]*mdDiagram{}
		}
		if eager {
			s.diagrams[key] = diagramOf(drawDiagram(key))
			s.drawn++
			continue
		}
		s.diagrams[key] = &mdDiagram{}
		flatte.Go(fx, "markdown.diagram", func(context.Context) (shownPicture, error) {
			return drawDiagram(key)
		}, func(s *State, p shownPicture, err error) { s.foldDiagram(key, p, err) })
	}
}

// foldDiagram takes a finished render while some fence still shows its
// source (syncMarkdown drops the others).
func (s *State) foldDiagram(key diagramKey, p shownPicture, err error) {
	if s.diagrams[key] != nil {
		s.diagrams[key] = diagramOf(p, err)
		s.drawn++
		s.syncCollapsed()
	}
}

// syncCollapsed collapses, in every pane, the blocks drawn in place of
// their source (collapseDrawn).
func (s *State) syncCollapsed() {
	for i := range s.panes {
		s.paneView(i).collapseDrawn()
	}
}

// collapseDrawn hides the lines of each block of v drawn in place of its
// source while the caret is off it — a mermaid fence whose diagram has
// drawn, a table (mdtable.go) — from the line after its anchor
// (drawnAnchor) to its last; none outside a live view in a window.
func (v paneView) collapseDrawn() {
	f := v.file
	if f == nil || !f.ready() {
		return
	}
	d := f.decoration()
	if d == nil || !v.live() || v.state.line <= 0 {
		f.doc.SetCollapsed(nil)
		return
	}
	var out []editor.Fold
	for i := range d.Lines {
		l := &d.Lines[i]
		switch {
		case l.Diagram.Source != "" && !v.editingDrawn(l.Diagram.From, i) && v.drawn(l.Diagram.Source) != nil:
			out = append(out, editor.Fold{Start: v.drawnAnchor(l.Diagram.From) + 1, End: i})
		case l.Table != nil && l.Table.Line < i && !v.editingDrawn(l.Table.Line, i):
			out = append(out, editor.Fold{Start: v.drawnAnchor(l.Table.Line) + 1, End: i})
		}
	}
	if slices.Equal(out, f.doc.Collapsed()) {
		return
	}
	shown := v.tall() && v.index == v.state.pane && v.caretShown() // a block the caret left, drawn again: keep it in view
	f.doc.SetCollapsed(out)
	if shown {
		v.showTall(v.rowOf(f.doc.Cursor()))
	}
}

// drawn is the diagram of src as drawn, or nil while it draws or when it
// failed.
func (v paneView) drawn(src string) *mdDiagram {
	m := v.state.diagrams[diagramKey{src: src, ink: v.state.diagramInk()}]
	if m == nil || !m.ok() {
		return nil
	}
	return m
}

// drawnAnchor is the line a block drawn in place of its source, opening
// at from, hangs under once collapsed: the line before it, or (at the
// file's start, or after a line with a picture, a diagram or a table of
// its own) its opening line.
func (v paneView) drawnAnchor(from int) int {
	if from > 0 {
		if l := v.line(from - 1); l.Diagram.Source == "" && l.Table == nil {
			if _, pic := v.picture(from - 1); !pic {
				return from - 1
			}
		}
	}
	return from
}

// collapsedAfter is the collapsed block right after line i (the one drawn
// under it), and whether there is one.
func (v paneView) collapsedAfter(i int) (editor.Fold, bool) { return v.file.doc.CollapsedFrom(i + 1) }

// diagramOf is a finished render as an entry.
func diagramOf(p shownPicture, err error) *mdDiagram {
	if err != nil {
		return failedDiagram(err)
	}
	return &mdDiagram{shownPicture: p, done: true}
}

// drawDiagram is key's diagram drawn and prepared to show (off the loop).
func drawDiagram(key diagramKey) (shownPicture, error) {
	img, err := renderDiagram(key.src, key.ink)
	if err != nil {
		return shownPicture{}, err
	}
	return showPicture(img, diagramDensity), nil
}

// editingDrawn reports whether the caret is in the block on lines [from,
// last] drawn in place of its source.
func (v paneView) editingDrawn(from, last int) bool {
	c := v.file.doc.Cursor().Line
	return c >= from && c <= last
}

// diagram is what line i shows under it in a window: the diagram of the
// collapsed fence after it, or the error of the failed fence it closes
// (the caret off it); nil otherwise.
func (v paneView) diagram(i int) *mdDiagram {
	if !v.live() {
		return nil
	}
	if c, ok := v.collapsedAfter(i); ok {
		return v.drawn(v.line(c.End).Diagram.Source)
	}
	l := v.line(i).Diagram
	if l.Source == "" || v.editingDrawn(l.From, i) {
		return nil
	}
	if m := v.state.diagrams[diagramKey{src: l.Source, ink: v.state.diagramInk()}]; m != nil && m.done && m.err != "" {
		return m
	}
	return nil
}

// diagramAlt is a diagram's tooltip.
const diagramAlt = "Mermaid diagram"

// diagramNode is what diagram m shows under line i: the picture, or the
// error line in its place.
func (v paneView) diagramNode(i int, m *mdDiagram) layout.Node {
	if m.img != nil {
		return markdown.Picture(m.img, diagramAlt, m.density)
	}
	msg := "Mermaid: " + m.err
	if m.errLine > 0 {
		msg = fmt.Sprintf("Mermaid, line %d: %s", v.line(i).Diagram.From+1+m.errLine, m.err)
	}
	return layout.Label{
		NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Points(v.errorLinePoints())},
		Runs:     []layout.Run{{Text: "⚠ " + msg, Style: layout.TextStyle{Color: layout.ColorDanger}}},
	}
}

// errorLinePoints is a diagram's error line's height: one line.
func (v paneView) errorLinePoints() int { return int(math.Round(v.state.line)) }

// diagramRoom is the room diagram m takes under its line, in lines.
func (v paneView) diagramRoom(m *mdDiagram) float64 {
	if m.img != nil {
		return markdown.PictureHeight(m.img, v.textPoints(), m.density) / v.state.line
	}
	return float64(v.errorLinePoints()) / v.state.line
}
