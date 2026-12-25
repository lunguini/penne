package symbols

import (
	"slices"
	"strings"

	"github.com/odvcencio/gotreesitter"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/syntax"
)

// Module is what a JavaScript or TypeScript file, or the scripts of a file
// that holds some, takes from other modules and gives to them.
type Module struct {
	Paths   []ModulePath
	Imports []Import
	Exports []Export
	// Declared is where each name at the top level is declared.
	Declared map[string]buffer.Pos
	// Script is where the first script starts (a component's code).
	Script buffer.Pos
}

// ModulePath is a module named in the code: import … from 'path', export …
// from 'path', import('path') and require('path'). At is the path's text.
type ModulePath struct {
	Path string
	At   Span
}

// Import is a name taken from Path: Name there ("default"; "*" for all of
// it), Local here. At is every place the import statement writes the name.
type Import struct {
	Name, Local, Path string
	At                []Span
}

// Export is a name given: Local here, or in the module From names (Name "*":
// every one of its names).
type Export struct{ Name, Local, From string }

// ReadModule reads source, a file in lang (Script tells which can be read),
// with l its lines and nested ranges when the caller has them.
func ReadModule(lang, source string, l Lines) Module {
	m := Module{Declared: map[string]buffer.Pos{}}
	if !syntax.Holds(lang) {
		s := newSteps(lang, source)
		defer s.release()
		m.read(s)
		return m
	}
	l = l.of(lang, source)
	first := true
	for _, n := range l.Nested.Nested {
		if n.Expr || !scripts[n.Lang] {
			continue
		}
		if first {
			m.Script, first = n.Start, false
		}
		s := newNestedSteps(l.Lines, n)
		m.read(s)
		s.release()
	}
	return m
}

// Script reports a language ReadModule reads: JavaScript, TypeScript, and
// those that hold their scripts.
func Script(lang string) bool { return scripts[lang] || syntax.Holds(lang) }

// PathAt is the module path pos is in.
func (m Module) PathAt(pos buffer.Pos) (string, bool) {
	for _, p := range m.Paths {
		if p.At.holds(pos) {
			return p.Path, true
		}
	}
	return "", false
}

// ImportAt is the import whose statement writes a name at pos, or, for a
// use of it elsewhere, the one that gives word here.
func (m Module) ImportAt(pos buffer.Pos, word string) (Import, bool) {
	for _, i := range m.Imports {
		if slices.ContainsFunc(i.At, func(at Span) bool { return at.holds(pos) }) {
			return i, true
		}
	}
	return m.Import(word)
}

// Import is the import that gives local here.
func (m Module) Import(local string) (Import, bool) {
	i := slices.IndexFunc(m.Imports, func(i Import) bool { return i.Local == local })
	if i < 0 {
		return Import{}, false
	}
	return m.Imports[i], true
}

func (r Span) holds(pos buffer.Pos) bool { return !pos.Less(r.From) && !r.To.Less(pos) }

func (m *Module) read(s *steps) {
	if s.root == nil {
		return
	}
	for i := range s.root.NamedChildCount() {
		m.statement(s, s.root.NamedChild(i))
	}
	m.calls(s, s.root)
}

// text is n's source.
func (s *steps) text(n *gotreesitter.Node) string {
	span := s.nodeSpan(n)
	if span.From.Line != span.To.Line {
		return ""
	}
	line := s.line(span.From.Line)
	return line[min(span.From.Col, len(line)):min(span.To.Col, len(line))]
}

// path is the module n, a string, names; it is kept with m's.
func (m *Module) path(s *steps, n *gotreesitter.Node) string {
	if n == nil || n.Type(s.lang) != "string" {
		return ""
	}
	at, text := s.nodeSpan(n), s.text(n)
	if len(text) < 3 {
		return ""
	}
	at.From.Col++
	at.To.Col--
	text = text[1 : len(text)-1]
	m.Paths = append(m.Paths, ModulePath{Path: text, At: at})
	return text
}

func (m *Module) statement(s *steps, n *gotreesitter.Node) {
	switch n.Type(s.lang) {
	case "import_statement":
		m.imports(s, n)
	case "export_statement":
		m.exports(s, n)
	default:
		m.declare(s, n)
	}
}

func (m *Module) imports(s *steps, n *gotreesitter.Node) {
	path := m.path(s, n.ChildByFieldName("source", s.lang))
	if path == "" {
		return
	}
	s.imported(n, func(name, local *gotreesitter.Node, fixed string) {
		i := Import{Name: fixed, Local: s.text(local), Path: path, At: []Span{s.nodeSpan(local)}}
		if name != nil {
			i.Name = strings.Trim(s.text(name), `"'`)
			i.At = append(i.At, s.nodeSpan(name))
		}
		m.Imports = append(m.Imports, i)
	})
}

// imported calls add with each name n, an import statement, gives the file:
// what it is there (nil when it is fixed: "default" or "*") and here.
func (s *steps) imported(n *gotreesitter.Node, add func(name, local *gotreesitter.Node, fixed string)) {
	for i := range n.NamedChildCount() {
		clause := n.NamedChild(i)
		if clause.Type(s.lang) != "import_clause" {
			continue
		}
		for j := range clause.NamedChildCount() {
			switch c := clause.NamedChild(j); c.Type(s.lang) {
			case "identifier":
				add(nil, c, "default")
			case "namespace_import":
				if c.NamedChildCount() > 0 {
					add(nil, c.NamedChild(0), "*")
				}
			case "named_imports":
				for k := range c.NamedChildCount() {
					if name, alias := s.specifier(c.NamedChild(k)); name != nil {
						add(name, alias, "")
					}
				}
			}
		}
	}
}

// specifier is the names of "name as alias" in an import or export; alias
// is name when it has no other.
func (s *steps) specifier(n *gotreesitter.Node) (name, alias *gotreesitter.Node) {
	name, alias = n.ChildByFieldName("name", s.lang), n.ChildByFieldName("alias", s.lang)
	if alias == nil {
		alias = name
	}
	return name, alias
}

func (m *Module) exports(s *steps, n *gotreesitter.Node) {
	from := m.path(s, n.ChildByFieldName("source", s.lang))
	if decl := n.ChildByFieldName("declaration", s.lang); decl != nil {
		names := m.declare(s, decl)
		for _, name := range names {
			m.Exports = append(m.Exports, Export{Name: name, Local: name})
		}
		if len(names) > 0 && s.word(n, "default") {
			m.Exports = append(m.Exports, Export{Name: "default", Local: names[0]})
		} else if s.word(n, "default") {
			m.exportHere(s, n)
		}
		return
	}
	if value := n.ChildByFieldName("value", s.lang); value != nil {
		if value.Type(s.lang) == "identifier" {
			m.Exports = append(m.Exports, Export{Name: "default", Local: s.text(value)})
		} else {
			m.exportHere(s, n)
		}
		return
	}
	all := s.word(n, "*")
	for i := range n.NamedChildCount() {
		switch c := n.NamedChild(i); c.Type(s.lang) {
		case "namespace_export":
			all = false
			if c.NamedChildCount() > 0 {
				m.Exports = append(m.Exports, Export{Name: s.text(c.NamedChild(0)), Local: "*", From: from})
			}
		case "export_clause":
			for j := range c.NamedChildCount() {
				if name, alias := s.specifier(c.NamedChild(j)); name != nil {
					m.Exports = append(m.Exports, Export{Name: strings.Trim(s.text(alias), `"'`), Local: s.text(name), From: from})
				}
			}
		}
	}
	if all && from != "" {
		m.Exports = append(m.Exports, Export{Name: "*", From: from})
	}
}

// exportHere is a default export without a name: its place is n's.
func (m *Module) exportHere(s *steps, n *gotreesitter.Node) {
	m.Declared["default"] = s.nodeSpan(n).From
	m.Exports = append(m.Exports, Export{Name: "default", Local: "default"})
}

// word reports a child of n that is the keyword word.
func (s *steps) word(n *gotreesitter.Node, word string) bool {
	for i := range n.ChildCount() {
		if c := n.Child(i); c != nil && !c.IsNamed() && c.Type(s.lang) == word {
			return true
		}
	}
	return false
}

// declare keeps the names n, a declaration, gives the module, and is those.
// A function's overloads keep the first's place.
func (m *Module) declare(s *steps, n *gotreesitter.Node) []string {
	var names []string
	s.declared(n, func(id *gotreesitter.Node) {
		name := s.text(id)
		if name == "" {
			return
		}
		names = append(names, name)
		if _, ok := m.Declared[name]; !ok {
			m.Declared[name] = s.nodeSpan(id).From
		}
	})
	return names
}

// bound calls keep with each name that n, what a declaration declares, binds:
// itself, or those of a pattern.
func (s *steps) bound(n *gotreesitter.Node, keep func(*gotreesitter.Node)) {
	switch n.Type(s.lang) {
	case "identifier", "shorthand_property_identifier_pattern":
		keep(n)
	case "pair_pattern":
		if v := n.ChildByFieldName("value", s.lang); v != nil {
			s.bound(v, keep)
		}
	case "assignment_pattern", "object_assignment_pattern":
		if l := n.ChildByFieldName("left", s.lang); l != nil {
			s.bound(l, keep)
		}
	case "object_pattern", "array_pattern", "rest_pattern":
		for i := range n.NamedChildCount() {
			s.bound(n.NamedChild(i), keep)
		}
	}
}

// calls keeps the paths of import('…') and require('…') below n.
func (m *Module) calls(s *steps, n *gotreesitter.Node) {
	if n.Type(s.lang) == "call_expression" {
		if f, args := n.ChildByFieldName("function", s.lang), n.ChildByFieldName("arguments", s.lang); f != nil && args != nil && args.NamedChildCount() > 0 {
			if name := s.text(f); name == "import" || name == "require" {
				m.path(s, args.NamedChild(0))
			}
		}
	}
	for i := range n.NamedChildCount() {
		m.calls(s, n.NamedChild(i))
	}
}
