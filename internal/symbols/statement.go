package symbols

import (
	"strings"

	"github.com/odvcencio/gotreesitter"

	"github.com/lunguini/penne/internal/buffer"
)

// Move is what Move Statement does with a selection.
type Move uint8

const (
	// MoveByLines: no statement is there (a blank line, a language without
	// a grammar here): the lines move, as Move Line does.
	MoveByLines Move = iota + 1
	// MoveSwap: the statement changes places with its neighbour.
	MoveSwap
	// MoveNone: the statement is the first or the last at its level.
	MoveNone
)

// Statement is a statement as Move Statement moves it (IntelliJ's ⇧⌘↑ and
// ⇧⌘↓), by lines: Block is what moves, Other the statement it changes
// places with.
type Statement struct {
	Block, Other [2]int
}

// MoveStatement is the statement the selection r touches in source: the
// smallest node around its first and its last character that takes whole
// lines (a declaration, a statement, a comment), from the first one's
// first line to the last one's last; and the statement before it (up) or
// after it at the same level.
func MoveStatement(lang, source string, r Span, up bool) (Statement, Move) {
	s := newStepsAt(lang, source, r.From)
	defer s.release()
	if s.root == nil {
		return Statement{}, MoveByLines
	}
	if r.From == r.To && strings.TrimSpace(s.line(r.From.Line)) == "" {
		return Statement{}, MoveByLines
	}
	first := s.wholeLines(s.nodeAt(r))
	if first == nil {
		return Statement{}, MoveByLines
	}
	last := first
	if r.From != r.To { // a selection: through the statement its end is in
		if last = s.wholeLines(s.nodeAt(Span{From: s.lastChar(r)})); last == nil {
			return Statement{}, MoveByLines
		}
	}
	// The comment right above a statement goes with it: it describes it.
	for prev := s.wholeLines(s.namedSibling(first.n, -1)); s.isComment(prev) && prev.span.To.Line == first.f.Line-1; prev = s.wholeLines(s.namedSibling(first.n, -1)) {
		first = prev
	}
	st := Statement{Block: [2]int{first.f.Line, lastLine(last.span)}}
	var other *wholeNode
	if up {
		other = s.wholeLines(s.namedSibling(first.n, -1))
	} else {
		other = s.wholeLines(s.namedSibling(last.n, 1))
	}
	if other == nil {
		return Statement{}, MoveNone
	}
	st.Other = [2]int{other.f.Line, lastLine(other.span)}
	return st, MoveSwap
}

// isComment reports a node that is a comment (nil is not one).
func (s *steps) isComment(n *wholeNode) bool {
	return n != nil && strings.HasPrefix(n.n.Type(s.lang), "comment")
}

// wholeNode is a node taking whole lines, with its span.
type wholeNode struct {
	n    *gotreesitter.Node
	f    buffer.Pos
	span Span
}

// wholeLines is n or its nearest ancestor that is a statement and takes
// whole lines, not the root; nil when the statement there shares its line
// with other code, or there is none (the lines move then, as Move Line
// does).
func (s *steps) wholeLines(n *gotreesitter.Node) *wholeNode {
	for ; n != nil && n.Parent() != nil; n = n.Parent() {
		if !s.statement(n) {
			continue
		}
		span := s.nodeSpan(n)
		if !s.takesWholeLines(span) {
			return nil
		}
		return &wholeNode{n: n, f: span.From, span: span}
	}
	return nil
}

// statement reports a node a file shows on lines of its own: a statement,
// a declaration or definition, a comment, or an item or spec of a group
// (Rust's items, Go's import specs).
func (s *steps) statement(n *gotreesitter.Node) bool {
	kind := n.Type(s.lang)
	for _, part := range []string{"statement", "declaration", "definition", "comment"} {
		if strings.Contains(kind, part) {
			return true
		}
	}
	return strings.HasSuffix(kind, "_item") || strings.HasSuffix(kind, "_spec")
}

// takesWholeLines reports whether the node starts at its first line's
// first character and ends at its last line's last.
func (s *steps) takesWholeLines(span Span) bool {
	first, last := span.From.Line, lastLine(span)
	a, _ := trimRange(s.line(first))
	_, b := trimRange(s.line(last))
	if a != span.From.Col {
		return false
	}
	end := len(s.line(last))
	if last == span.To.Line {
		end = span.To.Col
	}
	return b == end
}

// namedSibling is the named node before (−1) or after (+1) n among its
// parent's named children; nil at either end.
func (s *steps) namedSibling(n *gotreesitter.Node, dir int) *gotreesitter.Node {
	parent := n.Parent()
	if parent == nil {
		return nil
	}
	a, b := n.StartPoint(), n.EndPoint()
	count := parent.NamedChildCount()
	for i := 0; i < count; i++ {
		c := parent.NamedChild(i)
		if c == nil || c.StartPoint() != a || c.EndPoint() != b {
			continue
		}
		if j := i + dir; j >= 0 && j < count {
			return parent.NamedChild(j)
		}
		return nil
	}
	return nil
}

// lastChar is where the last character of a non-empty selection starts.
func (s *steps) lastChar(r Span) buffer.Pos {
	p := r.To
	if p.Col == 0 && p.Line > 0 {
		p.Line--
		p.Col = len(s.line(p.Line))
	}
	line := s.line(p.Line)
	for p.Col > 0 && p.Col <= len(line) && line[p.Col-1]&0xC0 == 0x80 {
		p.Col--
	}
	if p.Col > 0 {
		p.Col--
	}
	return p
}
