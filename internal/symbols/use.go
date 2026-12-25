package symbols

import (
	"strings"

	"github.com/odvcencio/gotreesitter"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/syntax"
)

// Param is a parameter: its name as written ("id", "id?", "...rest") and its
// type ("": it says none).
type Param struct{ Name, Type string }

// Use is how a name stands in an expression.
type Use struct {
	Name   string
	Called bool
	Awaits bool    // its call's result is waited for
	Args   []Param // what a call gives it, named and typed as far as the text tells
}

// UseAt is how the name that starts at pos in source is used, when it is one
// that a script declares: not a property's, nor one being declared.
func UseAt(lang, source string, pos buffer.Pos, l Lines) (Use, bool) {
	s := newStepsIn(lang, source, pos, l)
	defer s.release()
	if s.root == nil {
		return Use{}, false
	}
	n := s.nodeAt(Span{From: pos, To: pos})
	if n == nil || s.nodeSpan(n).From != pos {
		return Use{}, false
	}
	switch n.Type(s.lang) {
	case "identifier", "shorthand_property_identifier":
	default:
		return Use{}, false
	}
	u := Use{Name: s.text(n)}
	p := n.Parent()
	if p == nil {
		return u, true
	}
	switch p.Type(s.lang) {
	case "new_expression", "class_heritage", "extends_clause":
		return Use{}, false // a class
	case "call_expression":
		if f := p.ChildByFieldName("function", s.lang); f == nil || s.nodeSpan(f) != s.nodeSpan(n) {
			return u, true
		}
		u.Called = true
		u.Awaits = p.Parent() != nil && p.Parent().Type(s.lang) == "await_expression"
		if args := p.ChildByFieldName("arguments", s.lang); args != nil {
			u.Args = s.arguments(args, 0)
		}
	}
	return u, true
}

// arguments are a call's from the one at from, as the parameters that take
// them.
func (s *steps) arguments(args *gotreesitter.Node, from int) []Param {
	var out []Param
	taken := map[string]bool{}
	for i := from; i < args.NamedChildCount(); i++ {
		n := args.NamedChild(i)
		p := Param{Name: "value"}
		switch kind := n.Type(s.lang); kind {
		case "comment":
			continue
		case "identifier":
			p.Name = s.text(n)
		case "member_expression":
			if name := n.ChildByFieldName("property", s.lang); name != nil && name.Type(s.lang) == "property_identifier" {
				p.Name = s.text(name)
			}
		case "string", "template_string":
			p.Type = "string"
		case "number":
			p.Type = "number"
		case "true", "false":
			p.Type = "boolean"
		case "spread_element":
			p = Param{Name: "...rest", Type: "unknown[]"}
			if i != args.NamedChildCount()-1 { // what comes after it has no place of its own
				return append(out, p)
			}
		}
		if p.Name != "...rest" {
			name := p.Name
			for k := '2'; taken[p.Name] && k <= '9'; k++ {
				p.Name = name + string(k)
			}
			taken[p.Name] = true
		}
		out = append(out, p)
	}
	return out
}

// takes are the parameters that n lists: a function's, or a tuple's members.
func (s *steps) takes(n *gotreesitter.Node) []Param {
	out := []Param{} // it tells, also of none
	for i := range n.NamedChildCount() {
		c := n.NamedChild(i)
		var p Param
		switch c.Type(s.lang) {
		case "comment":
			continue
		case "required_parameter", "optional_parameter":
			name, typed := c.ChildByFieldName("pattern", s.lang), c.ChildByFieldName("type", s.lang)
			if name == nil {
				name = c.ChildByFieldName("name", s.lang)
			}
			if name == nil && c.NamedChildCount() > 0 {
				name = c.NamedChild(0)
			}
			if name != nil {
				p.Name = s.text(name)
			}
			if name == nil || name.Type(s.lang) != "identifier" && name.Type(s.lang) != "rest_pattern" { // a pattern: { id }
				p.Name = "value"
			}
			if c.Type(s.lang) == "optional_parameter" {
				p.Name += "?"
			}
			if typed != nil {
				p.Type = strings.TrimSpace(strings.TrimPrefix(s.text(typed), ":"))
			}
		case "optional_type":
			p = Param{Name: "value?", Type: strings.TrimSuffix(s.text(c), "?")}
		case "rest_type":
			p = Param{Name: "...rest", Type: strings.TrimPrefix(s.text(c), "...")}
		case "identifier": // JavaScript's
			p.Name = s.text(c)
		case "rest_pattern":
			p.Name = s.text(c)
		default:
			if n.Type(s.lang) != "tuple_type" {
				p.Name = "value"
				break
			}
			p = Param{Name: "value", Type: s.text(c)}
			if n.NamedChildCount() > 1 {
				p.Name += string(rune('1' + min(i, 8)))
			}
		}
		out = append(out, p)
	}
	return out
}

// Setup is a component's <script setup>, as a declaration is added to it.
type Setup struct {
	Lang   string // the script's
	Span   Span
	Indent string // of its statements
	Semi   bool   // they end in semicolons
	Quote  string // around its modules' paths

	Last    buffer.Pos // the end of the last thing written in it
	Refs    buffer.Pos // the end of the last line that declares state (zero: none)
	Imports buffer.Pos // the end of the last import's line (zero: none)
	Vue     buffer.Pos // after the last name imported from vue (zero: none)
	Bare    bool       // it calls Vue's functions without importing them: something else does
}

// Composable reports a name that Vue gives: one missing here is to be imported.
func Composable(name string) bool { return composables[name] }

// composables are Vue's functions that nearly every component calls one of.
var composables = map[string]bool{"ref": true, "computed": true, "reactive": true, "watch": true, "watchEffect": true, "onMounted": true, "shallowRef": true}

// states are the functions whose result is a component's state.
var states = map[string]bool{"ref": true, "shallowRef": true, "reactive": true}

// SetupIn reads the <script setup> of source, a component in lang, with l
// its lines and nested ranges when the caller has them.
func SetupIn(lang, source string, l Lines) (Setup, bool) {
	l = l.of(lang, source)
	lines := l.Lines
	at, found := buffer.Pos{}, false
	for _, t := range syntax.TagsIn(lang, lines) {
		for _, a := range t.Attributes {
			if !found && t.Name == "script" && a.Name == "setup" {
				at, found = t.At, true
			}
		}
	}
	if !found {
		return Setup{}, false
	}
	for _, n := range l.Nested.Nested {
		if n.Expr || !scripts[n.Lang] || n.Start.Less(at) {
			continue
		}
		s := newNestedSteps(lines, n)
		var out Setup
		if s.root != nil {
			out = s.setup(n)
		}
		s.release()
		return out, out.Lang != ""
	}
	return Setup{}, false
}

// lineEnd is where the line p is on ends, or the range that ends at end.
func (s *steps) lineEnd(p, end buffer.Pos) buffer.Pos {
	if p.Line == end.Line {
		return end
	}
	return buffer.Pos{Line: p.Line, Col: len(strings.TrimRight(s.line(p.Line), " \t\r"))}
}

func (s *steps) setup(n syntax.Nested) Setup {
	out := Setup{Lang: n.Lang, Span: Span{From: n.Start, To: n.End}, Last: n.Start, Quote: "'"}
	for i := n.Start.Line; i <= n.End.Line; i++ {
		line, from := s.line(i), 0
		if i == n.End.Line {
			line = line[:min(n.End.Col, len(line))]
		}
		if i == n.Start.Line {
			from = min(n.Start.Col, len(line))
		}
		if text := strings.TrimRight(line, " \t\r"); len(text) > from {
			out.Last = buffer.Pos{Line: i, Col: len(text)}
		}
	}
	declared := map[string]bool{}
	for i := range s.root.NamedChildCount() {
		c := s.root.NamedChild(i)
		span := s.nodeSpan(c)
		if line := s.line(span.From.Line); span.From.Line > n.Start.Line && strings.TrimSpace(line[:span.From.Col]) == "" {
			out.Indent = line[:span.From.Col]
		}
		end := s.lastChar(span)
		line := s.line(end.Line)
		out.Semi = out.Semi || end.Col < len(line) && line[end.Col] == ';'
		s.declared(c, func(id *gotreesitter.Node) { declared[s.text(id)] = true })
		switch c.Type(s.lang) {
		case "import_statement":
			out.Imports = s.lineEnd(span.To, n.End)
			path := c.ChildByFieldName("source", s.lang)
			if path == nil || len(s.text(path)) < 3 {
				continue
			}
			text := s.text(path)
			out.Quote = text[:1]
			if text[1:len(text)-1] != "vue" || s.word(c, "type") {
				continue
			}
			s.imported(c, func(name, local *gotreesitter.Node, _ string) {
				if name != nil {
					out.Vue = s.nodeSpan(local).To
				}
			})
		case "lexical_declaration":
			for j := range c.NamedChildCount() {
				value := c.NamedChild(j).ChildByFieldName("value", s.lang)
				if value == nil || value.Type(s.lang) != "call_expression" {
					continue
				}
				if f := value.ChildByFieldName("function", s.lang); f != nil && states[s.text(f)] {
					out.Refs = s.lineEnd(span.To, n.End)
				}
			}
		}
	}
	var calls func(n *gotreesitter.Node)
	calls = func(n *gotreesitter.Node) {
		if n.Type(s.lang) == "call_expression" {
			if f := n.ChildByFieldName("function", s.lang); f != nil && composables[s.text(f)] && !declared[s.text(f)] {
				out.Bare = true
			}
		}
		for i := range n.NamedChildCount() {
			calls(n.NamedChild(i))
		}
	}
	calls(s.root)
	return out
}
