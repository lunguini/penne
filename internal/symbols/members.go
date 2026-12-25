package symbols

import (
	"slices"

	"github.com/odvcencio/gotreesitter"

	"github.com/lunguini/penne/internal/buffer"
)

// members adds to found what the module's functions give back, for those
// that are written for it: a Pinia setup store's state and getters, a
// composable's names, an object of functions made by one. Each is where the
// function declares it, or in the object returned. Plain data returned is no
// member: most of what is must be declared in the function, or be a
// function.
func members(found []Symbol, s *steps) []Symbol {
	before := len(found)
	at := map[buffer.Pos]int{}
	for i, sym := range found {
		at[buffer.Pos{Line: sym.Line, Col: sym.Col}] = i
	}
	for i := range s.root.NamedChildCount() {
		n := s.root.NamedChild(i)
		if d := n.ChildByFieldName("declaration", s.lang); n.Type(s.lang) == "export_statement" && d != nil {
			n = d
		}
		var of []*gotreesitter.Node // what is named, or its declarators
		switch n.Type(s.lang) {
		case "function_declaration":
			of = append(of, n)
		case "lexical_declaration", "variable_declaration":
			for j := range n.NamedChildCount() {
				of = append(of, n.NamedChild(j))
			}
		}
		for _, one := range of {
			name, body := one.ChildByFieldName("name", s.lang), s.madeBy(one)
			if name == nil || body == nil {
				continue
			}
			for _, m := range s.returned(body) {
				m.Container, m.Member = s.text(name), true
				if k, ok := at[buffer.Pos{Line: m.Line, Col: m.Col}]; ok {
					found[k].Member = true
				} else {
					at[buffer.Pos{Line: m.Line, Col: m.Col}] = len(found)
					found = append(found, m)
				}
			}
		}
	}
	if len(found) > before {
		slices.SortStableFunc(found, func(a, b Symbol) int {
			if a.Line != b.Line {
				return a.Line - b.Line
			}
			return a.Col - b.Col
		})
	}
	return found
}

// function reports n being one.
func (s *steps) function(n *gotreesitter.Node) bool {
	switch n.Type(s.lang) {
	case "arrow_function", "function_expression", "generator_function", "function_declaration", "generator_function_declaration", "method_definition":
		return true
	}
	return false
}

// madeBy is the body of the function n, a declaration, is or holds: the
// function itself, or the last given to the call that makes it
// (defineStore('auth', () => …)).
func (s *steps) madeBy(n *gotreesitter.Node) *gotreesitter.Node {
	if v := n.ChildByFieldName("value", s.lang); v != nil {
		n = v
	}
	if n.Type(s.lang) == "call_expression" {
		args := n.ChildByFieldName("arguments", s.lang)
		if args == nil {
			return nil
		}
		n = nil
		for i := range args.NamedChildCount() {
			if a := args.NamedChild(i); s.function(a) {
				n = a
			}
		}
	}
	if n == nil || !s.function(n) {
		return nil
	}
	return n.ChildByFieldName("body", s.lang)
}

// returned is what body, a function's, gives back in an object at its end.
func (s *steps) returned(body *gotreesitter.Node) []Symbol {
	object := body
	declared := map[string]Symbol{}
	if body.Type(s.lang) == "statement_block" {
		object = nil
		for i := range body.NamedChildCount() {
			n := body.NamedChild(i)
			switch n.Type(s.lang) {
			case "comment":
				continue
			case "return_statement":
				if object = nil; n.NamedChildCount() > 0 {
					object = n.NamedChild(0)
				}
				continue
			}
			object = nil // the return is the last
			s.declares(n, declared)
		}
	}
	for object != nil && slices.Contains([]string{"parenthesized_expression", "as_expression", "satisfies_expression"}, object.Type(s.lang)) && object.NamedChildCount() > 0 {
		object = object.NamedChild(0)
	}
	if object == nil || object.Type(s.lang) != "object" {
		return nil
	}
	var out []Symbol
	own, all := 0, 0
	for i := range object.NamedChildCount() {
		n := object.NamedChild(i)
		var name, value *gotreesitter.Node
		switch n.Type(s.lang) {
		case "shorthand_property_identifier":
			name, value = n, n
		case "pair":
			name, value = n.ChildByFieldName("key", s.lang), n.ChildByFieldName("value", s.lang)
		case "method_definition":
			name, value = n.ChildByFieldName("name", s.lang), n
		default:
			continue
		}
		if name == nil || value == nil {
			continue
		}
		all++
		if name.Type(s.lang) == "computed_property_name" || name.Type(s.lang) == "string" {
			continue
		}
		m := s.symbol(name, n, KindConstant)
		of, local := declared[s.text(value)]
		switch {
		case s.function(value):
			m.Kind = KindFunction
			own++
		case local && name == value:
			m = of
			own++
		case local:
			m.Kind = of.Kind
			own++
		}
		out = append(out, m)
	}
	if own*2 <= all {
		return nil
	}
	return out
}

// symbol is a definition called name, over n.
func (s *steps) symbol(name, n *gotreesitter.Node, kind string) Symbol {
	at := s.nodeSpan(name).From
	return Symbol{Name: s.text(name), Kind: kind, Line: at.Line, Col: at.Col, EndLine: max(s.nodeSpan(n).To.Line, at.Line)}
}

// declares keeps in by the names n, a statement, declares.
func (s *steps) declares(n *gotreesitter.Node, by map[string]Symbol) {
	switch n.Type(s.lang) {
	case "lexical_declaration", "variable_declaration":
		for i := range n.NamedChildCount() {
			d := n.NamedChild(i)
			name, value := d.ChildByFieldName("name", s.lang), d.ChildByFieldName("value", s.lang)
			if name == nil {
				continue
			}
			kind := KindConstant
			if value != nil && s.function(value) {
				kind = KindFunction
			}
			s.bound(name, func(id *gotreesitter.Node) { by[s.text(id)] = s.symbol(id, d, kind) })
		}
	case "function_declaration", "generator_function_declaration":
		if name := n.ChildByFieldName("name", s.lang); name != nil {
			by[s.text(name)] = s.symbol(name, n, KindFunction)
		}
	}
}
