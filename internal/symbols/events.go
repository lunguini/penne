package symbols

import (
	"slices"
	"strings"

	"github.com/odvcencio/gotreesitter"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/syntax"
)

// Named is a name written in a file, and where it is (inside its quotes).
type Named struct {
	Name string
	At   buffer.Pos
}

// Events are a Vue component's: those it says it sends (defineEmits, the
// emits option, a defineModel's update), and where it sends one.
type Events struct{ Declared, Sent []Named }

// EventsIn is the events of source, a component in lang, with l its lines
// and nested ranges when the caller has them.
func EventsIn(lang, source string, l Lines) Events {
	var e Events
	if !syntax.Holds(lang) {
		return e
	}
	l = l.of(lang, source)
	for _, n := range l.Nested.Nested {
		if !scripts[n.Lang] {
			continue
		}
		text := syntax.Mask(l.Lines, n)
		if !strings.Contains(text, "mit") && !strings.Contains(text, "defineModel") { // emit, $emit, defineEmits, emits
			continue
		}
		s := newNestedSteps(l.Lines, n)
		if s.root != nil {
			e.read(s, s.root)
		}
		s.release()
	}
	return e
}

func (e *Events) read(s *steps, n *gotreesitter.Node) {
	switch n.Type(s.lang) {
	case "call_expression":
		e.call(s, n)
	case "pair": // the options API's emits: […], in the component's own object
		if key, value := n.ChildByFieldName("key", s.lang), n.ChildByFieldName("value", s.lang); key != nil && value != nil && s.text(key) == "emits" && s.options(n.Parent()) {
			e.names(s, value)
		}
	}
	for i := range n.NamedChildCount() {
		e.read(s, n.NamedChild(i))
	}
}

// options reports an object that is what the module exports as its
// component, as it is or given to defineComponent.
func (s *steps) options(n *gotreesitter.Node) bool {
	for range 2 {
		if n = n.Parent(); n == nil {
			return false
		}
		if n.Type(s.lang) == "arguments" {
			n = n.Parent()
		}
		if n.Type(s.lang) == "export_statement" {
			return true
		}
	}
	return false
}

func (e *Events) call(s *steps, n *gotreesitter.Node) {
	f, args := n.ChildByFieldName("function", s.lang), n.ChildByFieldName("arguments", s.lang)
	if f == nil || args == nil {
		return
	}
	var first *gotreesitter.Node
	if args.NamedChildCount() > 0 {
		first = args.NamedChild(0)
	}
	name := s.text(f)
	switch name[strings.LastIndexByte(name, '.')+1:] {
	case "defineEmits":
		if first != nil {
			e.names(s, first)
		}
		if types := n.ChildByFieldName("type_arguments", s.lang); types != nil && types.NamedChildCount() > 0 {
			e.types(s, types.NamedChild(0), 0)
		}
	case "defineModel":
		model := Named{Name: "modelValue", At: s.nodeSpan(f).From}
		if given, ok := s.literal(first); ok {
			model = given
		}
		model.Name = "update:" + model.Name
		e.Declared = append(e.Declared, model)
	case "emit", "$emit":
		if sent, ok := s.literal(first); ok {
			e.Sent = append(e.Sent, sent)
		}
	}
}

// literal is the text of n, a string.
func (s *steps) literal(n *gotreesitter.Node) (Named, bool) {
	if n == nil || n.Type(s.lang) != "string" {
		return Named{}, false
	}
	text := s.text(n)
	if len(text) < 3 {
		return Named{}, false
	}
	at := s.nodeSpan(n).From
	at.Col++
	return Named{Name: text[1 : len(text)-1], At: at}, true
}

// key keeps the event a property is called by.
func (e *Events) key(s *steps, n *gotreesitter.Node) {
	if n == nil {
		return
	}
	if given, ok := s.literal(n); ok {
		e.Declared = append(e.Declared, given)
	} else if name := s.text(n); name != "" && !strings.HasPrefix(name, "[") {
		e.Declared = append(e.Declared, Named{Name: name, At: s.nodeSpan(n).From})
	}
}

// names keeps the events of a list or an object of them.
func (e *Events) names(s *steps, n *gotreesitter.Node) {
	kind := n.Type(s.lang)
	if kind != "array" && kind != "object" {
		return
	}
	for i := range n.NamedChildCount() {
		c := n.NamedChild(i)
		switch {
		case kind == "array":
			if given, ok := s.literal(c); ok {
				e.Declared = append(e.Declared, given)
			}
		case c.Type(s.lang) == "pair":
			e.key(s, c.ChildByFieldName("key", s.lang))
		case c.Type(s.lang) == "method_definition":
			e.key(s, c.ChildByFieldName("name", s.lang))
		}
	}
}

// types keeps the events n, defineEmits' type, tells of: its calls' first
// parameter, or its properties; a type of the same file is looked up.
func (e *Events) types(s *steps, n *gotreesitter.Node, depth int) {
	switch n.Type(s.lang) {
	case "type_identifier":
		if of := s.typeNamed(s.text(n)); of != nil && depth < 8 {
			e.types(s, of, depth+1)
		}
	case "intersection_type", "parenthesized_type":
		for i := range n.NamedChildCount() {
			e.types(s, n.NamedChild(i), depth)
		}
	case "function_type":
		e.parameter(s, n)
	case "object_type", "interface_body":
		for i := range n.NamedChildCount() {
			switch c := n.NamedChild(i); c.Type(s.lang) {
			case "call_signature":
				e.parameter(s, c)
			case "property_signature", "method_signature":
				e.key(s, c.ChildByFieldName("name", s.lang))
			}
		}
	}
}

// parameter keeps the events a call's first parameter may be.
func (e *Events) parameter(s *steps, n *gotreesitter.Node) {
	ps := n.ChildByFieldName("parameters", s.lang)
	if ps == nil || ps.NamedChildCount() == 0 {
		return
	}
	of := ps.NamedChild(0).ChildByFieldName("type", s.lang)
	if of == nil {
		return
	}
	var strings func(n *gotreesitter.Node)
	strings = func(n *gotreesitter.Node) {
		if given, ok := s.literal(n); ok {
			e.Declared = append(e.Declared, given)
			return
		}
		for i := range n.NamedChildCount() {
			strings(n.NamedChild(i))
		}
	}
	strings(of)
}

// typeNamed is the body of the interface or type called name at the top
// level.
func (s *steps) typeNamed(name string) *gotreesitter.Node {
	for i := range s.root.NamedChildCount() {
		n := s.root.NamedChild(i)
		if d := n.ChildByFieldName("declaration", s.lang); n.Type(s.lang) == "export_statement" && d != nil {
			n = d
		}
		if id := n.ChildByFieldName("name", s.lang); id == nil || s.text(id) != name {
			continue
		}
		switch n.Type(s.lang) {
		case "interface_declaration":
			return n.ChildByFieldName("body", s.lang)
		case "type_alias_declaration":
			return n.ChildByFieldName("value", s.lang)
		}
	}
	return nil
}

// At is the event written at pos, a caret.
func (e Events) At(pos buffer.Pos) (string, bool) {
	for _, n := range slices.Concat(e.Declared, e.Sent) {
		if (Span{From: n.At, To: buffer.Pos{Line: n.At.Line, Col: n.At.Col + len(n.Name)}}).holds(pos) {
			return n.Name, true
		}
	}
	return "", false
}

// EventName is an event's name as Vue compares it, without an attribute's
// "@" and modifiers: a template may write changeLang as change-lang. ok is
// false for an attribute that listens to nothing by name.
func EventName(attribute string) (string, bool) {
	name, ok := strings.CutPrefix(attribute, "@")
	if !ok {
		if name, ok = strings.CutPrefix(attribute, "v-on:"); !ok {
			return "", false
		}
	}
	name, _, _ = strings.Cut(name, ".")
	return SameEvent(name), name != "" && name[0] != '['
}

// SameEvent is name in one spelling: two names are one event when theirs
// are the same.
func SameEvent(name string) string {
	var b strings.Builder
	for i, r := range name {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				b.WriteByte('-')
			}
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}
