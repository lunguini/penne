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
// emits option, a defineModel's update), and where it sends one. Takes is
// what a listener is given, by the event's one spelling (SameEvent): as
// declared, else as it is sent; an event it says nothing of is not in it.
type Events struct {
	Declared, Sent []Named
	Takes          map[string][]Param
	// Props are the component's own, those of its models among them.
	Props []Named
}

// take keeps what the event name gives its listener.
func (e *Events) take(name string, ps []Param) {
	if e.Takes == nil {
		e.Takes = map[string][]Param{}
	}
	if _, ok := e.Takes[SameEvent(name)]; !ok && name != "" {
		e.Takes[SameEvent(name)] = ps
	}
}

// EventsIn is the events of source, a component in lang, with l its lines
// and nested ranges when the caller has them.
func EventsIn(lang, source string, l Lines) (e Events) {
	if !syntax.Holds(lang) {
		return e
	}
	sent := Events{} // what it is sent with counts where nothing declares it
	defer func() {
		for name, ps := range sent.Takes {
			e.take(name, ps)
		}
	}()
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
			e.read(s, s.root, &sent)
		}
		s.release()
	}
	return e
}

func (e *Events) read(s *steps, n *gotreesitter.Node, sent *Events) {
	switch n.Type(s.lang) {
	case "call_expression":
		e.call(s, n, sent)
	case "pair": // the options API's emits: […] and props: […], in the component's own object
		if key, value := n.ChildByFieldName("key", s.lang), n.ChildByFieldName("value", s.lang); key != nil && value != nil && s.options(n.Parent()) {
			switch s.text(key) {
			case "emits":
				e.names(s, value)
			case "props":
				e.props(func(of *Events) { of.names(s, value) })
			}
		}
	}
	for i := range n.NamedChildCount() {
		e.read(s, n.NamedChild(i), sent)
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

func (e *Events) call(s *steps, n *gotreesitter.Node, sent *Events) {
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
		e.listed(s, n, first)
	case "defineProps":
		e.props(func(of *Events) { of.listed(s, n, first) })
	case "defineModel":
		model := Named{Name: "modelValue", At: s.nodeSpan(f).From}
		if given, ok := s.literal(first); ok {
			model = given
			e.Props = append(e.Props, given)
		}
		model.Name = "update:" + model.Name
		e.Declared = append(e.Declared, model)
		if types := n.ChildByFieldName("type_arguments", s.lang); types != nil && types.NamedChildCount() > 0 {
			e.take(model.Name, []Param{{Name: "value", Type: s.text(types.NamedChild(0))}})
		}
	case "emit", "$emit":
		if name, ok := s.literal(first); ok {
			e.Sent = append(e.Sent, name)
			sent.take(name.Name, s.arguments(args, 1))
		}
	}
}

// listed keeps the names n, a macro's call, is given: by its argument first,
// or its type.
func (e *Events) listed(s *steps, n, first *gotreesitter.Node) {
	if first != nil {
		e.names(s, first)
	}
	if types := n.ChildByFieldName("type_arguments", s.lang); types != nil && types.NamedChildCount() > 0 {
		e.types(s, types.NamedChild(0), 0)
	}
}

// props keeps as props what read finds: they are listed as events are.
func (e *Events) props(read func(*Events)) {
	var of Events
	read(&of)
	e.Props = append(e.Props, of.Declared...)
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

// key keeps the event a property is called by; says is what the property
// says of it.
func (e *Events) key(s *steps, n, says *gotreesitter.Node) {
	if n == nil {
		return
	}
	before := len(e.Declared)
	defer func() {
		if ps, ok := s.payload(says); ok && len(e.Declared) > before {
			e.take(e.Declared[before].Name, ps)
		}
	}()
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
			e.key(s, c.ChildByFieldName("key", s.lang), c.ChildByFieldName("value", s.lang))
		case c.Type(s.lang) == "method_definition":
			e.key(s, c.ChildByFieldName("name", s.lang), c)
		}
	}
}

// payload is what a listener takes, by what an event's property says: a
// function's parameters or a tuple's members. ok is false when it does not.
func (s *steps) payload(n *gotreesitter.Node) ([]Param, bool) {
	if n == nil {
		return nil, false
	}
	switch n.Type(s.lang) {
	case "type_annotation", "parenthesized_type":
		if n.NamedChildCount() > 0 {
			return s.payload(n.NamedChild(0))
		}
	case "tuple_type":
		return s.takes(n), true
	case "function_type", "arrow_function", "function_expression", "method_definition", "method_signature":
		if ps := n.ChildByFieldName("parameters", s.lang); ps != nil {
			return s.takes(ps), true
		}
	}
	return nil, false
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
			case "property_signature":
				e.key(s, c.ChildByFieldName("name", s.lang), c.ChildByFieldName("type", s.lang))
			case "method_signature":
				e.key(s, c.ChildByFieldName("name", s.lang), c)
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
			e.take(given.Name, s.takes(ps)[1:])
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
