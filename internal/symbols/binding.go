package symbols

import (
	"slices"
	"strings"

	"github.com/odvcencio/gotreesitter"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/syntax"
)

// Binding is where name, used at pos in source (JavaScript or TypeScript),
// is declared: by the innermost block, function or loop around pos that
// declares it, up to the file's top level, whose imports count. In a
// component's template the script's top level declares it (m, the file's
// module as ReadModule read it; none, and it is read here), unless an
// element's v-for or slot may; with l its lines and nested ranges when the
// caller has them.
func Binding(lang, source string, pos buffer.Pos, name string, m Module, l Lines) (buffer.Pos, bool) {
	if !syntax.Holds(lang) {
		s := newSteps(lang, source)
		defer s.release()
		return s.binding(pos, name)
	}
	l = l.of(lang, source)
	if m.Declared == nil {
		m = ReadModule(lang, source, l)
	}
	in, nested := l.Nested.At(pos)
	if nested {
		s := newNestedSteps(l.Lines, in)
		at, ok := s.binding(pos, name) // in a template, a handler's own parameter
		s.release()
		if ok {
			return at, true
		}
	}
	for _, n := range l.Nested.Nested {
		if in.Expr && slices.Contains(words(n.Binds(syntax.Mask(l.Lines, n))), name) {
			return buffer.Pos{}, false
		}
	}
	at, ok := m.Declared[name]
	return at, ok
}

func words(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool { return !buffer.WordRune(r) && r != '$' })
}

// binding is Binding in s's tree.
func (s *steps) binding(pos buffer.Pos, name string) (buffer.Pos, bool) {
	if s.root == nil {
		return buffer.Pos{}, false
	}
	var at buffer.Pos
	found := false
	keep := func(id *gotreesitter.Node) {
		if !found && s.text(id) == name {
			at, found = s.nodeSpan(id).From, true
		}
	}
	for n := s.nodeAt(Span{From: pos, To: pos}); n != nil && !found; n = n.Parent() {
		s.binds(n, keep)
	}
	return at, found
}

// binds calls keep with each name n declares for what is in it.
func (s *steps) binds(n *gotreesitter.Node, keep func(*gotreesitter.Node)) {
	field := func(of *gotreesitter.Node, name string, then func(*gotreesitter.Node)) {
		if of != nil {
			if c := of.ChildByFieldName(name, s.lang); c != nil {
				then(c)
			}
		}
	}
	pattern := func(p *gotreesitter.Node) { s.bound(p, keep) }
	switch kind := n.Type(s.lang); kind {
	case "program", "statement_block", "switch_case", "switch_default", "class_static_block":
		for i := range n.NamedChildCount() {
			s.declared(n.NamedChild(i), keep)
		}
	case "function_declaration", "function_expression", "arrow_function", "method_definition", "generator_function", "generator_function_declaration", "function_signature":
		field(n, "parameter", pattern)
		field(n, "parameters", func(ps *gotreesitter.Node) {
			for i := range ps.NamedChildCount() {
				p := ps.NamedChild(i)
				if inner := p.ChildByFieldName("pattern", s.lang); inner != nil {
					p = inner
				}
				s.bound(p, keep)
			}
		})
		if kind == "function_expression" || kind == "generator_function" {
			field(n, "name", keep)
		}
	case "for_in_statement":
		field(n, "left", pattern)
	case "for_statement":
		field(n, "initializer", func(d *gotreesitter.Node) { s.declared(d, keep) })
	case "catch_clause":
		field(n, "parameter", pattern)
	}
	field(n, "type_parameters", func(ps *gotreesitter.Node) {
		for i := range ps.NamedChildCount() {
			field(ps.NamedChild(i), "name", keep)
		}
	})
}

// declared calls keep with each name n, a statement, declares.
func (s *steps) declared(n *gotreesitter.Node, keep func(*gotreesitter.Node)) {
	switch kind := n.Type(s.lang); kind {
	case "export_statement":
		if d := n.ChildByFieldName("declaration", s.lang); d != nil {
			s.declared(d, keep)
		}
	case "lexical_declaration", "variable_declaration":
		for i := range n.NamedChildCount() {
			if name := n.NamedChild(i).ChildByFieldName("name", s.lang); name != nil {
				s.bound(name, keep)
			}
		}
	case "ambient_declaration": // declare const, declare function, …
		for i := range n.NamedChildCount() {
			s.declared(n.NamedChild(i), keep)
		}
	case "import_statement":
		s.imported(n, func(_, local *gotreesitter.Node, _ string) { keep(local) })
	default:
		if strings.HasSuffix(kind, "_declaration") || kind == "function_signature" || kind == "internal_module" {
			if name := n.ChildByFieldName("name", s.lang); name != nil {
				keep(name)
			}
		}
	}
}

// Shorthand is where the name at pos is declared, when what is there is an
// object's property that takes its name from a variable: return { login };
// with l the file's lines and nested ranges when the caller has them.
func Shorthand(lang, source string, pos buffer.Pos, l Lines) (buffer.Pos, bool) {
	s := newStepsIn(lang, source, pos, l)
	defer s.release()
	if s.root == nil {
		return buffer.Pos{}, false
	}
	n := s.nodeAt(Span{From: pos, To: pos})
	if n == nil || n.Type(s.lang) != "shorthand_property_identifier" {
		return buffer.Pos{}, false
	}
	return s.binding(pos, s.text(n))
}
