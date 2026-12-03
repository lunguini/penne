package app

import (
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/markdown"
)

// The tables a live Markdown tab draws in place of their source in a
// window, while the caret is off them: as a mermaid fence's diagram, the
// table's lines collapse (collapseDrawn) and markdown.DrawTable hangs
// under the line before them; with the caret in it, its source shows.

// idMarkdownTable starts a drawn table's node IDs, per pane.
const idMarkdownTable = "mdtable:"

// table is the table drawn under line i in a window: the collapsed table
// right after it; nil otherwise.
func (v paneView) table(i int) *markdown.Block {
	if !v.live() || v.state.line <= 0 {
		return nil
	}
	if c, ok := v.collapsedAfter(i); ok {
		return v.line(c.End).Table
	}
	return nil
}

// tableFirstLine reports whether line i is a drawn table's first line,
// kept in view as its anchor (at the file's start, or after another
// drawn block): it shows nothing, the table under it.
func (v paneView) tableFirstLine(i int) bool {
	b := v.table(i)
	return b != nil && b.Line == i
}

// tableNode is table b as drawn under its anchor: the shared Markdown
// table (framed, its header tinted) in the editor's palette and its
// prose's face — the UI font at the code size, each column as wide as the
// window measures its widest cell (prose), or the code face, whose
// columns are the grid's cells — a wide one clipped inside its frame at
// the view's edge.
func (v paneView) tableNode(b *markdown.Block) layout.Node {
	p := v.state.termPalette()
	o := markdown.Options{Graphical: true, Palette: &p, LinePoints: v.state.line, ID: v.id(idMarkdownTable), CodeFace: !v.prose()}
	if th := v.state.settings.frameTheme(true); th != nil {
		o.MonoFont = th.MonoFont
		if !o.CodeFace { // at the code size, as the prose around it and its measure
			o.TextPoints, o.Measure = th.Type.Code.Size, v.state.measure
		}
	}
	return markdown.DrawTable(*b, o)
}

// tableRoom is the room table b takes under its anchor, in lines.
func (v paneView) tableRoom(b *markdown.Block) float64 {
	return float64(markdown.TablePoints(*b, v.state.line)) / v.state.line
}

// tableLineAt is the source line of table b under a point into lines
// below the top of its drawing (markdown.TableRow): the header's, or a
// row's past the delimiter row.
func (v paneView) tableLineAt(b *markdown.Block, into float64) int {
	row := markdown.TableRow(*b, v.state.line, into*v.state.line)
	if row == 0 {
		return b.Line
	}
	return b.Line + 1 + row
}
