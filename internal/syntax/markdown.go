package syntax

import (
	"sort"

	"github.com/odvcencio/gotreesitter"
)

// markdownInline highlights Markdown's inline markup and merges it over the
// block captures. It scans only the source the block grammar parsed as inline
// nodes: a link-looking `[x](y)` in a fenced code block is code, not a link.
// The markdown_inline grammar would do this, but on a 500-line file it costs
// several times the block parse; the inline forms Penne colors (code spans,
// link labels, autolinks, entities and backslash escapes) are regular enough
// to find with one pass. Where an inline range falls inside a block capture
// (a heading), the block capture is cut around it, so the link or code span
// keeps its own kind while the rest of the heading stays a heading.
func markdownInline(rs []gotreesitter.HighlightRange, tree *gotreesitter.Tree, lang *gotreesitter.Language, src []byte) []gotreesitter.HighlightRange {
	if tree == nil || tree.RootNode() == nil || lang == nil {
		return rs
	}
	sym, ok := lang.SymbolByName("inline")
	if !ok {
		return rs
	}
	var spans [][2]uint32
	collectInline(tree.RootNode(), sym, &spans)
	if len(spans) == 0 {
		return rs
	}
	var inline []gotreesitter.HighlightRange
	for _, s := range spans {
		inline = append(inline, scanMarkdownInline(src, s[0], s[1])...)
	}
	if len(inline) == 0 {
		return rs
	}
	return overlay(rs, inline)
}

// scanMarkdownInline finds code spans, link labels, autolinks, entities and
// backslash escapes in one inline node's text [start, end).
func scanMarkdownInline(src []byte, start, end uint32) []gotreesitter.HighlightRange {
	var out []gotreesitter.HighlightRange
	add := func(from, to int, capture string) {
		if from < to {
			out = append(out, gotreesitter.HighlightRange{StartByte: uint32(from), EndByte: uint32(to), Capture: capture})
		}
	}
	for i := int(start); i < int(end); {
		switch src[i] {
		case '\\':
			if i+1 < int(end) && isASCIIPunct(src[i+1]) {
				add(i, i+2, "string.escape")
				i += 2
				continue
			}
			i++
		case '`':
			run := 1
			for i+run < int(end) && src[i+run] == '`' {
				run++
			}
			if close := closingBackticks(src, i+run, int(end), run); close >= 0 {
				add(i, close, "string")
				i = close
				continue
			}
			i += run
		case '[':
			close := matchingBracket(src, i, int(end))
			if close < 0 {
				i++
				continue
			}
			// [label](destination) or [label][reference]: color the label.
			if close+1 < int(end) && (src[close+1] == '(' || src[close+1] == '[') {
				add(i, close+1, "markup.link.label")
				if src[close+1] == '[' {
					if ref := matchingBracket(src, close+1, int(end)); ref >= 0 {
						add(close+1, ref+1, "markup.link.label")
						close = ref
					}
				} else if paren := matchingParen(src, close+1, int(end)); paren >= 0 {
					ds, de := linkDestination(src, close+2, paren)
					add(ds, de, "text.uri")
					close = paren
				}
				i = close + 1
				continue
			}
			i = close + 1
		case '<':
			if close := indexByte(src, i+1, int(end), '>'); close >= 0 && isAutolink(src[i+1:close]) {
				add(i, close+1, "text.uri")
				i = close + 1
				continue
			}
			i++
		case '&':
			if close := entityEnd(src, i, int(end)); close >= 0 {
				add(i, close, "string.escape")
				i = close
				continue
			}
			i++
		default:
			i++
		}
	}
	return out
}

func isASCIIPunct(c byte) bool {
	if c <= 0x20 || c >= 0x7f {
		return false
	}
	return !isASCIIAlnum(c)
}

func isASCIIAlnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
}

// closingBackticks returns the end of the next run of exactly n backticks, or -1.
func closingBackticks(src []byte, from, end, n int) int {
	for i := from; i < end; {
		if src[i] != '`' {
			i++
			continue
		}
		run := 1
		for i+run < end && src[i+run] == '`' {
			run++
		}
		if run == n {
			return i + run
		}
		i += run
	}
	return -1
}

// matchingBracket returns the index of the ']' matching the '[' at open, or -1.
func matchingBracket(src []byte, open, end int) int {
	depth := 0
	for i := open; i < end; i++ {
		switch src[i] {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return i
			}
		case '\\':
			i++ // an escaped bracket does not count
		}
	}
	return -1
}

// matchingParen returns the index of the ')' matching the '(' at open, or -1.
func matchingParen(src []byte, open, end int) int {
	depth := 0
	for i := open; i < end; i++ {
		switch src[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		case '\\':
			i++
		}
	}
	return -1
}

// linkDestination returns the start and end of the link destination in
// [from, to), before any title and surrounding space.
func linkDestination(src []byte, from, to int) (int, int) {
	for from < to && isMarkdownSpace(src[from]) {
		from++
	}
	end := to
	for end > from && isMarkdownSpace(src[end-1]) {
		end--
	}
	for i := from; i < end; i++ {
		if isMarkdownSpace(src[i]) {
			return from, i
		}
	}
	return from, end
}

func isMarkdownSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

func indexByte(src []byte, from, end int, c byte) int {
	for i := from; i < end; i++ {
		if src[i] == c {
			return i
		}
	}
	return -1
}

// isAutolink reports whether s looks like a URL or an email address.
func isAutolink(s []byte) bool {
	if len(s) == 0 {
		return false
	}
	if i := indexByte(s, 0, len(s), ':'); i > 0 && i+2 < len(s) && s[i+1] == '/' && s[i+2] == '/' {
		return true
	}
	at := -1
	for i, c := range s {
		if c == '@' {
			if at >= 0 {
				return false
			}
			at = i
		}
	}
	return at > 0 && at < len(s)-1
}

// entityEnd returns the index just past an HTML entity at i, or -1.
func entityEnd(src []byte, i, end int) int {
	if i+1 >= end {
		return -1
	}
	j := i + 1
	if src[j] == '#' {
		j++
	}
	start := j
	for j < end && (src[j] >= 'a' && src[j] <= 'z' || src[j] >= 'A' && src[j] <= 'Z' || src[j] >= '0' && src[j] <= '9') {
		j++
	}
	if j > start && j < end && src[j] == ';' {
		return j + 1
	}
	return -1
}

// collectInline gathers the byte ranges of inline nodes in pre-order, so the
// slice is sorted by start.
func collectInline(n *gotreesitter.Node, sym gotreesitter.Symbol, out *[][2]uint32) {
	if n == nil {
		return
	}
	if n.IsNamed() && n.Symbol() == sym {
		*out = append(*out, [2]uint32{n.StartByte(), n.EndByte()})
		return
	}
	for i := 0; i < n.ChildCount(); i++ {
		collectInline(n.Child(i), sym, out)
	}
}

// overlay cuts the ranges in over out of base and appends them, so each byte
// keeps at most one capture and the inline one wins where they meet. The
// ranges of over do not overlap each other.
func overlay(base, over []gotreesitter.HighlightRange) []gotreesitter.HighlightRange {
	sort.SliceStable(over, func(i, j int) bool { return over[i].StartByte < over[j].StartByte })
	out := make([]gotreesitter.HighlightRange, 0, len(base)+len(over))
	for _, b := range base {
		pos := b.StartByte
		first := sort.Search(len(over), func(i int) bool { return over[i].EndByte > pos })
		for _, o := range over[first:] {
			if o.StartByte >= b.EndByte {
				break
			}
			if o.StartByte > pos {
				out = append(out, gotreesitter.HighlightRange{StartByte: pos, EndByte: o.StartByte, Capture: b.Capture, PatternIndex: b.PatternIndex})
			}
			if o.EndByte > pos {
				pos = o.EndByte
			}
		}
		if pos < b.EndByte {
			out = append(out, gotreesitter.HighlightRange{StartByte: pos, EndByte: b.EndByte, Capture: b.Capture, PatternIndex: b.PatternIndex})
		}
	}
	return append(out, over...)
}
