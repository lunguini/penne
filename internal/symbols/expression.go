package symbols

import (
	"slices"
	"strings"

	"github.com/odvcencio/gotreesitter"

	"github.com/lunguini/penne/internal/buffer"
)

// ExpressionsAt is the expressions around at in source worth a name of
// their own, from the smallest out, up to the statement they are in: calls,
// selections, operations and literals; not a bare name, what a call calls,
// or what an assignment sets. None where the language does not parse here.
func ExpressionsAt(lang, source string, at buffer.Pos) []Span {
	s := newStepsAt(lang, source, at)
	defer s.release()
	if s.root == nil {
		return nil
	}
	out := s.expressions(at)
	if len(out) == 0 && at.Col > 0 { // right after one
		out = s.expressions(buffer.Pos{Line: at.Line, Col: at.Col - 1})
	}
	return out
}

func (s *steps) expressions(at buffer.Pos) []Span {
	var out []Span
	for n := s.nodeAt(Span{From: at, To: at}); n != nil && n.Parent() != nil; n = n.Parent() {
		if s.postfixStop(n) {
			break
		}
		role := s.role(n)
		if role == "left" && !strings.Contains(n.Parent().Type(s.lang), "binary") && !strings.Contains(n.Parent().Type(s.lang), "operator") {
			return nil // what is assigned to
		}
		if !n.IsNamed() || !s.expression(n) || role == "function" || role == "type" {
			continue
		}
		if span := s.nodeSpan(n); len(out) == 0 || out[len(out)-1] != span {
			out = append(out, span)
		}
	}
	return out
}

// role is the field n is in its parent ("" for none).
func (s *steps) role(n *gotreesitter.Node) string {
	p := n.Parent()
	for i := range p.ChildCount() {
		if c := p.Child(i); c != nil && c.StartByte() == n.StartByte() && c.EndByte() == n.EndByte() {
			return p.FieldNameForChild(i, s.lang)
		}
	}
	return ""
}

// expression reports a node that is an expression more than a name.
func (s *steps) expression(n *gotreesitter.Node) bool {
	kind := n.Type(s.lang)
	if slices.Contains([]string{"literal_element", "literal_value", "string", "attribute", "subscript", "call", "number", "integer", "float", "list", "dictionary", "tuple", "array", "object"}, kind) {
		return !strings.HasPrefix(kind, "literal_")
	}
	for _, not := range []string{"type", "content", "list", "statement"} {
		if strings.Contains(kind, not) {
			return false
		}
	}
	for _, part := range []string{"expression", "literal", "operator", "comprehension", "template_string"} {
		if strings.Contains(kind, part) {
			return true
		}
	}
	return false
}

// StatementsAt is the statements around at in source, from the innermost
// out, below the function they are in; each takes whole lines.
func StatementsAt(lang, source string, at buffer.Pos) []Span {
	s := newStepsAt(lang, source, at)
	defer s.release()
	if s.root == nil || strings.TrimSpace(s.line(at.Line)) == "" {
		return nil
	}
	a, b := trimRange(s.line(at.Line))
	at.Col = min(max(at.Col, a), max(b-1, a)) // from the indentation too
	var out []Span
	for n := s.nodeAt(Span{From: at, To: at}); n != nil && n.Parent() != nil; n = n.Parent() {
		kind := n.Type(s.lang)
		if strings.Contains(kind, "function") || strings.Contains(kind, "method") || strings.HasSuffix(kind, "_item") {
			return out
		}
		if !s.statement(n) || strings.HasSuffix(kind, "_list") || strings.Contains(kind, "comment") {
			continue
		}
		if span := s.nodeSpan(n); s.takesWholeLines(span) && (len(out) == 0 || out[len(out)-1] != span) {
			out = append(out, span)
		}
	}
	return nil // not in a function
}

// DeclaresVariable reports whether the name at at is a variable a statement
// declares, on its own or with others.
func DeclaresVariable(lang, source string, at buffer.Pos) bool {
	s := newStepsAt(lang, source, at)
	defer s.release()
	if s.root == nil {
		return false
	}
	for n := s.nodeAt(Span{From: at, To: at}); n != nil && n.Parent() != nil; n = n.Parent() {
		switch kind := n.Type(s.lang); {
		case slices.Contains(variableDeclarations, kind):
			return true
		case s.postfixStop(n) && kind != "var_spec" && kind != "const_spec":
			return false
		}
	}
	return false
}

// variableDeclarations are the statements that declare variables.
var variableDeclarations = []string{"short_var_declaration", "var_declaration", "const_declaration", "lexical_declaration", "variable_declaration"}

// SoleDeclaration is the lines of the declaration of the one variable
// whose name is at at, to be removed with it: a statement that declares
// nothing else and shares its lines with no other code. ok is false for
// any other (a parameter, one of several names).
func SoleDeclaration(lang, source string, at buffer.Pos) (Span, bool) {
	s := newStepsAt(lang, source, at)
	defer s.release()
	if s.root == nil {
		return Span{}, false
	}
	for n := s.nodeAt(Span{From: at, To: at}); n != nil && n.Parent() != nil; n = n.Parent() {
		if kind := n.Type(s.lang); slices.Contains(variableDeclarations, kind) {
			span := s.nodeSpan(n)
			if kind != "short_var_declaration" && n.NamedChildCount() != 1 || !s.takesWholeLines(span) {
				return Span{}, false
			}
			return s.linesSpan(span.From.Line, lastLine(span)), true
		}
		switch n.Type(s.lang) {
		case "expression_list":
			if n.NamedChildCount() != 1 {
				return Span{}, false
			}
		case "var_spec", "const_spec":
			names := 0
			for i := range n.ChildCount() {
				if n.FieldNameForChild(i, s.lang) == "name" && n.Child(i).IsNamed() {
					names++
				}
			}
			if names != 1 {
				return Span{}, false
			}
		case "identifier", "variable_declarator":
		default:
			return Span{}, false
		}
	}
	return Span{}, false
}
