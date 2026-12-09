package symbols

import (
	"strings"

	"github.com/odvcencio/gotreesitter"

	"github.com/lunguini/penne/internal/buffer"
)

// PostfixExpression is the expression a postfix template wraps: in source
// (the text with the template's ".key" taken out), the largest syntax
// node that ends at end and is still an expression: it stops below a
// statement, a declaration, a block or a parse error, and a list (a
// call's arguments) counts as the node it belongs to. ok is false when
// the language does not parse here or nothing ends at end.
func PostfixExpression(lang, source string, end buffer.Pos) (Span, bool) {
	s := newSteps(lang, source)
	defer s.release()
	if s.root == nil || end.Col == 0 || end.Line >= len(s.lines) || end.Col > len(s.line(end.Line)) {
		return Span{}, false
	}
	last := s.point(buffer.Pos{Line: end.Line, Col: end.Col - 1})
	n := s.root.NamedDescendantForPointRange(last, s.point(end))
	if s.inLiteral(n) {
		return Span{}, false // a dot in a comment or a string
	}
	var best *gotreesitter.Node
	for ; n != nil && n.Parent() != nil && s.nodeSpan(n).To == end && !s.postfixStop(n); n = n.Parent() {
		if n.IsNamed() && !s.postfixPart(n) {
			best = n
		}
	}
	if best == nil {
		return Span{}, false
	}
	return s.nodeSpan(best), true
}

// postfixStop reports a node no expression grows into: a statement, a
// declaration, a block, a parse error.
func (s *steps) postfixStop(n *gotreesitter.Node) bool {
	kind := n.Type(s.lang)
	return n.IsError() || s.statement(n) || strings.Contains(kind, "block") || kind == "ERROR"
}

// postfixPart reports a node that is part of an expression rather than
// one: a call's arguments, a list of expressions.
func (s *steps) postfixPart(n *gotreesitter.Node) bool {
	kind := n.Type(s.lang)
	return strings.HasSuffix(kind, "_list") || kind == "arguments"
}

// InCode reports whether pos (a caret) is in code rather than in a
// comment or a string, by lang's syntax tree; true where the language
// does not parse here.
func InCode(lang, source string, pos buffer.Pos) bool {
	s := newSteps(lang, source)
	defer s.release()
	if s.root == nil || pos.Line >= len(s.lines) {
		return true
	}
	from := pos
	if from.Col > 0 {
		from.Col-- // the character before the caret: a comment's last letter
	}
	return !s.inLiteral(s.root.NamedDescendantForPointRange(s.point(from), s.point(pos)))
}

// inLiteral reports whether n is, or is in, a comment or a string.
func (s *steps) inLiteral(n *gotreesitter.Node) bool {
	for ; n != nil; n = n.Parent() {
		kind := n.Type(s.lang)
		if strings.Contains(kind, "comment") || strings.Contains(kind, "string") || kind == "char_literal" || kind == "rune_literal" {
			return true
		}
	}
	return false
}
