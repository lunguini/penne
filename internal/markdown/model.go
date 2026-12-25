// Package markdown reads Markdown (CommonMark with GitHub's tables, task
// lists, strikethrough, bare links and footnotes) into a small block model,
// and draws that model as a layout tree. Both steps are pure: the app keeps
// the model for the text it was parsed from and draws it again at any width
// or appearance.
package markdown

import (
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/yuin/goldmark"
	gast "github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"

	"github.com/lunguini/penne/internal/syntax"
)

// Kind is what a block is.
type Kind uint8

const (
	Paragraph Kind = iota
	Heading
	List
	Quote
	Alert
	Code
	Table
	Rule
	Image // a paragraph that is only an image
	HTML  // raw HTML, safely simplified or shown as its source
)

// Style is a span's emphasis, as bits.
type Style uint8

const (
	Bold Style = 1 << iota
	Italic
	Strike
	Mono   // inline code
	Small  // a footnote reference
	Subtle // visible source the renderer does not interpret
)

// Span is a run of inline text in one style. Link is its destination
// ("": not a link); LinkIndex indexes Doc.LinkTargets[Inline.Links].
type Span struct {
	Text      string
	Style     Style
	Link      string
	LinkIndex int
}

// Inline is a block's text. Links indexes Doc.Links and Doc.LinkTargets when
// it has any (-1: none), so a click on it finds what it can open.
type Inline struct {
	Spans []Span
	Links int
	Refs  []string // footnote reference anchors inside this text
}

// Plain is the text without its styles.
func (in Inline) Plain() string {
	var b strings.Builder
	for _, sp := range in.Spans {
		b.WriteString(sp.Text)
	}
	return b.String()
}

// Align is a table column's alignment.
type Align uint8

const (
	AlignNone Align = iota
	AlignLeft
	AlignCenter
	AlignRight
)

// Item is one list entry: a task when Task, then its blocks.
type Item struct {
	Task, Done bool
	Blocks     []Block
}

// Block is one block of the document; which fields it uses depends on
// Kind.
type Block struct {
	Kind Kind
	Line int // the source line it starts on (0-based)
	End  int // the line after its last (the source map: see Doc)

	// Fenced: a Code block inside fence lines (else indented). Offsets:
	// where each of Lines starts in the source text, in bytes (Code and
	// HTML). The preview ignores these.
	Fenced  bool
	Offsets []int

	Text   Inline // Paragraph, Heading
	Level  int    // Heading: 1–6
	Anchor string // Heading: the slug a "#…" link names

	Items   []Item // List
	Ordered bool
	Start   int // the first number of an ordered list
	Tight   bool

	Blocks      []Block // Quote, Alert, or HTML details
	Alert       string  // Alert: NOTE, TIP, IMPORTANT, WARNING or CAUTION
	Summary     Inline  // HTML details: its expanded summary
	HTMLDetails bool

	Lang  string          // Code: the fence's language ("": none)
	Lines []string        // Code, HTML
	Spans [][]syntax.Span // Code: highlight spans per line (nil: plain)

	Align []Align    // Table
	Head  []Inline   // Table
	Rows  [][]Inline // Table

	Src, Alt string // Image
}

// Doc is a parsed document. Links lists unique destinations per Inline;
// LinkTargets keeps each linked run occurrence, including repeated URLs.
//
// Lines, Runs and Marks map the document onto its source text for an
// editor that shows the text as it renders (see internal/livemd): Runs are
// the styled runs as bytes of the source, Marks the markers such an editor
// hides off the caret's line, both sorted by position.
type Doc struct {
	Blocks      []Block
	Links       [][]string
	LinkTargets [][]string
	Footnotes   []Footnote

	Lines   int
	Runs    []SrcRun
	Marks   []SrcMark
	Targets []string // the link destinations SrcRun.Link indexes
}

// Headings returns every heading in document order, including headings in
// block quotes and list items.
func (d Doc) Headings() []Block {
	var out []Block
	var walk func([]Block)
	walk = func(blocks []Block) {
		for _, b := range blocks {
			if b.Kind == Heading {
				out = append(out, b)
			}
			walk(b.Blocks)
			for _, item := range b.Items {
				walk(item.Blocks)
			}
		}
	}
	walk(d.Blocks)
	return out
}

// SrcRun is a styled run of the source: bytes [Start, End) of the text a
// Doc was parsed from, in Style, within Links[Link] (-1: no link). A run
// may span lines (a soft line break is inside it).
type SrcRun struct {
	Start, End int
	Style      Style
	Link       int
}

// SrcMark is a marker in the source: bytes [Start, End) a live editor
// hides or draws as a glyph off the caret's line. The markers of one span
// (an emphasis's two delimiters, a link's brackets) share Group, so an
// editor reveals them together; a block's own markers (a heading's #, a
// bullet, a fence line, a quote's >) have Group 0.
type SrcMark struct {
	Start, End int
	Kind       MarkKind
	Group      int
}

// MarkKind is what a marker is.
type MarkKind uint8

const (
	MarkEmphasis MarkKind = iota + 1 // * or _ around emphasis
	MarkStrike                       // ~~ around strikethrough
	MarkCode                         // ` around a code span
	MarkLink                         // [ and ](...) around a link
	MarkImage                        // ![ and ](...) around an image (shown as written)
	MarkHeading                      // the #'s of an ATX heading, or a setext underline line
	MarkBullet                       // a list item's -, * or + (or its number)
	MarkTask                         // a task item's [ ] or [x]
	MarkFence                        // a code block's opening or closing fence line
	MarkQuote                        // a > of a blockquote
)

// Footnote is a numbered note placed after the document's blocks.
type Footnote struct {
	Index  int
	Blocks []Block
}

var md = goldmark.New(goldmark.WithExtensions(extension.GFM, extension.Footnote))

// Parse reads src into a Doc, with fenced code highlighted.
func Parse(src string) Doc {
	b := []byte(src)
	root := md.Parser().Parse(text.NewReader(b))
	starts := []int{0}
	for i, c := range b {
		if c == '\n' && i+1 < len(b) {
			starts = append(starts, i+1)
		}
	}
	p := parser{src: b, slugs: map[string]int{}, starts: starts, groups: map[gast.Node]int{}, targetIndex: map[string]int{}}
	blocks := p.blocks(root)
	p.ends(blocks, len(starts))
	for i := range p.footnotes {
		p.ends(p.footnotes[i].Blocks, len(starts))
	}
	p.lineMarks(blocks)
	for i := range p.footnotes {
		p.lineMarks(p.footnotes[i].Blocks)
	}
	return Doc{Blocks: blocks, Links: p.links, LinkTargets: p.linkTargets, Footnotes: p.footnotes,
		Lines: len(starts), Runs: p.runs, Marks: p.finishMarks(), Targets: p.targets}
}

type parser struct {
	src         []byte
	links       [][]string
	linkTargets [][]string
	slugs       map[string]int
	footnotes   []Footnote

	starts      []int             // each source line's first byte
	groups      map[gast.Node]int // an inline container's marker group
	runs        []SrcRun          // the source map (Doc.Runs)
	marks       []SrcMark         // unsorted until finishMarks
	targets     []string          // link destinations (Doc.Targets)
	targetIndex map[string]int
}

// link is dest's index among the targets.
func (p *parser) link(dest string) int {
	if i, ok := p.targetIndex[dest]; ok {
		return i
	}
	i := len(p.targets)
	p.targets = append(p.targets, dest)
	p.targetIndex[dest] = i
	return i
}

// lineAt is the line byte offset is on.
func (p *parser) lineAt(off int) int {
	return sort.Search(len(p.starts), func(i int) bool { return p.starts[i] > off }) - 1
}

// line is line i's bytes.
func (p *parser) line(i int) []byte {
	if i < 0 || i >= len(p.starts) {
		return nil
	}
	end := len(p.src)
	if i+1 < len(p.starts) {
		end = p.starts[i+1] - 1
	}
	return p.src[p.starts[i]:end]
}

// finishMarks sorts the marks by position, dropping the empty ones.
func (p *parser) finishMarks() []SrcMark {
	sort.Slice(p.marks, func(i, j int) bool { return p.marks[i].Start < p.marks[j].Start })
	out := p.marks[:0]
	for _, m := range p.marks {
		if m.End > m.Start {
			out = append(out, m)
		}
	}
	return out
}

// ends sets each block's End: the next block's first line, or end for the
// last, through nested blocks and list items.
func (p *parser) ends(bs []Block, end int) {
	for i := len(bs) - 1; i >= 0; i-- {
		bs[i].End = end
		end = bs[i].Line
	}
	for i := range bs {
		p.ends(bs[i].Blocks, bs[i].End)
		for j := range bs[i].Items {
			itemEnd := bs[i].End
			if j+1 < len(bs[i].Items) {
				itemEnd = p.itemLine(bs[i].Items[j+1], itemEnd)
			}
			p.ends(bs[i].Items[j].Blocks, itemEnd)
		}
	}
}

// itemLine is the line an item's marker is on: its first block's first
// line, or a fence's line; last known when the item has nothing positioned.
func (p *parser) itemLine(it Item, last int) int {
	for _, b := range it.Blocks {
		if b.Kind != Code || b.Fenced {
			return b.Line
		}
	}
	return last
}

func (p *parser) blocks(parent gast.Node) []Block {
	var out []Block
	prevEnd := 0 // the line after the previous sibling: where a node with nothing positioned starts (a rule)
	for n := parent.FirstChild(); n != nil; n = n.NextSibling() {
		if b, ok := p.block(n, prevEnd); ok {
			if b.Line < prevEnd {
				b.Line = prevEnd
			}
			prevEnd = b.Line + 1
			out = append(out, b)
		}
	}
	return out
}

func (p *parser) block(n gast.Node, after int) (Block, bool) {
	b := Block{Line: p.lineOf(n)}
	if _, ok := n.(*gast.ThematicBreak); ok {
		b.Line = p.ruleLine(after) // nothing in the node says where it is
	}
	switch n := n.(type) {
	case *gast.Heading:
		b.Kind, b.Level, b.Text = Heading, n.Level, p.inline(n)
		b.Anchor = p.slug(b.Text.Plain())
		p.srcInline(n)
		p.headingMarks(n, b.Line)
	case *gast.Paragraph, *gast.TextBlock:
		if img, ok := onlyImage(n); ok {
			b.Kind, b.Src, b.Alt = Image, string(img.Destination), p.plain(img)
			return b, true
		}
		b.Kind, b.Text = Paragraph, p.inline(n)
		p.srcInline(n)
	case *gast.List:
		b.Kind, b.Ordered, b.Start, b.Tight = List, n.IsOrdered(), n.Start, n.IsTight
		for it := n.FirstChild(); it != nil; it = it.NextSibling() {
			b.Items = append(b.Items, p.item(it))
		}
	case *gast.Blockquote:
		b.Kind, b.Blocks = Quote, p.blocks(n)
		if kind, body, ok := p.alert(b.Blocks); ok {
			b.Kind, b.Alert, b.Blocks = Alert, kind, body
		}
	case *gast.FencedCodeBlock:
		b.Kind, b.Fenced, b.Lines, b.Offsets = Code, true, p.lines(n), p.offsets(n)
		if n.Info != nil {
			b.Lang, _, _ = strings.Cut(strings.TrimSpace(string(n.Info.Segment.Value(p.src))), " ")
			b.Line = p.lineAt(n.Info.Segment.Start)
		} else if ls := n.Lines(); ls.Len() > 0 {
			b.Line = p.lineAt(ls.At(0).Start) - 1
		}
		b.Spans = highlight(b.Lang, b.Lines)
		p.fenceMarks(b)
	case *gast.CodeBlock:
		b.Kind, b.Lines, b.Offsets = Code, p.lines(n), p.offsets(n)
	case *gast.ThematicBreak:
		b.Kind = Rule
	case *gast.HTMLBlock:
		lines := p.lines(n)
		if n.HasClosure() {
			lines = append(lines, strings.TrimRight(string(n.ClosureLine.Value(p.src)), "\r\n"))
		}
		if src, alt, ok := htmlImage(strings.Join(lines, "\n")); ok {
			b.Kind, b.Src, b.Alt = Image, src, alt
			return b, true
		}
		b.Kind, b.Lines = HTML, lines
		if summary, body, ok := htmlDetails(strings.Join(lines, "\n")); ok {
			b.HTMLDetails, b.Summary, b.Text = true, p.htmlInline(summary), p.htmlInline(body)
		} else {
			b.Text = p.htmlInline(strings.Join(lines, "\n"))
		}
	case *east.Table:
		b.Kind = Table
		for _, a := range n.Alignments {
			b.Align = append(b.Align, alignOf(a))
		}
		for r := n.FirstChild(); r != nil; r = r.NextSibling() {
			var cells []Inline
			for c := r.FirstChild(); c != nil; c = c.NextSibling() {
				cells = append(cells, p.inline(c))
			}
			if _, head := r.(*east.TableHeader); head {
				b.Head = cells
			} else {
				b.Rows = append(b.Rows, cells)
			}
		}
	case *east.FootnoteList:
		for fn := n.FirstChild(); fn != nil; fn = fn.NextSibling() {
			if note, ok := fn.(*east.Footnote); ok {
				p.footnotes = append(p.footnotes, Footnote{Index: note.Index, Blocks: p.blocks(note)})
			}
		}
		return Block{}, false
	default:
		return Block{}, false
	}
	return b, true
}

func alignOf(a east.Alignment) Align {
	switch a {
	case east.AlignLeft:
		return AlignLeft
	case east.AlignCenter:
		return AlignCenter
	case east.AlignRight:
		return AlignRight
	}
	return AlignNone
}

func (p *parser) alert(blocks []Block) (string, []Block, bool) {
	if len(blocks) == 0 || blocks[0].Kind != Paragraph {
		return "", blocks, false
	}
	plain := blocks[0].Text.Plain()
	trimmed := strings.TrimLeft(plain, " \t")
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return "", blocks, false
	}
	kind := strings.ToUpper(fields[0])
	switch kind {
	case "[!NOTE]", "[!TIP]", "[!IMPORTANT]", "[!WARNING]", "[!CAUTION]":
	default:
		return "", blocks, false
	}
	blocks[0].Text = dropInlinePrefix(blocks[0].Text, fields[0])
	if blocks[0].Text.Plain() == "" {
		blocks = blocks[1:]
	}
	return strings.Trim(kind, "[]!"), blocks, true
}

func dropInlinePrefix(in Inline, prefix string) Inline {
	plain := in.Plain()
	trimmed := strings.TrimLeft(plain, " \t")
	if !strings.HasPrefix(trimmed, prefix) {
		return in
	}
	left := len(plain) - len(trimmed) + len(prefix)
	spans := make([]Span, 0, len(in.Spans))
	for _, sp := range in.Spans {
		if left >= len(sp.Text) {
			left -= len(sp.Text)
			continue
		}
		if left > 0 {
			sp.Text = sp.Text[left:]
			left = 0
		}
		spans = append(spans, sp)
	}
	for i := range spans {
		spans[i].Text = strings.TrimLeft(spans[i].Text, " \t")
		if spans[i].Text != "" {
			spans = spans[i:]
			break
		}
	}
	in.Spans = spans
	return in
}

func footnoteRef(index, ref int) string {
	return "fnref-" + strconv.Itoa(index) + "-" + strconv.Itoa(ref)
}

func (p *parser) htmlInline(src string) Inline {
	var w spanWriter
	p.writeHTML(src, 0, "", &w)
	return Inline{Spans: w.spans, Links: -1}
}

func (p *parser) writeHTML(src string, style Style, link string, w *spanWriter) {
	for src != "" {
		at := strings.IndexByte(src, '<')
		if at < 0 {
			w.add(src, style, link)
			return
		}
		w.add(src[:at], style, link)
		src = src[at:]
		end := strings.IndexByte(src, '>')
		if end < 0 {
			w.add(src, style|Subtle|Mono, link)
			return
		}
		raw := src[:end+1]
		src = src[end+1:]
		name, closing, attrs, ok := parseHTMLTag(raw)
		if !ok {
			w.add(raw, style|Subtle|Mono, link)
			continue
		}
		switch name {
		case "br":
			if !closing {
				w.add("\n", style, link)
			}
		case "img":
			if alt := htmlImageAlt(attrs); !closing && alt != "" {
				w.add(alt, style, link)
			}
		case "kbd", "sub", "sup", "details", "summary":
			// These tags only mark the plain text between them.
		default:
			w.add(raw, style|Subtle|Mono, link)
		}
	}
}

func htmlImageAlt(attrs map[string]string) string {
	if alt := strings.TrimSpace(attrs["alt"]); alt != "" {
		return alt
	}
	if src := strings.TrimSpace(attrs["src"]); src != "" {
		return src
	}
	return "image"
}

func htmlImage(src string) (string, string, bool) {
	raw := strings.TrimSpace(src)
	name, closing, attrs, ok := parseHTMLTag(raw)
	if !ok || name != "img" || closing || attrs["src"] == "" {
		return "", "", false
	}
	return attrs["src"], htmlImageAlt(attrs), true
}

// lowerASCII is s with its ASCII letters in lower case, every byte where it
// was: strings.ToLower's result can have other offsets (İ, Ⱥ).
func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

func htmlDetails(src string) (string, string, bool) {
	lower := lowerASCII(src)
	start := strings.Index(lower, "<details")
	close := strings.LastIndex(lower, "</details>")
	if start < 0 || close < 0 {
		return "", "", false
	}
	open := strings.IndexByte(lower[start:], '>')
	if open < 0 {
		return "", "", false
	}
	innerStart := start + open + 1
	if close < innerStart {
		return "", "", false
	}
	inner := src[innerStart:close]
	innerLower := lower[innerStart:close]
	summaryTagStart := strings.Index(innerLower, "<summary")
	if summaryTagStart < 0 {
		return "", "", false
	}
	summaryOpen := strings.IndexByte(innerLower[summaryTagStart:], '>')
	if summaryOpen < 0 {
		return "", "", false
	}
	summaryTextStart := summaryTagStart + summaryOpen + 1
	summaryClose := strings.Index(innerLower[summaryTextStart:], "</summary>")
	if summaryClose < 0 {
		return "", "", false
	}
	summary := strings.TrimSpace(inner[summaryTextStart : summaryTextStart+summaryClose])
	bodyEnd := summaryTextStart + summaryClose + len("</summary>")
	body := strings.TrimSpace(inner[:summaryTagStart] + inner[bodyEnd:])
	return summary, body, true
}

func parseHTMLTag(raw string) (name string, closing bool, attrs map[string]string, ok bool) {
	if len(raw) < 3 || raw[0] != '<' || raw[len(raw)-1] != '>' {
		return "", false, nil, false
	}
	inner := strings.TrimSpace(raw[1 : len(raw)-1])
	if strings.HasPrefix(inner, "!") || strings.HasPrefix(inner, "?") {
		return "", false, nil, false
	}
	if strings.HasPrefix(inner, "/") {
		closing, inner = true, strings.TrimSpace(inner[1:])
	}
	i := strings.IndexFunc(inner, func(r rune) bool { return r == '/' || r == ' ' || r == '\t' || r == '\r' || r == '\n' })
	if i < 0 {
		name = inner
		inner = ""
	} else {
		name, inner = inner[:i], inner[i:]
	}
	if name == "" {
		return "", false, nil, false
	}
	name = strings.ToLower(name)
	attrs = map[string]string{}
	for inner != "" {
		inner = strings.TrimLeft(inner, " \t\r\n/")
		if inner == "" {
			break
		}
		end := strings.IndexFunc(inner, func(r rune) bool { return r == '=' || r == ' ' || r == '\t' || r == '\r' || r == '\n' || r == '/' })
		var key string
		if end < 0 {
			key, inner = inner, ""
		} else {
			key, inner = inner[:end], inner[end:]
		}
		key = strings.ToLower(key)
		inner = strings.TrimLeft(inner, " \t\r\n")
		value := ""
		if strings.HasPrefix(inner, "=") {
			inner = strings.TrimLeft(inner[1:], " \t\r\n")
			if inner != "" && (inner[0] == '\'' || inner[0] == '"') {
				quote := inner[0]
				inner = inner[1:]
				if end := strings.IndexByte(inner, quote); end >= 0 {
					value, inner = inner[:end], inner[end+1:]
				} else {
					value, inner = inner, ""
				}
			} else {
				end := strings.IndexFunc(inner, func(r rune) bool { return r == ' ' || r == '\t' || r == '\r' || r == '\n' || r == '/' })
				if end < 0 {
					value, inner = inner, ""
				} else {
					value, inner = inner[:end], inner[end:]
				}
			}
		}
		if key != "" {
			attrs[key] = value
		}
	}
	return name, closing, attrs, true
}

func (p *parser) item(n gast.Node) Item {
	it := Item{Blocks: p.blocks(n)}
	if first := n.FirstChild(); first != nil {
		if box, ok := first.FirstChild().(*east.TaskCheckBox); ok {
			it.Task, it.Done = true, box.IsChecked
		}
	}
	if it.Task && len(it.Blocks) > 0 && it.Blocks[0].Kind == Paragraph {
		// The box is the marker; the text after it starts at its first word.
		sp := it.Blocks[0].Text.Spans
		if len(sp) > 0 {
			sp[0].Text = strings.TrimLeft(sp[0].Text, " ")
		}
	}
	return it
}

// onlyImage reports a paragraph whose only content is one image.
func onlyImage(n gast.Node) (*gast.Image, bool) {
	img, ok := n.FirstChild().(*gast.Image)
	return img, ok && n.FirstChild() == n.LastChild()
}

func (p *parser) lines(n gast.Node) []string {
	ls := n.Lines()
	out := make([]string, 0, ls.Len())
	for i := range ls.Len() {
		seg := ls.At(i)
		out = append(out, strings.TrimRight(string(seg.Value(p.src)), "\r\n"))
	}
	return out
}

// ruleLine is the first thematic break on or after line after.
func (p *parser) ruleLine(after int) int {
	for i := after; i < len(p.starts); i++ {
		if rule.Match(p.line(i)) {
			return i
		}
	}
	return after
}

// lineOf is the source line n starts on: its own first line, or its first
// descendant's.
func (p *parser) lineOf(n gast.Node) int {
	for c := n; c != nil; c = c.FirstChild() {
		if c.Type() != gast.TypeInline && c.Lines().Len() > 0 {
			return p.lineAt(c.Lines().At(0).Start)
		}
		if t, ok := c.(*gast.Text); ok {
			return p.lineAt(t.Segment.Start)
		}
	}
	return 0
}

// offsets is where each of n's lines starts in the source, in bytes.
func (p *parser) offsets(n gast.Node) []int {
	ls := n.Lines()
	out := make([]int, ls.Len())
	for i := range ls.Len() {
		out[i] = ls.At(i).Start
	}
	return out
}

// inline flattens n's inline children into spans, collecting its links.
func (p *parser) inline(n gast.Node) Inline {
	var w spanWriter
	p.walk(n, 0, "", &w)
	in := Inline{Spans: w.spans, Links: -1, Refs: w.refs}
	if len(w.links) > 0 {
		in.Links = len(p.links)
		p.links = append(p.links, w.links)
		p.linkTargets = append(p.linkTargets, w.targets)
	}
	return in
}

type spanWriter struct {
	spans   []Span
	links   []string
	targets []string
	target  int
	refs    []string
}

func (w *spanWriter) add(s string, st Style, link string) {
	if s == "" {
		return
	}
	if k := len(w.spans) - 1; k >= 0 && w.spans[k].Style == st && w.spans[k].Link == link && (link == "" || w.spans[k].LinkIndex == w.target) {
		w.spans[k].Text += s
		return
	}
	w.spans = append(w.spans, Span{Text: s, Style: st, Link: link, LinkIndex: w.target})
}

func (w *spanWriter) link(dest string) {
	for _, l := range w.links {
		if l == dest {
			return
		}
	}
	w.links = append(w.links, dest)
}

func (w *spanWriter) linkTarget(dest string) int {
	index := len(w.targets)
	w.targets = append(w.targets, dest)
	return index
}

func (p *parser) walk(n gast.Node, st Style, link string, w *spanWriter) {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch c := c.(type) {
		case *gast.Text:
			w.add(string(c.Segment.Value(p.src)), st, link)
			switch {
			case c.HardLineBreak():
				w.add("\n", st, link)
			case c.SoftLineBreak():
				w.add(" ", st, link)
			}
		case *gast.String:
			w.add(string(c.Value), st, link)
		case *gast.CodeSpan:
			w.add(p.plain(c), st|Mono, link)
		case *gast.Emphasis:
			e := Italic
			if c.Level >= 2 {
				e = Bold
			}
			p.walk(c, st|e, link, w)
		case *east.Strikethrough:
			p.walk(c, st|Strike, link, w)
		case *gast.Link:
			dest := string(c.Destination)
			w.link(dest)
			previous := w.target
			w.target = w.linkTarget(dest)
			p.walk(c, st, dest, w)
			w.target = previous
		case *gast.AutoLink:
			dest := string(c.URL(p.src))
			if c.AutoLinkType == gast.AutoLinkEmail && !strings.HasPrefix(dest, "mailto:") {
				dest = "mailto:" + dest
			}
			w.link(dest)
			previous := w.target
			w.target = w.linkTarget(dest)
			w.add(string(c.Label(p.src)), st, dest)
			w.target = previous
		case *gast.Image:
			// An image inside text shows as its description.
			alt := p.plain(c)
			if alt == "" {
				alt = "image"
			}
			w.add("["+alt+"]", st|Italic, link)
		case *gast.RawHTML:
			segs := c.Segments
			var raw strings.Builder
			for i := range segs.Len() {
				seg := segs.At(i)
				raw.Write(seg.Value(p.src))
			}
			p.writeHTML(raw.String(), st, link, w)
		case *east.FootnoteLink:
			dest := "#fn-" + strconv.Itoa(c.Index)
			w.link(dest)
			previous := w.target
			w.target = w.linkTarget(dest)
			w.refs = append(w.refs, footnoteRef(c.Index, c.RefIndex))
			w.add(strconv.Itoa(c.Index), st|Small, dest)
			w.target = previous
		case *east.FootnoteBacklink:
			dest := "#" + footnoteRef(c.Index, c.RefIndex)
			w.link(dest)
			previous := w.target
			w.target = w.linkTarget(dest)
			w.add("↩", st, dest)
			w.target = previous
		case *east.TaskCheckBox:
			// The item's marker (see item).
		default:
			p.walk(c, st, link, w)
		}
	}
}

// plain is n's text without styles.
func (p *parser) plain(n gast.Node) string {
	var w spanWriter
	p.walk(n, 0, "", &w)
	return Inline{Spans: w.spans}.Plain()
}

// Slug is a heading's anchor as GitHub makes it from its title: lower
// case, spaces to hyphens, punctuation dropped. An anchor a link names
// finds its heading by it too: "#Read-Me" and "#read me" are "read-me".
func Slug(title string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(title) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
	}
	return b.String()
}

// slug is title's Slug, a repeated one with "-1", "-2"… after it.
func (p *parser) slug(title string) string {
	s := Slug(title)
	n := p.slugs[s]
	p.slugs[s] = n + 1
	if n > 0 {
		s += "-" + strconv.Itoa(n)
	}
	return s
}

// highlight colors a fenced block in its fence's language; nil when the
// language is unknown.
func highlight(lang string, lines []string) [][]syntax.Span {
	if lang == "" {
		return nil
	}
	r, ok := syntax.HighlightLanguage("", strings.ToLower(lang), lines)
	if !ok { // an extension rather than a name: "js", "sh", "yml"
		r, ok = syntax.Highlight("fence."+strings.ToLower(lang), lines)
	}
	if !ok {
		return nil
	}
	return r.Lines
}
