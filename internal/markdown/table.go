package markdown

import (
	"image/color"
	"math"

	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"
)

// A window draws a table on its own (DrawTable, as a live editor shows one
// in place of its source) in a rounded frame, as a code block's box: a
// hairline border in the divider colour, the header row on the code
// tint in bold, hairlines between rows and columns, each cell's text
// inset by tablePadX and tablePadY. Every row is the same height, so its
// height and the row under a point (TablePoints, TableRow) are plain
// arithmetic on the line height.
const (
	tableMargin = 6  // above and below the frame, in points
	tableBorder = 1  // the frame's stroke and the rules between cells
	tablePadX   = 12 // a cell's text from its sides
	tablePadY   = 5  // and from its top and bottom
	tableSlack  = 2  // a measured column's room for the font's rounding
	tableMinCol = 16 // the narrowest column's text, in points
)

// CodeFill is the background of code in Markdown — a code block's box,
// inline code, a table's header: between the field and the content
// surfaces, so it reads on both appearances.
func CodeFill(p *theme.Palette) color.NRGBA { return theme.Mix(p.Field, p.Content, 0.5) }

// tableHeadFill is a table header's tint: the code fill a step toward
// the divider.
func tableHeadFill(p *theme.Palette) color.NRGBA { return theme.Mix(CodeFill(p), p.Divider, 0.35) }

// tableRowPoints is a drawn table's row height for lines linePoints tall:
// a line and the cell's padding.
func tableRowPoints(linePoints float64) int {
	return int(math.Ceil(linePoints)) + 2*tablePadY
}

// TablePoints is how tall DrawTable draws b in a window whose lines are
// linePoints tall: its margins and frame, its header and rows, and a rule
// under each but the last.
func TablePoints(b Block, linePoints float64) int {
	rows := len(b.Rows)
	return 2*tableMargin + 2*tableBorder + (rows+1)*tableRowPoints(linePoints) + rows*tableBorder
}

// TableRow is the row of b that DrawTable draws y points below its top,
// in lines linePoints tall: 0 the header, k the k-th row of the body
// (above the frame the header, below it the last row).
func TableRow(b Block, linePoints, y float64) int {
	k := int(math.Floor((y - tableMargin - tableBorder) / float64(tableRowPoints(linePoints)+tableBorder)))
	return min(max(k, 0), len(b.Rows))
}

// DrawTable draws table block b alone (a live editor draws it in place of
// its source). In a window: framed on the code fill, the header bold and tinted,
// each column as wide as its widest cell (measured by o.Measure, or in
// cells with CodeFace or without one) and aligned as the delimiter row
// says, cells on one line; a table wider than the room it gets keeps its
// frame at that width and clips inside it, scrolled by o.OffsetX. o.ID
// starts its node IDs. A terminal draws it as Render does.
func DrawTable(b Block, o Options) layout.Node {
	r := renderer{o: o}
	if !o.Graphical {
		return r.table(b)
	}
	grid := r.tableGrid(b)
	gap := layout.Col{NodeBase: layout.NodeBase{H: layout.Points(tableMargin)}}
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Align: layout.AlignStart, Children: []layout.Node{
		gap,
		layout.Fit{
			Preferred: r.tableFrame(grid, layout.Auto()),
			Fallback:  r.tableFrame(r.scrollBlock(b, grid, layout.Points(tableGridPoints(b, o.LinePoints))), layout.Grow(1)),
		},
		gap,
	}}
}

// tableGridPoints is how tall the rows of b and the rules between them
// are drawn: TablePoints inside the frame.
func tableGridPoints(b Block, linePoints float64) int {
	return TablePoints(b, linePoints) - 2*tableMargin - 2*tableBorder
}

// tableFrame is grid in the table's frame, w wide: a rounded box of the
// divider colour around one of the code fill (a code block's), a
// hairline in.
func (r renderer) tableFrame(grid layout.Node, w layout.Size) layout.Node {
	edge := func(w, h layout.Size) layout.Node { return layout.Col{NodeBase: layout.NodeBase{W: w, H: h}} }
	inner := layout.Col{NodeBase: layout.NodeBase{W: w, NoPadding: true, Box: layout.Box{Round: true, Tight: true, Fill: layout.FillField}}, Children: []layout.Node{grid}}
	if p := r.o.Palette; p != nil {
		inner.Box.Background = CodeFill(p)
	}
	return layout.Col{NodeBase: layout.NodeBase{W: w, NoPadding: true, Box: layout.Box{Round: true, Tight: true, Fill: layout.FillSeparator}}, Children: []layout.Node{
		edge(layout.Fixed(0), layout.Points(tableBorder)),
		layout.Row{NodeBase: layout.NodeBase{W: w}, Children: []layout.Node{
			edge(layout.Points(tableBorder), layout.Grow(1)), inner, edge(layout.Points(tableBorder), layout.Grow(1)),
		}},
		edge(layout.Fixed(0), layout.Points(tableBorder)),
	}}
}

// tableGrid is b's rows in a window: the header tinted (its top
// corners rounded as the frame's), a rule under each row but the last and
// between the columns.
func (r renderer) tableGrid(b Block) layout.Node {
	cols := tableCols(b)
	widths := r.tableWidths(b, cols)
	height := layout.Points(tableRowPoints(r.o.LinePoints))
	rule := func(w, h layout.Size) layout.Node {
		return layout.Col{NodeBase: layout.NodeBase{W: w, H: h, NoPadding: true, Box: layout.Box{Fill: layout.FillSeparator}}}
	}
	row := func(cells []Inline, head bool) layout.Node {
		kids := make([]layout.Node, 0, 2*cols)
		for i := range cols {
			if i > 0 {
				kids = append(kids, rule(layout.Points(tableBorder), layout.Grow(1)))
			}
			in := Inline{Links: -1}
			if i < len(cells) {
				in = cells[i]
			}
			kids = append(kids, r.tableCell(in, head, columnAlign(b, i), widths[i], height))
		}
		n := layout.Row{NodeBase: layout.NodeBase{H: height, NoPadding: true}, Children: kids}
		if head {
			n.Box = layout.Box{Round: true, Flat: layout.SideBottom, Fill: layout.FillPressed}
			if p := r.o.Palette; p != nil {
				n.Box.Background = tableHeadFill(p)
			}
		}
		return n
	}
	out := []layout.Node{row(b.Head, true)}
	for _, cells := range b.Rows {
		out = append(out, rule(layout.Grow(1), layout.Points(tableBorder)), row(cells, false))
	}
	return layout.Col{Children: out}
}

// tableCell is a cell's text, one line, w wide in its column's alignment
// and inset in a cell height tall.
func (r renderer) tableCell(in Inline, head bool, a layout.Align, w, height layout.Size) layout.Node {
	st := r.base()
	st.Bold = head
	pad := func(w, h layout.Size) layout.Node { return layout.Col{NodeBase: layout.NodeBase{W: w, H: h}} }
	text := layout.Col{NodeBase: layout.NodeBase{W: w}, Align: a, Children: []layout.Node{oneLine(r.text(in, st))}}
	return layout.Col{NodeBase: layout.NodeBase{H: height}, Children: []layout.Node{
		pad(layout.Fixed(0), layout.Grow(1)),
		layout.Row{Children: []layout.Node{pad(layout.Points(tablePadX), layout.Fixed(0)), text, pad(layout.Points(tablePadX), layout.Fixed(0))}},
		pad(layout.Fixed(0), layout.Grow(1)),
	}}
}

// columnAlign is column i's alignment, as b's delimiter row says.
func columnAlign(b Block, i int) layout.Align {
	if i < len(b.Align) {
		switch b.Align[i] {
		case AlignCenter:
			return layout.AlignCenter
		case AlignRight:
			return layout.AlignEnd
		}
	}
	return layout.AlignStart
}

// tableWidths are the text widths of b's columns: as o.Measure sets their
// widest cells, in points; in the code face, or without a measure, their
// widest cells' columns.
func (r renderer) tableWidths(b Block, cols int) []layout.Size {
	out := make([]layout.Size, cols)
	if r.o.Measure == nil || r.o.CodeFace {
		for i, n := range tableCells(b, cols) {
			out[i] = layout.Fixed(n)
		}
		return out
	}
	points := make([]float64, cols)
	for k, row := range append([][]Inline{b.Head}, b.Rows...) {
		for i, c := range row {
			points[i] = max(points[i], r.measureCell(c, k == 0))
		}
	}
	for i, p := range points {
		out[i] = layout.Points(int(math.Ceil(max(p, tableMinCol))) + tableSlack)
	}
	return out
}

// measureCell is how wide o.Measure sets cell c (bold in the header): its
// spans' runs in their faces, at the size the table's text is set in.
func (r renderer) measureCell(c Inline, head bool) float64 {
	runs := make([]layout.Run, 0, len(c.Spans))
	for _, sp := range c.Spans {
		st := layout.TextStyle{Bold: head || sp.Style&Bold != 0, Italic: sp.Style&Italic != 0}
		if sp.Style&Mono != 0 {
			st.Role = layout.TextCode
		}
		runs = append(runs, layout.Run{Text: sp.Text, Style: st})
	}
	xs := r.o.Measure(runs, 1)
	if len(xs) == 0 {
		return 0
	}
	return xs[len(xs)-1]
}
