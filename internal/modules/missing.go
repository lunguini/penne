package modules

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/symbols"
)

// Missing is a declaration a component lacks, as it is written in its
// <script setup>: a function, or a ref.
type Missing struct {
	Name     string
	Function bool
	Edits    []Insertion // in the text's order, no two at one place
	Caret    buffer.Pos  // once they are made: in the function's body, or the ref's value
}

// Insertion is text put in at a place.
type Insertion struct {
	At   buffer.Pos
	Text string
}

// Missing is the declaration to add for the name that starts at pos in file,
// one that a server says nothing declares; unit is a level of indentation.
// ok is false where the text says otherwise, or a component keeps its code
// another way.
func (r *Resolver) Missing(file string, pos buffer.Pos, unit string) (Missing, bool) {
	m := r.module(file)
	if !m.ok || m.lang != "vue" {
		return Missing{}, false
	}
	setup, ok := symbols.SetupIn(m.lang, m.text, m.scanned())
	if !ok {
		return Missing{}, false
	}
	if in, nested := m.nested.At(pos); nested && !in.Expr && (pos.Less(setup.Span.From) || setup.Span.To.Less(pos)) {
		return Missing{}, false // the other script does not see this one's names
	}
	use, event, ok := r.missingUse(file, pos)
	if !ok || symbols.Composable(use.Name) || strings.HasPrefix(use.Name, "$") {
		return Missing{}, false
	}
	if m.has(use.Name) {
		return Missing{}, false
	}
	if _, bound := symbols.Binding(m.lang, m.text, pos, use.Name, m.Module, m.scanned()); bound {
		return Missing{}, false
	}
	out := Missing{Name: use.Name, Function: use.Called || event != nil}
	typed := setup.Lang != "javascript"
	semi := ""
	if setup.Semi {
		semi = ";"
	}
	if out.Function {
		ps := use.Args
		if !use.Called {
			ps = event
		}
		head := "function "
		if use.Awaits {
			head = "async function "
		}
		lead := "\n\n"
		if setup.Last == setup.Span.From { // nothing is written yet
			lead = "\n"
		}
		text := lead + setup.Indent + head + use.Name + "(" + parameters(ps, typed) + ") {\n" + setup.Indent + unit
		at := len(text)
		text += "\n" + setup.Indent + "}"
		if setup.Last.Line == setup.Span.To.Line {
			text += "\n"
		}
		out.insert([]Insertion{{setup.Last, text}}, 0, at)
		return out, true
	}
	if pos.Less(setup.Span.To) && !pos.Less(setup.Span.From) {
		return Missing{}, false // the script itself would read it before it is there, or not
	}
	imported := ""
	if !m.has("ref") && !setup.Bare && !r.givesRef() {
		imported = "ref"
	}
	declaration := setup.Indent + "const " + use.Name + " = ref("
	var edits []Insertion
	if imported != "" && setup.Vue != (buffer.Pos{}) {
		edits, imported = append(edits, Insertion{setup.Vue, ", ref"}), ""
	}
	if imported != "" {
		imported = "\n" + setup.Indent + "import { ref } from " + setup.Quote + "vue" + setup.Quote + semi
	}
	var here Insertion
	switch {
	case setup.Refs != (buffer.Pos{}):
		if imported != "" { // refs that are not Vue's, or an import given another way
			at := setup.Imports
			if at == (buffer.Pos{}) {
				at = setup.Span.From
			}
			edits = append(edits, Insertion{at, imported})
		}
		here = Insertion{setup.Refs, "\n" + declaration}
	case setup.Imports != (buffer.Pos{}):
		here = Insertion{setup.Imports, imported + "\n\n" + declaration}
	case imported != "":
		here = Insertion{setup.Span.From, imported + "\n\n" + declaration}
	default:
		here = Insertion{setup.Span.From, "\n" + declaration}
	}
	at := len(here.Text)
	here.Text += ")" + semi
	if here.At == setup.Span.From && setup.Last != setup.Span.From || here.At.Line == setup.Span.To.Line {
		here.Text += "\n"
	}
	out.insert(append(edits, here), len(edits), at)
	return out, true
}

// insert keeps edits, with the caret at byte at of edit i's text, which is
// past a line break of its own.
func (m *Missing) insert(edits []Insertion, i, at int) {
	here := edits[i]
	before := here.Text[:at]
	m.Caret = buffer.Pos{Line: here.At.Line + strings.Count(before, "\n"), Col: len(before) - strings.LastIndexByte(before, '\n') - 1}
	for _, e := range edits {
		if e.At.Less(here.At) {
			m.Caret.Line += strings.Count(e.Text, "\n")
		}
	}
	slices.SortFunc(edits, func(a, b Insertion) int {
		if a.At.Less(b.At) {
			return -1
		}
		return 1
	})
	m.Edits = edits
}

// has reports that the scripts declare or import name.
func (m *moduleRead) has(name string) bool {
	_, declared := m.Declared[name]
	_, imported := m.Import(name)
	return declared || imported
}

// missingUse is how the name at pos is used; event is what the event gives
// that the name is the whole handler of, not nil then.
func (r *Resolver) missingUse(file string, pos buffer.Pos) (use symbols.Use, event []symbols.Param, ok bool) {
	m := r.module(file)
	tag, a, inTag := m.tagAt(pos)
	if inTag && a == nil {
		return use, nil, false
	}
	if inTag && a.At.Line == pos.Line && pos.Col <= a.At.Col+len(a.Name) { // :total alone is :total="total"
		name, bound := strings.CutPrefix(strings.TrimPrefix(a.Name, "v-bind"), ":")
		name, _, _ = strings.Cut(name, ".")
		return symbols.Use{Name: Camel(name, false)}, nil, bound && a.Value == "" && propName.MatchString(name)
	}
	if use, ok = symbols.UseAt(m.lang, m.text, pos, m.scanned()); !ok || !inTag {
		return use, nil, ok
	}
	name, listens := symbols.EventName(a.Name)
	if !listens {
		return use, nil, true
	}
	given := r.payload(file, tag.Name, name)
	if strings.TrimSpace(a.Value) == use.Name {
		return use, append([]symbols.Param{}, given...), true
	}
	for i, p := range use.Args {
		if p.Name == "$event" {
			use.Args[i] = symbols.Param{Name: "event"}
			if len(given) > 0 && !strings.HasPrefix(given[0].Name, "...") {
				use.Args[i] = given[0]
			}
		}
	}
	return use, nil, true
}

// propName is a prop's name in a template.
var propName = regexp.MustCompile(`^[A-Za-z_][\w-]*$`)

// payload is what the event name of the element or component tag in file
// gives a listener; nil when it is not known.
func (r *Resolver) payload(file, tag, name string) []symbols.Param {
	if child, ok := r.componentFile(file, tag); ok {
		events := r.events(child)
		if ps, ok := events.Takes[name]; ok {
			return ps
		}
		if slices.ContainsFunc(slices.Concat(events.Declared, events.Sent), func(n symbols.Named) bool { return symbols.SameEvent(n.Name) == name }) {
			return nil
		}
	} else if tag != strings.ToLower(tag) || strings.Contains(tag, "-") {
		return nil
	}
	if of := domEvent(name); of != "" { // the element's own, which a component passes on
		return []symbols.Param{{Name: "event", Type: of}}
	}
	return nil
}

// domEvent is the type of the browser's event name ("": not one known).
func domEvent(name string) string {
	switch name {
	case "click", "dblclick", "contextmenu", "auxclick":
		return "MouseEvent"
	case "focus", "blur", "focusin", "focusout":
		return "FocusEvent"
	case "copy", "cut", "paste":
		return "ClipboardEvent"
	case "wheel":
		return "WheelEvent"
	case "input", "change", "submit", "reset", "invalid", "select", "scroll", "load", "error", "toggle":
		return "Event"
	case "keydown", "keyup", "keypress":
		return "KeyboardEvent"
	case "drop":
		return "DragEvent"
	}
	for _, kind := range [...]string{"mouse", "pointer", "touch", "drag", "animation", "transition"} {
		if strings.HasPrefix(name, kind) {
			return strings.ToUpper(kind[:1]) + kind[1:] + "Event"
		}
	}
	return ""
}

// parameters are ps as a function lists them, with types in TypeScript.
func parameters(ps []symbols.Param, typed bool) string {
	out := make([]string, len(ps))
	for i, p := range ps {
		switch {
		case !typed:
			out[i] = strings.TrimSuffix(p.Name, "?")
		case p.Type == "" && strings.HasPrefix(p.Name, "..."):
			out[i] = p.Name + ": unknown[]"
		case p.Type == "":
			out[i] = p.Name + ": unknown"
		default:
			out[i] = p.Name + ": " + p.Type
		}
	}
	return strings.Join(out, ", ")
}

// givesRef reports that the project's build imports Vue's ref by itself: its
// plugin says so in a file of declarations, and Nuxt always does.
func (r *Resolver) givesRef() bool {
	for _, file := range r.Globals {
		if text, ok := r.text(file); ok && strings.Contains(text, "const ref: ") {
			return true
		}
	}
	text, _ := r.text(filepath.Join(r.Root, "package.json"))
	return strings.Contains(text, `"nuxt"`)
}
