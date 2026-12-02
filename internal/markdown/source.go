package markdown

import (
	"bytes"
	"regexp"
	"strings"

	gast "github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension/ast"
)

// The source map: where a document's styled runs and markers are in the
// text it was parsed from. goldmark keeps byte segments for the leaves of
// its inline trees (text, raw HTML); the delimiters around them are the
// gaps between leaves, and which containers open or close there follows
// from the two leaves' ancestries.

// srcLeaf is one leaf of an inline block: its bytes (start < 0 for a node
// goldmark gives no segment, placed from the gap around it), its style,
// its link, and the marker containers around it, outermost first.
type srcLeaf struct {
	start, end   int
	style        Style
	link         int
	chain        []gast.Node
	unpositioned gast.Node // a task box, an autolink or a footnote mark
}

// srcInline records n's inline content as runs and markers.
func (p *parser) srcInline(n gast.Node) {
	var leaves []srcLeaf
	var walk func(n gast.Node, st Style, link int, chain []gast.Node)
	walk = func(n gast.Node, st Style, link int, chain []gast.Node) {
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			switch c := c.(type) {
			case *gast.Text:
				leaves = append(leaves, srcLeaf{start: c.Segment.Start, end: c.Segment.Stop, style: st, link: link, chain: chain})
			case *gast.CodeSpan:
				walk(c, st|Mono, link, append(chain, c))
			case *gast.Emphasis:
				e := Italic
				if c.Level >= 2 {
					e = Bold
				}
				walk(c, st|e, link, append(chain, c))
			case *ast.Strikethrough:
				walk(c, st|Strike, link, append(chain, c))
			case *gast.Link:
				walk(c, st, p.link(string(c.Destination)), append(chain, c))
			case *gast.Image:
				walk(c, st, link, append(chain, c))
			case *gast.AutoLink:
				leaves = append(leaves, srcLeaf{start: -1, style: st, link: p.link(string(c.URL(p.src))), unpositioned: c})
			case *ast.TaskCheckBox, *ast.FootnoteLink:
				leaves = append(leaves, srcLeaf{start: -1, style: st | Small, link: link, unpositioned: c})
			case *ast.FootnoteBacklink:
				// Added by the extension; the source has no bytes for it.
			case *gast.RawHTML:
				for i := range c.Segments.Len() {
					seg := c.Segments.At(i)
					leaves = append(leaves, srcLeaf{start: seg.Start, end: seg.Stop, style: st | Subtle | Mono, link: link, chain: chain})
				}
			default:
				walk(c, st, link, chain)
			}
		}
	}
	walk(n, 0, -1, nil)
	// Between two positioned leaves lie the closing markers of the
	// containers the first is in and the second is not, then the opening
	// markers of the reverse, then whatever a node without a segment takes.
	// The block's first text opens its containers right before it.
	for _, l := range leaves {
		if l.start >= 0 {
			at := l.start
			for k := len(l.chain) - 1; k >= 0; k-- { // innermost first, from the end
				n := p.openWidthBefore(l.chain[k], at)
				at -= n
				p.mark(at, at+n, l.chain[k])
			}
			break
		}
	}
	var pending []srcLeaf // unpositioned leaves awaiting their gap
	for i := 0; i < len(leaves); i++ {
		l := leaves[i]
		if l.start < 0 {
			continue // placed by the positioned leaf before it
		}
		if l.end > l.start {
			p.runs = append(p.runs, SrcRun{Start: l.start, End: l.end, Style: l.style, Link: l.link})
		}
		next := -1
		pending = pending[:0] // leaves without a segment between this one and the next positioned
		for j := i + 1; j < len(leaves); j++ {
			if leaves[j].start >= 0 {
				next = j
				break
			}
			pending = append(pending, leaves[j])
		}
		end := l.end
		if next >= 0 {
			end = leaves[next].start
		}
		common := 0
		if next >= 0 {
			for common < len(l.chain) && common < len(leaves[next].chain) && l.chain[common] == leaves[next].chain[common] {
				common++
			}
		}
		pos := l.end
		for k := len(l.chain) - 1; k >= common; k-- { // innermost first
			n := p.closingLen(l.chain[k], pos)
			p.mark(pos, pos+n, l.chain[k])
			pos += n
		}
		if next >= 0 {
			pos = p.openMarks(leaves[next].chain[common:], pos, end)
		}
		p.place(pending, pos, end)
	}
}

// openMarks records the opening markers of opens (outermost first) within
// [pos, end) and returns where they end. Delimiters hold no whitespace: a
// gap without any is all markers, opened from the start (***a*** pairs its
// outer and inner runs as written); one with some has a line break in its
// middle, so the markers hug the next leaf.
func (p *parser) openMarks(opens []gast.Node, pos, end int) int {
	all := true
	for i := pos; i < end; i++ {
		if c := p.src[i]; c == ' ' || c == '\t' || c == '\n' {
			all = false
			break
		}
	}
	if all {
		for _, o := range opens {
			n := p.openWidthAt(o, pos)
			p.mark(pos, pos+n, o)
			pos += n
		}
		return pos
	}
	at := end
	for k := len(opens) - 1; k >= 0; k-- { // innermost first, from the end
		n := p.openWidthBefore(opens[k], at)
		at -= n
		p.mark(at, at+n, opens[k])
	}
	return at
}

// place gives unpositioned leaves their bytes within [pos, end): a task
// box its [ ] or [x], an autolink the whole gap, a footnote mark the rest.
func (p *parser) place(pending []srcLeaf, pos, end int) {
	for _, l := range pending {
		switch l.unpositioned.(type) {
		case *ast.TaskCheckBox:
			line := p.lineAt(pos)
			loc := ListMarker.FindSubmatchIndex(p.line(line))
			if loc != nil && loc[12] >= 0 {
				box := p.starts[line] + loc[12]
				if box >= pos && box+3 <= end {
					p.mark(box, box+3, l.unpositioned)
				}
			}
		case *gast.AutoLink:
			if end > pos {
				p.runs = append(p.runs, SrcRun{Start: pos, End: end, Style: l.style, Link: l.link})
				pos = end
			}
		case *ast.FootnoteLink:
			if end > pos && p.src[pos] == '[' {
				p.runs = append(p.runs, SrcRun{Start: pos, End: end, Style: l.style, Link: l.link})
				pos = end
			}
		}
	}
}

// mark records a marker of kind and group for n's bytes [start, end).
func (p *parser) mark(start, end int, n gast.Node) {
	if end <= start {
		return
	}
	g, ok := p.groups[n]
	if !ok {
		g = len(p.groups) + 1
		p.groups[n] = g
	}
	k := MarkEmphasis
	switch n.(type) {
	case *ast.Strikethrough:
		k = MarkStrike
	case *gast.CodeSpan:
		k = MarkCode
	case *gast.Link:
		k = MarkLink
	case *gast.Image:
		k = MarkImage
	case *ast.TaskCheckBox:
		k = MarkTask
	}
	p.marks = append(p.marks, SrcMark{Start: start, End: end, Kind: k, Group: g})
}

// closingLen is the bytes of n's closing delimiter at.
func (p *parser) closingLen(n gast.Node, at int) int {
	switch n := n.(type) {
	case *gast.Emphasis:
		return min(p.runLen(at, "*_"), n.Level)
	case *ast.Strikethrough:
		return p.runLen(at, "~")
	case *gast.CodeSpan:
		return p.runLen(at, "`")
	case *gast.Link, *gast.Image:
		return p.linkCloseLen(at)
	}
	return 0
}

// openWidthAt is the bytes of n's opening delimiter at, when the text
// agrees (0: it does not).
func (p *parser) openWidthAt(n gast.Node, at int) int {
	switch n := n.(type) {
	case *gast.Emphasis:
		if p.runLen(at, "*_") >= n.Level {
			return n.Level
		}
	case *ast.Strikethrough:
		if p.isRun(at, at+2, "~") {
			return 2
		}
	case *gast.CodeSpan:
		return p.runLen(at, "`")
	case *gast.Image:
		if string(p.src[at:at+2]) == "![" {
			return 2
		}
	case *gast.Link:
		if p.src[at] == '[' {
			return 1
		}
	}
	return 0
}

// openWidthBefore is the bytes of n's opening delimiter ending at end,
// when the text agrees (0: it does not).
func (p *parser) openWidthBefore(n gast.Node, end int) int {
	w := p.openingWidth(n)
	switch n.(type) {
	case *gast.CodeSpan:
		w = 0
		for end-w-1 >= 0 && p.src[end-w-1] == '`' {
			w++
		}
		return w
	case *gast.Image:
		if end >= 2 && string(p.src[end-2:end]) == "![" {
			return 2
		}
		return 0
	case *gast.Link:
		if end >= 1 && p.src[end-1] == '[' && (end < 2 || p.src[end-2] != '!') {
			return 1
		}
		return 0
	}
	if p.isRun(end-w, end, "*_~") {
		return w
	}
	return 0
}

// openingWidth is n's opening delimiter's fixed width.
func (p *parser) openingWidth(n gast.Node) int {
	switch n := n.(type) {
	case *gast.Emphasis:
		return n.Level
	case *ast.Strikethrough:
		return 2
	case *gast.CodeSpan:
		return 1
	case *gast.Image:
		return 2
	case *gast.Link:
		return 1
	}
	return 0
}

// runLen is the length of the run of chars at.
func (p *parser) runLen(at int, chars string) int {
	n := 0
	for at+n < len(p.src) && strings.IndexByte(chars, p.src[at+n]) >= 0 {
		n++
	}
	return n
}

func (p *parser) isRun(a, b int, chars string) bool {
	if a < 0 || b > len(p.src) || a >= b {
		return false
	}
	return p.runLen(a, chars) >= b-a
}

// linkCloseLen is the bytes of a link's `](destination "title")` at.
func (p *parser) linkCloseLen(at int) int {
	if at+1 >= len(p.src) || p.src[at] != ']' || p.src[at+1] != '(' {
		return 0
	}
	depth, quote := 0, byte(0)
	for i := at + 1; i < len(p.src); i++ {
		c := p.src[i]
		switch {
		case quote != 0:
			switch c {
			case '\\':
				i++
			case quote:
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			depth--
			if depth == 0 {
				return i + 1 - at
			}
		case c == '\n':
			return 0
		}
	}
	return 0
}

var (
	atxPrefix = regexp.MustCompile(`^ {0,3}#{1,6}(?:[ \t]+|$)`)
	atxClose  = regexp.MustCompile(`[ \t]+#+[ \t]*$`)
	setext    = regexp.MustCompile(`^ {0,3}(?:=+|-+)[ \t]*$`)
	fenceLine = regexp.MustCompile("^ {0,3}(?:`{3,}|~{3,})[ \t]*$")
	openFence = regexp.MustCompile("^(?: {0,3}> ?)* {0,3}(`{3,}|~{3,})")
	// ListMarker matches the marker and optional task box on a Markdown list item.
	ListMarker  = regexp.MustCompile(`^( {0,3})(?:([-*+])|(\d{1,9})([.)]))([ \t]+)(\[[ xX]\](?:[ \t]+|$))?`)
	quoteMark   = regexp.MustCompile(`^ {0,3}>`)
	quotePrefix = regexp.MustCompile(`^(?: {0,3}> ?)+`)
	rule        = regexp.MustCompile(`^ {0,3}(?:(?:\*[ \t]*){3,}|(?:_[ \t]*){3,}|(?:-[ \t]*){3,})$`)
)

// FenceInfoStart returns where an unquoted opening fence's info string
// starts. A false result means line does not start a bare fenced block.
func FenceInfoStart(line string) (int, bool) {
	if quotePrefix.MatchString(line) {
		return 0, false
	}
	match := openFence.FindStringSubmatchIndex(line)
	if match == nil {
		return 0, false
	}
	return match[3], true
}

// FencedCodeAt reports whether line is inside a fenced block opened on an
// earlier line, including its closing fence. It uses the parser's fence
// rules for indentation and blockquote prefixes.
func FencedCodeAt(src string, line int) bool {
	lines := strings.Split(src, "\n")
	if line <= 0 || line >= len(lines) {
		return false
	}
	var open byte
	openN, openQuotes := 0, 0
	for i := 0; i < line; i++ {
		line := []byte(lines[i])
		prefixEnd, quotes := 0, 0
		if prefix := quotePrefix.FindIndex(line); prefix != nil {
			prefixEnd = prefix[1]
			quotes = bytes.Count(line[:prefixEnd], []byte(">"))
		}
		rest := line[prefixEnd:]
		if open != 0 {
			if quotes == openQuotes && fenceLine.Match(rest) {
				match := openFence.FindSubmatchIndex(rest)
				if match != nil && rest[match[2]] == open && match[3]-match[2] >= openN {
					open, openN = 0, 0
				}
			}
			continue
		}
		match := openFence.FindSubmatchIndex(line)
		if match == nil {
			continue
		}
		marker := line[match[2]:match[3]]
		if marker[0] == '`' && bytes.IndexByte(line[match[3]:], '`') >= 0 {
			continue
		}
		open, openN, openQuotes = marker[0], len(marker), quotes
	}
	return open != 0
}

// headingMarks records a heading's # prefix, its closing #'s, or the line
// underlining a setext heading.
func (p *parser) headingMarks(n gast.Node, line int) {
	l := p.line(line)
	if len(l) == 0 {
		return
	}
	start := p.starts[line]
	if m := atxPrefix.Find(l); m != nil {
		p.marks = append(p.marks, SrcMark{Start: start, End: start + len(m), Kind: MarkHeading})
		if m := atxClose.Find(l); m != nil {
			p.marks = append(p.marks, SrcMark{Start: start + len(l) - len(m), End: start + len(l), Kind: MarkHeading})
		}
		return
	}
	under := line + n.Lines().Len()
	if l := p.line(under); len(l) > 0 && setext.Match(l) {
		p.marks = append(p.marks, SrcMark{Start: p.starts[under], End: p.starts[under] + len(l), Kind: MarkHeading})
	}
}

// fenceMarks records a fenced block's opening fence line, from after any
// blockquote markers before it (the quote's own marks).
func (p *parser) fenceMarks(b Block) {
	p.fenceLine(b.Line, false)
}

// fenceLine marks line as a fence when it is one: an opening fence may
// carry its language; a closing one is fence characters alone.
func (p *parser) fenceLine(line int, closing bool) {
	l := p.line(line)
	pre := quotePrefix.Find(l)
	rest := l[len(pre):]
	if closing && !fenceLine.Match(rest) || !closing && !openFence.Match(rest) {
		return
	}
	p.marks = append(p.marks, SrcMark{Start: p.starts[line] + len(pre), End: p.starts[line] + len(l), Kind: MarkFence})
}

// lineMarks records the block-level markers that need a block's whole
// line range: closing fences, list bullets and task boxes, and the > of
// blockquotes.
func (p *parser) lineMarks(bs []Block) {
	for i := range bs {
		b := &bs[i]
		if b.Kind == Code && b.Fenced {
			last := b.End - 1 // the block's lines may run through blanks after it
			for last > b.Line && strings.TrimSpace(string(p.line(last))) == "" {
				last--
			}
			if last > b.Line {
				p.fenceLine(last, true)
			}
		}
		if b.Kind == Quote || b.Kind == Alert {
			for line := b.Line; line < b.End; line++ {
				l := p.line(line)
				for off := 0; len(l) > 0; {
					m := quoteMark.FindIndex(l)
					if m == nil {
						break
					}
					p.marks = append(p.marks, SrcMark{Start: p.starts[line] + off + m[1] - 1, End: p.starts[line] + off + m[1], Kind: MarkQuote})
					off += m[1]
					l = l[m[1]:]
					if len(l) > 0 && l[0] == ' ' {
						off, l = off+1, l[1:]
					}
				}
			}
		}
		for j := range b.Items {
			it := &b.Items[j]
			line := p.itemLine(*it, b.End)
			l := p.line(line)
			loc := ListMarker.FindSubmatchIndex(l)
			if loc == nil {
				continue
			}
			tokenStart, tokenEnd := loc[4], loc[5]
			if tokenStart < 0 {
				tokenStart, tokenEnd = loc[6], loc[9]
			}
			a, z := p.starts[line]+tokenStart, p.starts[line]+tokenEnd
			p.marks = append(p.marks, SrcMark{Start: a, End: z, Kind: MarkBullet})
			if !it.Task {
				continue
			}
			box := loc[12]
			if box >= 0 && !p.markedAt(p.starts[line]+box) {
				p.marks = append(p.marks, SrcMark{Start: p.starts[line] + box, End: p.starts[line] + box + 3, Kind: MarkTask})
			}
		}
		p.lineMarks(b.Blocks)
		for j := range b.Items {
			p.lineMarks(b.Items[j].Blocks)
		}
	}
}

// markedAt reports whether a marker starts at.
func (p *parser) markedAt(at int) bool {
	for _, m := range p.marks {
		if m.Start == at {
			return true
		}
	}
	return false
}
