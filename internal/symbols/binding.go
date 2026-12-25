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
// component's template the script's top level declares it, unless an
// element's v-for or slot may.
func Binding(lang, source string, pos buffer.Pos, name string) (buffer.Pos, bool) {
	if !syntax.Holds(lang) {
		s := newSteps(lang, source)
		defer s.release()
		return s.binding(pos, name)
	}
	lines := strings.Split(source, "\n")
	found := syntax.NestedIn(lang, lines)
	in, nested := found.At(pos)
	if nested {
		s := newNestedSteps(lines, in)
		at, ok := s.binding(pos, name) // in a template, a handler's own parameter
		s.release()
		if ok {
			return at, true
		}
	}
	for _, n := range found.Nested {
		if in.Expr && slices.Contains(words(n.Binds(syntax.Mask(lines, n))), name) {
			return buffer.Pos{}, false
		}
	}
	at, ok := ReadModule(lang, source).Declared[name]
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
// object's property that takes its name from a variable: return { login }.
func Shorthand(lang, source string, pos buffer.Pos) (buffer.Pos, bool) {
	s := newStepsAt(lang, source, pos)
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
