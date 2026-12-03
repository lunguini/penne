package markdown

import (
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/syntax"
)

// ID suffixes of nodes a click can act on, after Options.ID: linked runs
// ("link:<group>:<link>") and headings ("h:" and their anchor).
const (
	LinkPrefix         = "link:"
	HeadingPrefix      = "h:"
	BlockPrefix        = "block:"
	BlockContentPrefix = "block-content:"
)

// Options say how to draw a Doc.
type Options struct {
	Graphical bool           // a window: point sizes, images
	Palette   *theme.Palette // the appearance's colors
	// LinePoints is the window's line height from LayoutEvent (0: unknown).
	// It sizes a table's viewport to its text rows plus hairline separators.
	LinePoints float64
	// ID starts every node ID the tree records.
	ID string
	// Image is a local image, loaded ("": none yet, or none at all: its
	// description shows instead).
	Image func(src string) image.Image
	// Code draws a fenced block's lines with their highlight spans (nil:
	// plain text).
	Code func(lines []string, spans [][]syntax.Span) string
	// OffsetX is the horizontal position, in columns, of a wide code fence
	// or table, keyed by its source line.
	OffsetX func(line int) int
	// MonoFont is the family inline code is set in, in a window ("": the
	// body font).
	MonoFont string
	// CodeFace sets body text in the code font at the code size
	// (layout.TextCode), as an editor's grid is: a live editor's table,
	// whose columns are its cells.
	CodeFace bool
	// TextPoints sets body text at this size in a window (0: the role's),
	// as a live editor sets its prose: a drawn table's rows then are
	// LinePoints tall.
	TextPoints float64
}

// maxLinePoints is the widest a window sets text: wider panes center it.
const maxLinePoints = 760

// maxImagePoints is the tallest a picture is drawn.
const maxImagePoints = 360

// Render draws d: blocks top to bottom at the width they get, text
// wrapped by words.
func Render(d Doc, o Options) layout.Node {
	r := renderer{o: o, linkTargets: d.LinkTargets}
	children := r.blocks(d.Blocks)
	if len(d.Footnotes) > 0 {
		children = append(children, space(28, 1))
		children = append(children, r.footnotes(d.Footnotes)...)
	}
	if len(d.Blocks) == 0 {
		children = []layout.Node{layout.Label{Text: "This document is empty.", Style: layout.TextStyle{Role: layout.TextSubtle}}}
	}
	column := func(width layout.Size) layout.Node {
		return layout.Col{NodeBase: layout.NodeBase{ID: o.ID + "column", W: width}, Children: children}
	}
	main := column(layout.Grow(1))
	if o.Graphical {
		main = layout.Fit{
			Preferred: layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: []layout.Node{
				grow(), column(layout.Points(maxLinePoints)), grow(),
			}},
			Fallback: column(layout.Grow(1)),
			MinWidth: layout.Points(maxLinePoints),
		}
	}
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: []layout.Node{
		space(24, 0),
		layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: []layout.Node{margin(), main, margin()}},
		space(48, 1),
	}}
}

const marginPoints = 32

func margin() layout.Node {
	return &layout.Spacer{NodeBase: layout.NodeBase{W: layout.Points(marginPoints).Cells(2), H: layout.Fixed(0)}}
}

func grow() layout.Node {
	return &layout.Spacer{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Fixed(0)}}
}

// space is a vertical gap: points in a window, cells in a terminal.
func space(points, cells int) layout.Node {
	return &layout.Spacer{NodeBase: layout.NodeBase{W: layout.Fixed(0), H: layout.Points(points).Cells(cells)}}
}

type renderer struct {
	o           Options
	linkTargets [][]string
	quote       bool // inside a quote: text in the secondary color
}

// blocks draws bs with the space between them that their kinds want
// (tight: a tight list's items, no space between paragraphs).
func (r renderer) blocks(bs []Block) []layout.Node {
	var out []layout.Node
	for i, b := range bs {
		if i > 0 {
			if g := gapBetween(bs[i-1], b, false); g != nil {
				out = append(out, g)
			}
		}
		out = append(out, r.block(b)...)
	}
	return out
}

func gapBetween(prev, next Block, tight bool) layout.Node {
	switch {
	case next.Kind == Heading && next.Level <= 2:
		return space(28, 1)
	case next.Kind == Heading:
		return space(20, 1)
	case prev.Kind == Heading:
		return space(8, 0)
	case tight && (prev.Kind == Paragraph || next.Kind == List):
		return space(4, 0)
	}
	return space(12, 1)
}

func (r renderer) block(b Block) []layout.Node {
	switch b.Kind {
	case Heading:
		return r.heading(b)
	case Paragraph:
		return []layout.Node{r.text(b.Text, r.base())}
	case List:
		return []layout.Node{r.list(b, 0)}
	case Quote:
		return []layout.Node{r.blockQuote(b)}
	case Alert:
		return []layout.Node{r.alert(b)}
	case Code:
		return []layout.Node{r.code(b)}
	case Table:
		return []layout.Node{r.table(b)}
	case Rule:
		return []layout.Node{layout.Rule{Hairline: true}}
	case Image:
		return []layout.Node{r.image(b)}
	case HTML:
		if b.HTMLDetails {
			return []layout.Node{r.htmlDetails(b)}
		}
		return []layout.Node{r.text(b.Text, layout.TextStyle{Role: layout.TextSubtle, Font: r.o.MonoFont})}
	}
	return nil
}

// base is body text's style here.
func (r renderer) base() layout.TextStyle {
	var st layout.TextStyle
	if r.o.CodeFace {
		st.Role = layout.TextCode
	}
	if r.o.Graphical && r.o.TextPoints > 0 {
		st.Size = r.o.TextPoints
	}
	if r.quote {
		st.Color = layout.ColorSecondary
	}
	return st
}

// headingPoints are h1–h6's sizes in a window.
var headingPoints = [6]float64{28, 22, 18, 16, 14, 13}

func (r renderer) heading(b Block) []layout.Node {
	st := layout.TextStyle{Bold: true}
	lv := min(max(b.Level, 1), 6)
	if r.o.Graphical {
		st.Size = headingPoints[lv-1]
		if lv == 6 {
			st.Color = layout.ColorSecondary
		}
	} else {
		switch lv {
		case 1:
			st.Color, st.Underline = layout.ColorAccent, true
		case 2:
			st.Color = layout.ColorAccent
		case 6:
			st.Color = layout.ColorSecondary
		}
	}
	out := []layout.Node{layout.Col{
		NodeBase: layout.NodeBase{ID: r.o.ID + HeadingPrefix + b.Anchor, W: layout.Grow(1)},
		Children: []layout.Node{r.text(b.Text, st)},
	}}
	if lv <= 2 {
		out = append(out, space(6, 0), layout.Rule{Hairline: true})
	}
	return out
}

// text is inline text, wrapped, in base with each span's own emphasis. Link
// runs have their own targets, so a click opens the destination under it.
func (r renderer) text(in Inline, base layout.TextStyle) layout.Node {
	l := layout.Label{Wrap: true, Selectable: true, Style: base}
	for _, sp := range in.Spans {
		run := layout.Run{Text: sp.Text, Style: r.spanStyle(sp, base)}
		if sp.Link != "" && in.Links >= 0 && in.Links < len(r.linkTargets) && sp.LinkIndex < len(r.linkTargets[in.Links]) {
			run.ID = r.o.ID + LinkPrefix + strconv.Itoa(in.Links) + ":" + strconv.Itoa(sp.LinkIndex)
		}
		l.Runs = append(l.Runs, run)
	}
	if len(l.Runs) == 0 {
		l.Text = " "
	}
	var node layout.Node = l
	for _, ref := range in.Refs {
		node = layout.Col{NodeBase: layout.NodeBase{ID: r.o.ID + HeadingPrefix + ref, W: layout.Grow(1)}, Children: []layout.Node{node}}
	}
	return node
}

func (r renderer) spanStyle(sp Span, base layout.TextStyle) layout.TextStyle {
	st := base
	st.Bold = st.Bold || sp.Style&Bold != 0
	st.Italic = st.Italic || sp.Style&Italic != 0
	st.Strikethrough = sp.Style&Strike != 0
	if sp.Style&Subtle != 0 {
		st.Role = layout.TextSubtle
	}
	if sp.Style&Small != 0 && r.o.Graphical {
		st.Size = 10
	}
	p := r.o.Palette
	if sp.Style&Mono != 0 {
		st.Font = r.o.MonoFont
		if p != nil && sp.Style&Subtle == 0 {
			st.Fg, st.Bg = p.Syntax.String, p.CurrentLine
		}
	}
	if sp.Link != "" {
		st.Underline = true
		st.Color = layout.ColorAccent
		if p != nil {
			st.Fg = p.Accent
		}
	}
	return st
}

// bullets are list markers by depth.
var bullets = []string{"•", "◦", "▪"}

func (r renderer) list(b Block, depth int) layout.Node {
	width := 2
	if b.Ordered {
		width = len(strconv.Itoa(b.Start+len(b.Items)-1)) + 2
	}
	var rows []layout.Node
	for i, it := range b.Items {
		if i > 0 && !b.Tight {
			rows = append(rows, space(8, 1))
		}
		mark := bullets[depth%len(bullets)]
		markStyle := layout.TextStyle{Color: layout.ColorSecondary}
		if b.Ordered {
			mark = strconv.Itoa(b.Start+i) + "."
			markStyle = r.base()
		}
		if it.Task {
			mark = "☐"
			if it.Done {
				mark, markStyle = "☑", layout.TextStyle{Color: layout.ColorSuccess}
			}
		}
		var kids []layout.Node
		for k, c := range it.Blocks {
			if k > 0 {
				if g := gapBetween(it.Blocks[k-1], c, b.Tight); g != nil {
					kids = append(kids, g)
				}
			}
			if c.Kind == List {
				kids = append(kids, r.list(c, depth+1))
				continue
			}
			kids = append(kids, r.block(c)...)
		}
		if len(kids) == 0 {
			kids = []layout.Node{layout.Label{Text: " "}}
		}
		rows = append(rows, layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: []layout.Node{
			layout.Label{NodeBase: layout.NodeBase{W: layout.Fixed(width)}, Text: mark, Style: markStyle},
			layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: kids},
		}})
	}
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: rows}
}

func (r renderer) blockQuote(b Block) layout.Node {
	in := r
	in.quote = true
	var barColor color.Color
	if p := r.o.Palette; p != nil {
		barColor = p.ControlBorder
	}
	return r.sidePanel(in.blocks(b.Blocks), barColor)
}

func (r renderer) alert(b Block) layout.Node {
	role := alertRole(b.Alert)
	var barColor color.Color
	if p := r.o.Palette; p != nil {
		barColor = alertTint(p, b.Alert)
	}
	title := strings.ToLower(b.Alert)
	if title != "" {
		title = strings.ToUpper(title[:1]) + title[1:]
	}
	children := []layout.Node{
		// The side bar already marks the alert; the title says which.
		layout.Label{Text: title, Style: layout.TextStyle{Color: role, Bold: true}},
	}
	children = append(children, space(4, 0))
	children = append(children, r.blocks(b.Blocks)...)
	return r.sidePanel(children, barColor)
}

func (r renderer) sidePanel(children []layout.Node, barColor color.Color) layout.Node {
	bar := &layout.Spacer{NodeBase: layout.NodeBase{W: layout.Fixed(1), H: layout.Grow(1)}}
	if r.o.Graphical {
		bar.W = layout.Points(3)
	}
	if barColor != nil {
		bar = bar.WithBackground(barColor)
	}
	content := layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), PadLeft: pick(r.o.Graphical, 1, 0)}, Children: children}
	return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 1}, Children: []layout.Node{bar, content}}
}

func alertRole(kind string) layout.TextColor {
	switch kind {
	case "TIP":
		return layout.ColorSuccess
	case "IMPORTANT":
		return layout.ColorAccent
	case "WARNING":
		return layout.ColorWarning
	case "CAUTION":
		return layout.ColorDanger
	default:
		return layout.ColorInfo
	}
}

func alertTint(p *theme.Palette, kind string) color.Color {
	switch kind {
	case "TIP":
		return p.Success
	case "IMPORTANT":
		return p.Accent
	case "WARNING":
		return p.Warning
	case "CAUTION":
		return p.Danger
	default:
		return p.Info
	}
}

func (r renderer) htmlDetails(b Block) layout.Node {
	var barColor color.Color
	if p := r.o.Palette; p != nil {
		barColor = p.ControlBorder
	}
	body := r.text(b.Text, r.base())
	return r.sidePanel([]layout.Node{
		layout.Label{Wrap: true, Selectable: true, Runs: []layout.Run{{Text: b.Summary.Plain(), Style: layout.TextStyle{Bold: true}}}},
		space(4, 0),
		body,
	}, barColor)
}

func (r renderer) footnotes(notes []Footnote) []layout.Node {
	out := []layout.Node{layout.Label{Text: "Footnotes", Style: layout.TextStyle{Bold: true, Color: layout.ColorSecondary}}}
	for i, note := range notes {
		if i > 0 {
			out = append(out, space(6, 0))
		}
		body := r.blocks(note.Blocks)
		if len(body) == 0 {
			body = []layout.Node{layout.Label{Text: " "}}
		}
		out = append(out, layout.Col{NodeBase: layout.NodeBase{ID: r.o.ID + HeadingPrefix + "fn-" + strconv.Itoa(note.Index), W: layout.Grow(1)}, Children: []layout.Node{
			layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 1}, Children: []layout.Node{
				layout.Label{Text: "[" + strconv.Itoa(note.Index) + "]", Style: layout.TextStyle{Color: layout.ColorSecondary, Bold: true}},
				layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: body},
			}},
		}})
	}
	return out
}

func (r renderer) scrollBlock(b Block, child layout.Node, height layout.Size) layout.Node {
	line := strconv.Itoa(b.Line)
	offset := 0
	if r.o.OffsetX != nil {
		offset = max(r.o.OffsetX(b.Line), 0)
	}
	content := layout.Col{NodeBase: layout.NodeBase{ID: r.o.ID + BlockContentPrefix + line}, Children: []layout.Node{child}}
	return layout.Scroll{
		NodeBase: layout.NodeBase{ID: r.o.ID + BlockPrefix + line, W: layout.Grow(1), H: height},
		ScrollX:  true, OffsetX: offset, Child: content,
	}
}

func pick(graphical bool, window, terminal int) int {
	if graphical {
		return window
	}
	return terminal
}

func (r renderer) code(b Block) layout.Node {
	text := strings.Join(b.Lines, "\n")
	if r.o.Code != nil {
		text = r.o.Code(b.Lines, b.Spans)
	}
	if len(b.Lines) == 0 {
		text = " "
	}
	box := layout.Col{
		NodeBase: layout.NodeBase{Box: layout.Box{Round: true}},
		Children: []layout.Node{layout.Text{String: text}},
	}
	if p := r.o.Palette; p != nil {
		box.Box.Background = p.CurrentLine
	}
	if !r.o.Graphical {
		box.PadLeft, box.PadRight = 1, 1
	}
	height := max(len(b.Lines), 1)
	if r.o.Graphical {
		height += 2 // the rounded code box reserves its top and bottom border rows
	}
	return r.scrollBlock(b, box, layout.Fixed(height))
}

// table draws columns at their longest cell's width and lets the block's
// horizontal Scroll show one part of a wide table at a time.
func (r renderer) table(b Block) layout.Node {
	cols := tableCols(b)
	widths := make([]int, cols)
	measure := func(row []Inline) {
		for i, c := range row {
			widths[i] = max(widths[i], max(ansi.StringWidth(c.Plain()), 3))
		}
	}
	measure(b.Head)
	for _, row := range b.Rows {
		measure(row)
	}
	const gap = 2
	total := gap * (cols - 1)
	for _, w := range widths {
		total += w
	}
	build := func() layout.Node {
		line := func(row []Inline, head bool) layout.Node {
			cells := make([]layout.Node, cols)
			for i := range cols {
				in := Inline{Links: -1}
				if i < len(row) {
					in = row[i]
				}
				st := r.base()
				st.Bold = head
				a := AlignNone
				if i < len(b.Align) {
					a = b.Align[i]
				}
				w := layout.Fixed(widths[i])
				cells[i] = r.cell(in, st, a, w)
			}
			return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: gap}, Children: cells}
		}
		out := []layout.Node{line(b.Head, true), layout.Rule{Hairline: true}}
		for i, row := range b.Rows {
			if i > 0 && r.o.Graphical {
				out = append(out, layout.Rule{Hairline: true})
			}
			out = append(out, line(row, false))
		}
		return layout.Col{NodeBase: layout.NodeBase{W: layout.Fixed(total)}, Children: out}
	}
	return r.scrollBlock(b, build(), r.tableHeight(b))
}

// tableCols is how many columns table b has: its widest row's.
func tableCols(b Block) int {
	cols := len(b.Head)
	for _, row := range b.Rows {
		cols = max(cols, len(row))
	}
	return cols
}

// tableHeight is how tall table b is drawn: its header, rule and rows (a
// window: TablePoints, its rows a line and a hairline each).
func (r renderer) tableHeight(b Block) layout.Size {
	rows := len(b.Rows)
	switch {
	case !r.o.Graphical:
		return layout.Fixed(rows + 2)
	case r.o.LinePoints > 0:
		return layout.Points(TablePoints(b, r.o.LinePoints)).Cells(rows + 2)
	}
	return layout.Fixed(rows + 2 + max(rows-1, 0))
}

// measuredTable is a window's table in the body font: each column as wide
// as its widest cell as the window measures it (so a bold header never
// wraps), cells on one line, aligned as the delimiter row says, the rules
// running on under the gaps between columns.
func (r renderer) measuredTable(b Block, cols int) layout.Node {
	const gap = 2
	columns := make([]layout.Node, cols)
	for i := range cols {
		align := layout.AlignStart
		if i < len(b.Align) {
			switch b.Align[i] {
			case AlignCenter:
				align = layout.AlignCenter
			case AlignRight:
				align = layout.AlignEnd
			}
		}
		cell := func(row []Inline, head bool) layout.Node {
			in := Inline{Links: -1}
			if i < len(row) {
				in = row[i]
			}
			st := r.base()
			st.Bold = head
			n := oneLine(r.text(in, st))
			if i < cols-1 {
				n = padRight(n, gap)
			}
			// Its own width, placed in the column's: a column is as wide as
			// its widest cell, not as the room the table gets.
			return layout.Col{Align: align, Children: []layout.Node{n}}
		}
		// A hairline as wide as the column: it adds no width of its own.
		rule := layout.Col{NodeBase: layout.NodeBase{H: layout.Points(1).Cells(1), Box: layout.Box{Fill: layout.FillSeparator}}}
		kids := []layout.Node{cell(b.Head, true), rule}
		for k, row := range b.Rows {
			if k > 0 {
				kids = append(kids, rule)
			}
			kids = append(kids, cell(row, false))
		}
		columns[i] = layout.Col{Children: kids}
	}
	return layout.Row{Children: columns}
}

// oneLine is a cell's text unwrapped: its column takes its width.
func oneLine(n layout.Node) layout.Node {
	switch n := n.(type) {
	case layout.Label:
		n.Wrap = false
		return n
	case layout.Col:
		for i, c := range n.Children {
			n.Children[i] = oneLine(c)
		}
		return n
	}
	return n
}

// padRight is n with room after it (a gap between columns).
func padRight(n layout.Node, pad int) layout.Node {
	switch n := n.(type) {
	case layout.Label:
		n.PadRight = pad
		return n
	case layout.Col:
		n.PadRight = pad
		return n
	}
	return n
}

// DrawTable draws table block b alone, as Render does (a live editor draws
// it in place of its source): its columns at their longest cell's width,
// the header bold, each column aligned as its delimiter row says, cells'
// inline formatting, hairline rules, and a wide table clipped to the
// width it gets, scrolled by o.OffsetX. o.ID starts its node IDs. In a
// window, unless CodeFace, each column is as wide as the window measures
// its widest cell (cells on one line, a bold header never wrapped).
func DrawTable(b Block, o Options) layout.Node {
	r := renderer{o: o}
	if !o.Graphical || o.CodeFace {
		return r.table(b)
	}
	return r.scrollBlock(b, r.measuredTable(b, tableCols(b)), r.tableHeight(b))
}

// TablePoints is how tall DrawTable draws b in a window whose lines are
// linePoints tall: its header and rows, and a hairline under each but
// the last.
func TablePoints(b Block, linePoints float64) int {
	rows := len(b.Rows)
	return int(math.Ceil(float64(rows+1)*linePoints + float64(max(rows, 1))))
}

func (r renderer) cell(in Inline, st layout.TextStyle, a Align, w layout.Size) layout.Node {
	n := r.text(in, st)
	return alignCell(n, w, a)
}

func alignCell(n layout.Node, w layout.Size, a Align) layout.Node {
	switch n := n.(type) {
	case layout.Label:
		n.W = w
		switch a {
		case AlignCenter:
			n.Align = layout.AlignCenter
		case AlignRight:
			n.Align = layout.AlignEnd
		}
		return n
	case layout.Col:
		n.W = w
		for i, child := range n.Children {
			n.Children[i] = alignCell(child, layout.Grow(1), a)
		}
		return n
	default:
		return layout.Col{NodeBase: layout.NodeBase{W: w}, Children: []layout.Node{n}}
	}
}

// image draws a local picture in a window at its own size (as wide as the
// line, 360pt tall at most). Narrower than that, the line gets the picture
// at its ratio — the height follows the width — rather than the reserved
// natural height. A terminal, or a picture not loaded, shows its description.
func (r renderer) image(b Block) layout.Node {
	alt := b.Alt
	if alt == "" {
		alt = b.Src
	}
	var img image.Image
	if r.o.Graphical && r.o.Image != nil {
		img = r.o.Image(b.Src)
	}
	if img == nil || img.Bounds().Dx() <= 0 || img.Bounds().Dy() <= 0 {
		return layout.Label{Wrap: true, Runs: []layout.Run{
			{Text: "▣ ", Style: layout.TextStyle{Color: layout.ColorSecondary}},
			{Text: alt, Style: layout.TextStyle{Color: layout.ColorSecondary, Italic: true}},
		}}
	}
	return Picture(img, b.Alt, 1)
}

// pictureSize is img's natural size in a window: a point for each
// density pixels (1, or 2 for a picture drawn at twice its size for a
// sharp Retina screen), at most the widest line, and 360pt tall at most.
func pictureSize(img image.Image, density float64) (w, h float64) {
	if density <= 0 {
		density = 1
	}
	w, h = float64(img.Bounds().Dx())/density, float64(img.Bounds().Dy())/density
	if w > maxLinePoints {
		h *= maxLinePoints / w
		w = maxLinePoints
	}
	if h > maxImagePoints {
		w, h = w*maxImagePoints/h, maxImagePoints
	}
	return w, h
}

// Picture is a loaded picture in a window at its own size (pictureSize,
// density pixels a point); in a narrower column, at its ratio, the height
// following the width. alt is its tooltip and fallback text.
func Picture(img image.Image, alt string, density float64) layout.Node {
	w, h := pictureSize(img, density)
	natural := layout.Image{
		NodeBase: layout.NodeBase{W: layout.Points(int(w)), H: layout.Points(int(h)), Tooltip: alt},
		Source:   img, Text: alt, Fit: layout.ImageContain,
	}
	fitted := layout.Image{
		NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Auto().AtMost(int(maxImagePoints)), Tooltip: alt},
		Source:   img, Text: alt, Fit: layout.ImageContain, Aspect: true,
	}
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: []layout.Node{
		layout.Fit{Preferred: natural, Fallback: fitted, MinWidth: layout.Points(int(w))},
	}}
}

// PictureHeight is how tall Picture lays img out width points wide.
func PictureHeight(img image.Image, width, density float64) float64 {
	w, h := pictureSize(img, density)
	if width >= float64(int(w)) {
		return float64(int(h))
	}
	return min(width*float64(img.Bounds().Dy())/float64(img.Bounds().Dx()), maxImagePoints)
}
