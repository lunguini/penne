package livemd

import (
	"sort"
	"strings"

	"github.com/lunguini/penne/internal/markdown"
	"github.com/lunguini/penne/internal/syntax"
)

// Doc is a Markdown source as a live editor shows it: one Line per source
// line, in order. Targets are the link destinations Run.Link indexes.
type Doc struct {
	Lines    []Line
	Targets  []string
	headings []markdown.Block
	starts   []int  // each source line's first byte
	size     int    // the source's length
	blank    []bool // which source lines are blank: a blank line is never a heading
}

// Heading is the line of the heading an "#anchor" link names. Headings
// come from the parsed document's shared heading list.
func (d *Doc) Heading(anchor string) (int, bool) {
	slug := markdown.Slug(anchor)
	for _, heading := range d.headings {
		if heading.Anchor != "" && (heading.Anchor == anchor || heading.Anchor == slug) {
			return heading.Line, true
		}
	}
	return 0, false
}

// Line is one source line: what it is, and where its styled runs and
// markers are, as bytes into the line.
type Line struct {
	Level  int    // a heading's level, 1–6 (0: not a heading)
	Anchor string // a heading's slug, as a "#anchor" link names it
	Quote  int    // blockquote nesting around the line (0: none)
	Code   bool   // inside a code block, fenced or indented
	Bullet bool   // a list item's marker line: a bullet or a number
	Task   bool   // a task item's marker line; Done: ticked; Box: its [ ] or [x]
	Done   bool
	Box    [2]int
	Plain  bool // a table or HTML: shown as written
	// Src and Alt are the picture a line that is only a picture shows
	// (an image block's first line); the line is then one MarkImage.
	Src, Alt string
	// Diagram is the diagram a mermaid fence's last line shows under it.
	Diagram Diagram
	// Table is the table a table's last line closes (nil: none); its
	// first line is Table.Line.
	Table *markdown.Block

	Spans []syntax.Span // a code line's highlighting, in the line's bytes
	Runs  []Run         // styled runs, sorted
	Marks []Mark        // markers, sorted and not overlapping
}

// Diagram is a mermaid fence's diagram: Source, its text between the
// fences ("": none), and From, the fence's first line.
type Diagram struct {
	From   int
	Source string
}

// Run is styled source: bytes [Start, End) of the line in Style, within
// Targets[Link] (-1: no link).
type Run struct {
	Start, End int
	Style      markdown.Style
	Link       int
}

// Mark is a marker: bytes [Start, End) of the line a live editor hides or
// draws as a glyph off the caret's line. Marks of one span share Group.
type Mark struct {
	Start, End int
	Kind       markdown.MarkKind
	Group      int
}

// New maps src, parsed, onto its lines.
func New(src string, d markdown.Doc) *Doc {
	starts := []int{0}
	for i := 0; i < len(src); i++ {
		if src[i] == '\n' {
			starts = append(starts, i+1)
		}
	}
	lineAt := func(off int) int { return sort.SearchInts(starts, off+1) - 1 }
	lineEnd := func(line int) int {
		if line+1 < len(starts) {
			return starts[line+1] - 1
		}
		return len(src)
	}
	out := &Doc{Lines: make([]Line, len(starts)), Targets: d.Targets, headings: d.Headings(), starts: starts, size: len(src)}
	for _, r := range d.Runs {
		for line := lineAt(r.Start); line < len(out.Lines) && starts[line] < r.End; line++ {
			a, z := max(r.Start, starts[line]), min(r.End, lineEnd(line))
			if a < z {
				l := &out.Lines[line]
				l.Runs = append(l.Runs, Run{Start: a - starts[line], End: z - starts[line], Style: r.Style, Link: r.Link})
			}
		}
	}
	for _, m := range d.Marks {
		line := lineAt(m.Start)
		if line < len(out.Lines) && m.End <= lineEnd(line) {
			l := &out.Lines[line]
			l.Marks = append(l.Marks, Mark{Start: m.Start - starts[line], End: m.End - starts[line], Kind: m.Kind, Group: m.Group})
		}
	}
	out.blank = blankLines(src, starts)
	out.context(d.Blocks, 0)
	for i := range d.Footnotes {
		out.context(d.Footnotes[i].Blocks, 0)
	}
	for i := range out.Lines {
		l := &out.Lines[i]
		sort.SliceStable(l.Runs, func(a, b int) bool { return l.Runs[a].Start < l.Runs[b].Start })
		sort.SliceStable(l.Marks, func(a, b int) bool { return l.Marks[a].Start < l.Marks[b].Start })
	}
	return out
}

// blankLines is which of src's lines are blank.
func blankLines(src string, starts []int) []bool {
	out := make([]bool, len(starts))
	for i, start := range starts {
		end := len(src)
		if i+1 < len(starts) {
			end = starts[i+1] - 1
		}
		out[i] = strings.TrimSpace(src[start:end]) == ""
	}
	return out
}

// lineLen is line i's length in bytes, without its newline.
func (d *Doc) lineLen(i int) int {
	end := d.size
	if i+1 < len(d.starts) {
		end = d.starts[i+1] - 1
	}
	return end - d.starts[i]
}

// blank reports whether line i has nothing but whitespace.
func (d *Doc) blankLine(i int) bool { return i >= 0 && i < len(d.blank) && d.blank[i] }

// context marks what each block's lines are: headings, quotes, code, list
// items, and lines shown as written.
func (d *Doc) context(bs []markdown.Block, quote int) {
	for i := range bs {
		b := &bs[i]
		switch b.Kind {
		case markdown.Heading:
			for line := b.Line; line < b.End && line < len(d.Lines); line++ {
				if !d.blankLine(line) {
					d.Lines[line].Level, d.Lines[line].Anchor = b.Level, b.Anchor
				}
			}
		case markdown.Quote, markdown.Alert:
			for line := b.Line; line < b.End && line < len(d.Lines); line++ {
				d.Lines[line].Quote = quote + 1
			}
			d.context(b.Blocks, quote+1)
			continue
		case markdown.Code:
			end := d.lastLine(b.Line, b.End)
			for k, off := range b.Offsets {
				line := b.Line + k
				if b.Fenced {
					line = b.Line + 1 + k
				}
				if line >= end || line >= len(d.Lines) || k >= len(b.Spans) {
					continue
				}
				shift := off - d.starts[line]
				l := &d.Lines[line]
				l.Code = true
				for _, sp := range b.Spans[k] {
					l.Spans = append(l.Spans, syntax.Span{Start: sp.Start + shift, End: sp.End + shift, Kind: sp.Kind})
				}
			}
			for line := b.Line; line < end && line < len(d.Lines); line++ {
				d.Lines[line].Code = true
			}
			if b.Fenced && strings.EqualFold(b.Lang, "mermaid") && end <= len(d.Lines) {
				var src strings.Builder
				for _, l := range b.Lines {
					src.WriteString(l)
					src.WriteByte('\n')
				}
				d.Lines[end-1].Diagram = Diagram{From: b.Line, Source: src.String()}
			}
		case markdown.Image:
			if b.Line < len(d.Lines) && b.Src != "" {
				l := &d.Lines[b.Line]
				l.Src, l.Alt = b.Src, b.Alt
				l.Runs = nil
				l.Marks = []Mark{{Start: 0, End: d.lineLen(b.Line), Kind: markdown.MarkImage}}
			}
		case markdown.Table, markdown.HTML:
			end := d.lastLine(b.Line, b.End)
			for line := b.Line; line < end && line < len(d.Lines); line++ {
				d.Lines[line].Plain = true
			}
			if b.Kind == markdown.Table && end <= len(d.Lines) {
				d.Lines[end-1].Table = b
			}
		case markdown.List:
			for j := range b.Items {
				it := &b.Items[j]
				d.context(it.Blocks, quote)
				line := b.End
				for k := range it.Blocks {
					if c := &it.Blocks[k]; c.Line < line {
						line = c.Line
					}
				}
				if line >= len(d.Lines) {
					continue
				}
				l := &d.Lines[line]
				l.Bullet = true
				if !it.Task {
					continue
				}
				l.Task, l.Done = true, it.Done
				for _, m := range l.Marks {
					if m.Kind == markdown.MarkTask {
						l.Box = [2]int{m.Start, m.End}
					}
				}
			}
			continue
		}
		d.context(b.Blocks, quote)
	}
}

// lastLine is the end of a block on lines [from, end): without the blank
// lines it runs through after it.
func (d *Doc) lastLine(from, end int) int {
	for end > from+1 && d.blankLine(end-1) {
		end--
	}
	return end
}

// Splice keeps the lines aligned with an edit until the next parse: lines
// [from, to] of the old text became lines new ones, shown as written.
func (d *Doc) Splice(from, to, lines int) {
	if from < 0 || from >= len(d.Lines) {
		return
	}
	to = min(max(to, from-1), len(d.Lines)-1)
	out := make([]Line, 0, len(d.Lines)-(to-from+1)+lines)
	out = append(out, d.Lines[:from]...)
	out = append(out, make([]Line, lines)...)
	out = append(out, d.Lines[to+1:]...)
	blank := append(blankOf(d.blank, 0, from), make([]bool, lines)...)
	blank = append(blank, blankOf(d.blank, to+1, len(d.blank))...)
	starts := make([]int, len(blank))
	d.blank, d.Lines, d.starts = blank, out, starts
}

// spanReach is how many lines around the caret a span crossing lines is
// looked for in: within its paragraph, which a blank line ends.
const spanReach = 64

// spansAround is the groups of the spans that cross lines and hold the
// primary caret: their marks run from before it to after it.
func (c Carets) spansAround(d *Doc) map[int]bool {
	if c.Line < 0 || c.Line >= len(d.Lines) || d.blankLine(c.Line) {
		return nil
	}
	type at struct{ line, col int }
	less := func(a, b at) bool { return a.line < b.line || a.line == b.line && a.col < b.col }
	first, last := map[int]at{}, map[int]at{}
	from, to := c.Line, c.Line
	for from > 0 && c.Line-from < spanReach && !d.blankLine(from-1) {
		from--
	}
	for to+1 < len(d.Lines) && to-c.Line < spanReach && !d.blankLine(to+1) {
		to++
	}
	for line := from; line <= to; line++ {
		for _, m := range d.Lines[line].Marks {
			if m.Group == 0 {
				continue
			}
			if a, ok := first[m.Group]; !ok || less(at{line, m.Start}, a) {
				first[m.Group] = at{line, m.Start}
			}
			if z, ok := last[m.Group]; !ok || less(z, at{line, m.End}) {
				last[m.Group] = at{line, m.End}
			}
		}
	}
	caret := at{c.Line, c.Col}
	var out map[int]bool
	for g, a := range first {
		z := last[g]
		if a.line != z.line && !less(caret, a) && !less(z, caret) {
			if out == nil {
				out = map[int]bool{}
			}
			out[g] = true
		}
	}
	return out
}

// blankOf is blank[a:b], safe at the edges.
func blankOf(blank []bool, a, b int) []bool {
	a, b = min(max(a, 0), len(blank)), min(max(b, 0), len(blank))
	return blank[a:b]
}

// Carets is which markers show as written. A line's own markers (a
// heading's #, a bullet, a quote bar, a fence) show on the primary
// caret's line. A span's (emphasis, a link's brackets and destination, a
// code span's backticks) show while a cursor touches it (its bytes, ends
// included) and, for a link, while the pointer is over it (Hover, when
// Hovering), so each cursor sees what it edits and the
// rest of the line stays rendered. Extra is the other cursors, by line. A
// span that crosses lines (emphasis or a link wrapped in its paragraph)
// shows all its markers while the primary caret (Line, Col) is inside it.
type Carets struct {
	Line, Col int
	Extra     map[int][]int
	Hovering  bool
	Hover     [2]int // the pointer's line and column
}

// Revealer is the rule as a Display takes it.
func (c Carets) Revealer(d *Doc) func(line int, m Mark) bool {
	// The spans around the caret are looked for, and revealed, within
	// spanReach of its line: found once, and only for a line there (a view
	// asks for every row it draws).
	var around map[int]bool
	found := false
	return func(line int, m Mark) bool {
		if m.Group == 0 {
			if line == c.Line {
				return true
			}
			for _, col := range c.Extra[line] {
				if col >= m.Start && col <= m.End {
					return true
				}
			}
			return false
		}
		if !found && line >= c.Line-spanReach && line <= c.Line+spanReach {
			around, found = c.spansAround(d), true
		}
		if around[m.Group] {
			return true
		}
		if line < 0 || line >= len(d.Lines) {
			return false
		}
		// The span's extent on this line: from its first marker to its last.
		from, to := m.Start, m.End
		link := false
		for _, o := range d.Lines[line].Marks {
			if o.Group == m.Group {
				from, to = min(from, o.Start), max(to, o.End)
				link = link || o.Kind == markdown.MarkLink
			}
		}
		in := func(col int) bool { return col >= from && col <= to }
		if line == c.Line && in(c.Col) {
			return true
		}
		if link && c.Hovering && line == c.Hover[0] && c.Hover[1] >= from && c.Hover[1] < to {
			return true
		}
		for _, col := range c.Extra[line] {
			if in(col) {
				return true
			}
		}
		return false
	}
}

// Shown is a marker drawn as a glyph: its source bytes (Mark) and the
// display bytes [From, To) the glyph takes.
type Shown struct {
	Mark
	From, To int
}

// Display is a line as shown: its text with the hidden markers gone or
// replaced by glyphs, and the source byte of each of its bytes (ToSrc; one
// longer than Text, ending at the line's end). Marks lists the glyphs.
type Display struct {
	Text  string
	ToSrc []int
	Marks []Shown
	// Inserts are the display bytes of text shown that is not in the
	// source at all (Inserted: inlay hints).
	Inserts [][2]int

	hidden []span // every marker not shown as written, in source and display bytes
}

type span struct{ srcStart, srcEnd, dispStart, dispEnd int }

// Display is line i, whose source is src, as shown: reveal true keeps a
// marker as written; else it becomes glyph's text ("" hides it). Marks
// past the text (an edit since the parse) are ignored: the line shows as
// written until the next parse lands.
func (d *Doc) Display(i int, src string, reveal func(Mark) bool, glyph func(Mark) string) Display {
	out := Display{ToSrc: make([]int, 0, len(src)+1)}
	if i < 0 || i >= len(d.Lines) {
		return out
	}
	var text []byte
	write := func(seg string, at int) { // seg is the source from byte at
		text = append(text, seg...)
		for k := range len(seg) {
			out.ToSrc = append(out.ToSrc, at+k)
		}
	}
	pos := 0
	for _, m := range d.Lines[i].Marks {
		if m.Start < pos || m.End <= m.Start || m.End > len(src) {
			continue
		}
		write(src[pos:m.Start], pos)
		if reveal(m) {
			write(src[m.Start:m.End], m.Start)
		} else {
			g := glyph(m)
			out.hidden = append(out.hidden, span{m.Start, m.End, len(text), len(text) + len(g)})
			if g != "" {
				out.Marks = append(out.Marks, Shown{Mark: m, From: len(text), To: len(text) + len(g)})
				write(g, m.End)
			}
		}
		pos = m.End
	}
	write(src[pos:], pos)
	out.ToSrc = append(out.ToSrc, len(src))
	out.Text = string(text)
	return out
}

// Disp is the display byte of source byte src: a position inside a hidden
// marker maps to the marker's start, its end to after its glyph.
func (dl Display) Disp(src int) int {
	shift := 0
	for _, h := range dl.hidden {
		if h.srcStart == h.srcEnd && src == h.srcStart {
			break // an insertion here: the position shows before it
		}
		if src >= h.srcEnd {
			shift += (h.srcEnd - h.srcStart) - (h.dispEnd - h.dispStart)
			continue
		}
		if src > h.srcStart {
			return h.dispStart
		}
		break
	}
	return min(max(src-shift, 0), len(dl.Text))
}

// DispEnd is Disp for the end of a range: a position inside a hidden
// marker is after its glyph, so a selection touching a marker covers it.
func (dl Display) DispEnd(src int) int {
	for _, h := range dl.hidden {
		if src > h.srcStart && src < h.srcEnd {
			return h.dispEnd
		}
	}
	return dl.Disp(src)
}

// Insert is text shown before source byte At that is not part of the
// source (an inlay hint).
type Insert struct {
	At   int
	Text string
}

// Inserted is src shown with ins (sorted by At, each within src) put in:
// an insertion's bytes map to its byte, so a click on it lands there, and
// a position at its byte shows before it, so a caret there sits before it
// and typing pushes it on.
func Inserted(src string, ins []Insert) Display {
	out := Display{ToSrc: make([]int, 0, len(src)+1)}
	var text []byte
	pos := 0
	for _, in := range ins {
		if in.At < pos || in.At > len(src) || in.Text == "" {
			continue
		}
		for k := pos; k < in.At; k++ {
			out.ToSrc = append(out.ToSrc, k)
		}
		text = append(text, src[pos:in.At]...)
		start := len(text)
		text = append(text, in.Text...)
		for range len(in.Text) {
			out.ToSrc = append(out.ToSrc, in.At)
		}
		out.hidden = append(out.hidden, span{in.At, in.At, start, len(text)})
		out.Inserts = append(out.Inserts, [2]int{start, len(text)})
		pos = in.At
	}
	for k := pos; k <= len(src); k++ {
		out.ToSrc = append(out.ToSrc, k)
	}
	out.Text = string(append(text, src[pos:]...))
	return out
}

// Plain is src shown as written.
func Plain(src string) Display {
	d := Display{Text: src, ToSrc: make([]int, len(src)+1)}
	for i := range d.ToSrc {
		d.ToSrc[i] = i
	}
	return d
}

// Src is the source byte of display byte disp: exact for the line's own
// bytes; a glyph's are its marker's end, so a click on a hidden marker
// lands after it.
func (dl Display) Src(disp int) int {
	if disp < 0 {
		return 0
	}
	if disp >= len(dl.ToSrc) {
		return dl.ToSrc[len(dl.ToSrc)-1]
	}
	return dl.ToSrc[disp]
}
