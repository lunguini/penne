package markdown

import (
	"image"
	"strconv"
	"strings"

	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/syntax"
)

// ID suffixes of the nodes a click can act on, after Options.ID: a text
// with links ("link:" and its Doc.Links index) and a heading ("h:" and its
// anchor).
const (
	LinkPrefix    = "link:"
	HeadingPrefix = "h:"
)

// Options say how to draw a Doc.
type Options struct {
	Graphical bool           // a window: point sizes, images
	Palette   *theme.Palette // the appearance's colors
	// WidthPoints is the view's width in points in a window (0: unknown):
	// it caps a line's length and an image's width.
	WidthPoints float64
	// ID starts every node ID the tree records.
	ID string
	// Image is a local image, loaded ("": none yet, or none at all: its
	// description shows instead).
	Image func(src string) image.Image
	// Code draws a fenced block's lines with their highlight spans (nil:
	// plain text).
	Code func(lines []string, spans [][]syntax.Span) string
	// MonoFont is the family inline code is set in, in a window ("": the
	// body font).
	MonoFont string
}

// maxLinePoints is the widest a window sets text: wider panes center it.
const maxLinePoints = 760

// maxImagePoints is the tallest a picture is drawn.
const maxImagePoints = 360

// Render draws d: blocks top to bottom at the width they get, text
// wrapped by words.
func Render(d Doc, o Options) layout.Node {
	r := renderer{o: o}
	body := layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: r.blocks(d.Blocks, false)}
	if len(d.Blocks) == 0 {
		body.Children = []layout.Node{layout.Label{Text: "This document is empty.", Style: layout.TextStyle{Role: layout.TextSubtle}}}
	}
	var main layout.Node = body
	if o.Graphical && o.WidthPoints-2*marginPoints > maxLinePoints {
		body.W = layout.Points(maxLinePoints)
		main = layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: []layout.Node{grow(), body, grow()}}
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
	o     Options
	quote bool // inside a quote: text in the secondary color
}

// blocks draws bs with the space between them that their kinds want
// (tight: a tight list's items, no space between paragraphs).
func (r renderer) blocks(bs []Block, tight bool) []layout.Node {
	var out []layout.Node
	for i, b := range bs {
		if i > 0 {
			if g := gapBetween(bs[i-1], b, tight); g != nil {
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
	case Code:
		return []layout.Node{r.code(b)}
	case Table:
		return []layout.Node{r.table(b)}
	case Rule:
		return []layout.Node{layout.Rule{}}
	case Image:
		return []layout.Node{r.image(b)}
	case HTML:
		return []layout.Node{layout.Label{Text: strings.Join(b.Lines, "\n"), Style: layout.TextStyle{Role: layout.TextSubtle, Font: r.o.MonoFont}, Selectable: true}}
	}
	return nil
}

// base is body text's style here.
func (r renderer) base() layout.TextStyle {
	if r.quote {
		return layout.TextStyle{Color: layout.ColorSecondary}
	}
	return layout.TextStyle{}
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
		out = append(out, space(6, 0), layout.Rule{})
	}
	return out
}

// text is inline text, wrapped, in base with each span's own emphasis. A
// text with links is named, so a click on it can open them.
func (r renderer) text(in Inline, base layout.TextStyle) layout.Node {
	l := layout.Label{Wrap: true, Selectable: true, Style: base}
	if in.Links >= 0 {
		l.ID = r.o.ID + LinkPrefix + strconv.Itoa(in.Links)
	}
	for _, sp := range in.Spans {
		l.Runs = append(l.Runs, layout.Run{Text: sp.Text, Style: r.spanStyle(sp, base)})
	}
	if len(l.Runs) == 0 {
		l.Text = " "
	}
	return l
}

func (r renderer) spanStyle(sp Span, base layout.TextStyle) layout.TextStyle {
	st := base
	st.Bold = st.Bold || sp.Style&Bold != 0
	st.Italic = st.Italic || sp.Style&Italic != 0
	st.Strikethrough = sp.Style&Strike != 0
	p := r.o.Palette
	if sp.Style&Mono != 0 {
		st.Font = r.o.MonoFont
		if p != nil {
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
	bar := &layout.Spacer{NodeBase: layout.NodeBase{W: layout.Fixed(1), H: layout.Grow(1)}}
	if r.o.Graphical {
		bar.W = layout.Points(3)
	}
	if p := r.o.Palette; p != nil {
		bar = bar.WithBackground(p.ControlBorder)
	}
	return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 1}, Children: []layout.Node{
		bar,
		layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), PadLeft: pick(r.o.Graphical, 1, 0)}, Children: in.blocks(b.Blocks, false)},
	}}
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
		NodeBase: layout.NodeBase{W: layout.Grow(1), Box: layout.Box{Round: true}},
		Children: []layout.Node{layout.Text{String: text}},
	}
	if p := r.o.Palette; p != nil {
		box.Box.Background = p.CurrentLine
	}
	if !r.o.Graphical {
		box.PadLeft, box.PadRight = 1, 1
	}
	return box
}

// table draws columns that keep their place on every row: at their
// longest cell's width (within bounds) when the table fits, else sharing
// the width in those proportions, wrapping.
func (r renderer) table(b Block) layout.Node {
	cols := len(b.Head)
	for _, row := range b.Rows {
		cols = max(cols, len(row))
	}
	widths := make([]int, cols)
	measure := func(row []Inline) {
		for i, c := range row {
			widths[i] = max(widths[i], min(max(len([]rune(c.Plain())), 3), 40))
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
	build := func(fixed bool) layout.Node {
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
				w := layout.Grow(float64(widths[i]))
				if fixed {
					w = layout.Fixed(widths[i])
				}
				cells[i] = r.cell(in, st, a, w)
			}
			return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: gap}, Children: cells}
		}
		out := []layout.Node{line(b.Head, true), layout.Rule{}}
		for i, row := range b.Rows {
			if i > 0 && r.o.Graphical {
				out = append(out, layout.Rule{})
			}
			out = append(out, line(row, false))
		}
		w := layout.Grow(1)
		if fixed {
			w = layout.Fixed(total)
		}
		return layout.Col{NodeBase: layout.NodeBase{W: w}, Children: out}
	}
	return layout.Fit{Preferred: build(true), Fallback: build(false)}
}

func (r renderer) cell(in Inline, st layout.TextStyle, a Align, w layout.Size) layout.Node {
	l := r.text(in, st).(layout.Label)
	if a == AlignNone || a == AlignLeft {
		l.W = w
		return l
	}
	l.Wrap, l.Truncate = false, true
	kids := []layout.Node{grow(), l}
	if a == AlignCenter {
		kids = append(kids, grow())
	}
	return layout.Row{NodeBase: layout.NodeBase{W: w}, Children: kids}
}

// image draws a local picture in a window at its own size, narrowed to
// the line; a terminal, or a picture not loaded, shows its description.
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
	w, h := float64(img.Bounds().Dx()), float64(img.Bounds().Dy())
	room := float64(maxLinePoints)
	if r.o.WidthPoints > 0 {
		room = min(room, r.o.WidthPoints-2*marginPoints)
	}
	if room > 0 && w > room {
		w, h = room, h*room/w
	}
	if h > maxImagePoints {
		w, h = w*maxImagePoints/h, maxImagePoints
	}
	return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: []layout.Node{
		layout.Image{NodeBase: layout.NodeBase{W: layout.Points(int(w)), H: layout.Points(int(h)), Tooltip: b.Alt}, Source: img, Text: alt, Fit: layout.ImageContain},
		grow(),
	}}
}
