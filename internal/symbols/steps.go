package symbols

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/syntax"
	"github.com/lunguini/penne/internal/treeparse"
)

// Span is a range of text, from <= to.
type Span struct{ From, To buffer.Pos }

// stepLimits bound the parse a selection step makes on the loop's behalf
// off it: a long file is cut short, and the text's own steps serve where
// its tree has no node.
var stepLimits = treeparse.Limits{Timeout: 200 * time.Millisecond, Memory: 64 << 20, Nodes: 400_000}

// Next is the selection after from–to, as IntelliJ's Extend Selection
// steps outward: the smallest of the word at the caret, the syntax nodes
// around it (when the language parses), the line, its paragraph and the
// file that still holds the selection. ok is false when it is the whole
// file.
func Next(lang, source string, r Span) (Span, bool) {
	st := NewStepper(lang, source)
	defer st.Close()
	return st.Next(r)
}

// Prev is the selection before from–to in those steps: the largest of
// them that the selection holds. ok is false when there is none: a word
// or a caret.
func Prev(lang, source string, r Span) (Span, bool) {
	st := NewStepper(lang, source)
	defer st.Close()
	return st.Prev(r)
}

// Stepper steps selections through one source, each over the same parse;
// Close releases it.
type Stepper struct {
	s      *steps
	nested syntax.Structure // the ranges in other languages, each with steps of its own
	inner  map[syntax.Nested]*steps
}

func NewStepper(lang, source string) *Stepper {
	st := &Stepper{s: newSteps(lang, source)}
	st.nested = syntax.NestedIn(lang, st.s.lines)
	return st
}

func (st *Stepper) Close() {
	st.s.release()
	for _, s := range st.inner {
		s.release()
	}
}

// Next is the package's Next.
func (st *Stepper) Next(r Span) (Span, bool) {
	best, found := st.s.around(r)
	if in := st.nestedSteps(r); in != nil {
		if span, ok := in.around(r); ok && (!found || in.width(span) < in.width(best)) {
			return span, true
		}
	}
	return best, found
}

// Prev is the package's Prev.
func (st *Stepper) Prev(r Span) (Span, bool) {
	if in := st.nestedSteps(r); in != nil {
		return in.within(r)
	}
	return st.s.within(r)
}

// steps is one source as a selection steps through it: its lines, and its
// tree when the language parses it (nil otherwise).
type steps struct {
	lines  []string
	starts []int              // the byte offset each line starts at, and the text's end
	tree   *gotreesitter.Tree // nil: the language has no grammar here, or the text is too large
	root   *gotreesitter.Node
	lang   *gotreesitter.Language // what names the nodes' kinds
}

func newSteps(lang, source string) *steps {
	s := &steps{}
	s.setLines(strings.Split(source, "\n"))
	if len(source) > MaxBytes {
		return s
	}
	if entry := grammars.DetectLanguageByName(lang); entry != nil {
		s.lang = entry.Language()
		if tree, _ := treeparse.Parse(entry, []byte(source), stepLimits); tree != nil {
			s.tree, s.root = tree, tree.RootNode()
		}
	}
	return s
}

func (s *steps) setLines(lines []string) {
	s.lines = lines
	s.starts = make([]int, len(lines)+1)
	for i, line := range lines {
		s.starts[i+1] = s.starts[i] + len(line) + 1
	}
}

func (s *steps) release() {
	if s.tree != nil {
		s.tree.Release()
	}
}

// around is Next.
func (s *steps) around(r Span) (Span, bool) {
	if r.From == r.To {
		if line, col := s.line(r.From.Line), r.From.Col; !wordAt(line, col) {
			if a := wordBefore(line, col); a < col { // a caret at a name's end is on that name, whatever follows
				return s.span(r.From.Line, a, r.From.Line, col), true
			}
		}
	}
	best, found := Span{}, false
	take := func(c Span) {
		if strictlyHolds(c, r) && (!found || s.width(c) < s.width(best)) {
			best, found = c, true
		}
	}
	if r.From == r.To && wordAt(s.line(r.From.Line), r.From.Col) {
		if a, b := editor.WordAt(s.line(r.From.Line), r.From.Col); a < b {
			take(s.span(r.From.Line, a, r.From.Line, b))
		}
	}
	first, last := r.From.Line, lastLine(r)
	if first == last {
		if a, b := trimRange(s.line(first)); a < b {
			take(s.span(first, a, first, b))
		}
		take(s.span(first, 0, first, len(s.line(first)))) // the indentation too
	}
	take(s.paragraphSpan(first, last))
	take(s.linesSpan(0, len(s.lines)-1))
	if s.root != nil {
		for n := s.nodeAt(r); n != nil; n = n.Parent() {
			if n.IsNamed() {
				take(s.nodeSpan(n))
			}
		}
	}
	return best, found
}

// within is Prev.
func (s *steps) within(r Span) (Span, bool) {
	best, found := Span{}, false
	take := func(c Span) {
		// Of two as large, the one taken last: the end the cursor is at.
		if strictlyHolds(r, c) && (!found || s.width(best) <= s.width(c)) {
			best, found = c, true
		}
	}
	var node Span
	inTree := false
	if s.root != nil {
		if n := s.largestWithin(s.root, r); n != nil {
			node, inTree = s.nodeSpan(n), true
		}
	}
	first, last := r.From.Line, lastLine(r)
	if first < last {
		// A line of it at either end, whole when the selection starts or
		// ends with its break, else what it holds.
		for _, line := range []int{first, last} {
			take(s.linesSpan(line, line))
			if a, b := trimRange(s.line(line)); a < b {
				take(s.span(line, a, line, b))
			}
		}
	} else {
		if a, b := trimRange(s.line(first)); a < b {
			take(s.span(first, a, first, b))
		}
		if wordAt(s.line(first), r.From.Col) {
			if a, b := editor.WordAt(s.line(first), r.From.Col); a < b {
				take(s.span(first, a, first, b))
			}
		}
	}
	if first < last {
		// A paragraph of it at either end (not the run of paragraphs
		// between, which is the selection itself but for its breaks).
		take(s.paragraphSpan(first, first))
		take(s.paragraphSpan(last, last))
	} else {
		take(s.paragraphSpan(first, last))
	}
	// The tree's node over the text's own step of the same size: a block
	// holds its statements, not merely its first line.
	if inTree && (!found || s.width(best) <= s.width(node)) {
		return node, true
	}
	return best, found
}

// lastLine is the line a selection ends on: one that ends where a line
// starts (at its break) ends on the line before.
func lastLine(r Span) int {
	if r.To.Line > r.From.Line && r.To.Col == 0 {
		return r.To.Line - 1
	}
	return r.To.Line
}

// wordAt reports a letter, digit or underscore at col of line (a word's
// character: punctuation is the tree's to select, or the line's).
func wordAt(line string, col int) bool {
	if col < 0 || col >= len(line) {
		return false
	}
	r, _ := utf8.DecodeRuneInString(line[col:])
	return buffer.WordRune(r)
}

// wordBefore is where the word that ends at col of line starts (col: none
// does).
func wordBefore(line string, col int) int {
	at := min(col, len(line))
	for at > 0 {
		r, n := utf8.DecodeLastRuneInString(line[:at])
		if !buffer.WordRune(r) {
			break
		}
		at -= n
	}
	return at
}

// largestWithin is the largest named node strictly inside r (nil: none).
func (s *steps) largestWithin(n *gotreesitter.Node, r Span) *gotreesitter.Node {
	span := s.nodeSpan(n)
	if strictlyHolds(r, span) {
		return n
	}
	var best *gotreesitter.Node
	for i := 0; i < n.ChildCount(); i++ {
		child := n.Child(i)
		if child == nil {
			continue
		}
		cs := s.nodeSpan(child)
		if cs.To.Less(r.From) || r.To.Less(cs.From) {
			continue // beside the selection
		}
		if c := s.largestWithin(child, r); c != nil && (best == nil || s.width(s.nodeSpan(best)) < s.width(s.nodeSpan(c))) {
			best = c
		}
	}
	return best
}

// nodeAt is the named node over the selection's first character (the one
// before a caret at the text's end).
func (s *steps) nodeAt(r Span) *gotreesitter.Node {
	at := r.From
	if at.Line >= len(s.lines) {
		at = buffer.Pos{Line: len(s.lines) - 1, Col: len(s.lines[len(s.lines)-1])}
	}
	from := at
	if at.Col >= len(s.line(at.Line)) && at.Col > 0 {
		from.Col--
	}
	to := buffer.Pos{Line: at.Line, Col: min(from.Col+1, len(s.line(at.Line)))}
	n := s.root.NamedDescendantForPointRange(s.point(from), s.point(to))
	for n != nil && !n.IsNamed() {
		n = n.Parent() // an operator or a bracket: the node it is part of
	}
	return n
}

func (s *steps) point(p buffer.Pos) gotreesitter.Point {
	return gotreesitter.Point{Row: uint32(p.Line), Column: uint32(p.Col)}
}

func (s *steps) nodeSpan(n *gotreesitter.Node) Span {
	a, b := n.StartPoint(), n.EndPoint()
	return Span{From: buffer.Pos{Line: int(a.Row), Col: int(a.Column)}, To: buffer.Pos{Line: int(b.Row), Col: int(b.Column)}}
}

func (s *steps) span(fromLine, fromCol, toLine, toCol int) Span {
	return Span{From: buffer.Pos{Line: fromLine, Col: fromCol}, To: buffer.Pos{Line: toLine, Col: toCol}}
}

// line is line i ("" past the end).
func (s *steps) line(i int) string {
	if i < 0 || i >= len(s.lines) {
		return ""
	}
	return s.lines[i]
}

// linesSpan is the lines from–to whole, their line breaks included (the
// last line, which has none, to its end).
func (s *steps) linesSpan(from, to int) Span {
	from, to = max(from, 0), min(max(to, from), len(s.lines)-1)
	if to < len(s.lines)-1 {
		return Span{From: buffer.Pos{Line: from}, To: buffer.Pos{Line: to + 1}}
	}
	return Span{From: buffer.Pos{Line: from}, To: buffer.Pos{Line: to, Col: len(s.line(to))}}
}

// paragraphSpan is the run of non-blank lines the lines from–to touch,
// from its first character to its last (a blank line is whole).
func (s *steps) paragraphSpan(from, to int) Span {
	for from > 0 && strings.TrimSpace(s.line(from-1)) != "" {
		from--
	}
	for to < len(s.lines)-1 && strings.TrimSpace(s.line(to+1)) != "" {
		to++
	}
	a, d := 0, len(s.line(to))
	if strings.TrimSpace(s.line(from)) != "" {
		a, _ = trimRange(s.line(from))
	}
	if strings.TrimSpace(s.line(to)) != "" {
		_, d = trimRange(s.line(to))
	}
	return s.span(from, a, to, d)
}

// width is how much text the span covers, in bytes.
func (s *steps) width(r Span) int {
	return s.starts[min(max(r.To.Line, 0), len(s.lines))] + r.To.Col - (s.starts[min(max(r.From.Line, 0), len(s.lines))] + r.From.Col)
}

// strictlyHolds reports whether outer holds inner and is more than it.
func strictlyHolds(outer, inner Span) bool {
	return !inner.From.Less(outer.From) && !outer.To.Less(inner.To) && outer != inner
}

// trimRange is the line's content without its indentation and trailing
// blanks.
func trimRange(line string) (from, to int) {
	return len(line) - len(strings.TrimLeft(line, " \t")), len(strings.TrimRight(line, " \t"))
}
