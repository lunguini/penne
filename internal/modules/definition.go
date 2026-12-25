package modules

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/symbols"
	"github.com/lunguini/penne/internal/syntax"
)

// Certain is where pos in file leads when the text alone says it better
// than a language server does: the file an import's path names, and what a
// component's event is declared by.
func (r *Resolver) Certain(file string, pos buffer.Pos) (Place, bool) {
	m := r.module(file)
	if path, ok := m.PathAt(pos); ok {
		to, ok := r.Resolve(file, path)
		return Place{File: to}, ok
	}
	if child, name, ok := r.event(file, pos); ok {
		return r.declaredEvent(child, name)
	}
	return Place{}, false
}

// Definition is where the name at pos in file is declared, by what the
// files say: what Certain knows, a component's tag, a name this file
// declares or imports. ok is false for what takes types to know, such as an
// object's property.
func (r *Resolver) Definition(file string, pos buffer.Pos) (Place, bool) {
	if p, ok := r.Certain(file, pos); ok {
		return p, true
	}
	m := r.module(file)
	if !m.ok || pos.Line >= len(m.lines) {
		return Place{}, false
	}
	line := m.lines[pos.Line]
	start, end := wordAt(line, pos.Col)
	if start == end {
		return Place{}, false
	}
	word, at := line[start:end], buffer.Pos{Line: pos.Line, Col: start}
	if tag, attribute, ok := m.tagAt(pos); ok {
		switch {
		case attribute == nil:
			return r.componentPlace(file, tag.Name)
		case attribute.Name == "ref" && attribute.Value == word: // the script's own name for the element
			p, ok := m.Declared[word]
			return Place{File: file, At: p}, ok
		case attribute.At.Line == pos.Line && pos.Col <= attribute.At.Col+len(attribute.Name):
			return Place{}, false
		}
	}
	if syntax.Holds(m.lang) {
		if _, code := m.nested.At(pos); !code {
			return Place{}, false // a word of the page's text
		}
	}
	if m.quoted(at) {
		return Place{}, false
	}
	before, after := strings.TrimRight(line[:start], " \t"), strings.TrimLeft(line[end:], " \t")
	if strings.HasSuffix(before, ".") && !strings.HasSuffix(before, "..") {
		from, to := wordAt(before, len(before)-1)
		if i, ok := m.Import(before[from:to]); ok && i.Name == "*" && !strings.HasSuffix(before[:from], ".") { // api.load, of import * as api
			if to, ok := r.Resolve(file, i.Path); ok {
				return r.Export(to, word)
			}
		}
		return Place{}, false
	}
	if i, ok := m.ImportAt(at, ""); ok {
		return r.Import(file, i)
	}
	if strings.HasPrefix(after, ":") && (before == "" || strings.HasSuffix(before, "{") || strings.HasSuffix(before, ",")) {
		return Place{}, false // a property's name
	}
	if to, ok := symbols.Binding(m.lang, m.text, at, word, m.Module, m.scanned()); ok {
		if i, ok := m.ImportAt(to, ""); ok {
			return r.Import(file, i)
		}
		return Place{File: file, At: to}, true
	}
	if i, ok := m.Import(word); ok && syntax.Holds(m.lang) { // the template's use of the script's import
		return r.Import(file, i)
	}
	return Place{}, false
}

// Unresolved is the module that the path or the imported name at pos in file
// is from, when there is no file for it ("": there is, or it is neither).
func (r *Resolver) Unresolved(file string, pos buffer.Pos) string {
	m := r.module(file)
	path, ok := m.PathAt(pos)
	if !ok {
		if !m.ok || pos.Line >= len(m.lines) {
			return ""
		}
		start, end := wordAt(m.lines[pos.Line], pos.Col)
		i, _ := m.ImportAt(pos, m.lines[pos.Line][start:end])
		path = i.Path
	}
	if _, found := r.Resolve(file, path); found {
		return ""
	}
	return path
}

// Declared goes on from an object's property that takes its name from a
// variable (what a store or a composable returns) to that variable.
func (r *Resolver) Declared(p Place) (Place, bool) {
	m := r.module(p.File)
	if !m.ok || p.At.Line >= len(m.lines) {
		return p, false
	}
	line := m.lines[p.At.Line]
	start, end := wordAt(line, p.At.Col)
	if after := strings.TrimLeft(line[end:], " \t"); start == end || after != "" && !strings.ContainsRune(",}/", rune(after[0])) {
		return p, false // not worth a parse
	}
	at, ok := symbols.Shorthand(m.lang, m.text, buffer.Pos{Line: p.At.Line, Col: start}, m.scanned())
	if !ok {
		return p, false
	}
	if i, ok := m.ImportAt(at, ""); ok {
		if to, ok := r.Import(p.File, i); ok {
			return to, true
		}
	}
	return Place{File: p.File, At: at}, true
}

// Shorthand reports p on an object's property that takes its name from a
// variable: { login }.
func (r *Resolver) Shorthand(p Place) bool {
	m := r.module(p.File)
	if !m.ok {
		return false
	}
	_, ok := symbols.Shorthand(m.lang, m.text, p.At, m.scanned())
	return ok
}

// GivenBack reports p on a name that a function is there to give back (a
// store's state, a composable's names: symbols.Symbol.Member), where it is
// declared or in the object returned.
func (r *Resolver) GivenBack(p Place) bool {
	m := r.module(p.File)
	if !m.ok {
		return false
	}
	if m.members == nil {
		m.members = map[buffer.Pos]bool{}
		for _, s := range symbols.Extract(m.lang, m.text) {
			if s.Member {
				m.members[buffer.Pos{Line: s.Line, Col: s.Col}] = true
			}
		}
	}
	at, ok := symbols.Shorthand(m.lang, m.text, p.At, m.scanned())
	return m.members[p.At] || ok && m.members[at]
}

// wordAt is the word around col of line, "$" a letter of it.
func wordAt(line string, col int) (start, end int) {
	word := func(b byte) bool { return b >= 0x80 || b == '$' || buffer.WordRune(rune(b)) }
	start = min(max(col, 0), len(line))
	end = start
	for start > 0 && word(line[start-1]) {
		start--
	}
	for end < len(line) && word(line[end]) {
		end++
	}
	return start, end
}

// quoted reports pos in a string or a comment.
func (m *moduleRead) quoted(pos buffer.Pos) bool {
	return symbols.LiteralAt(m.lang, m.text, buffer.Pos{Line: pos.Line, Col: pos.Col + 1}) != ""
}

// tagAt is the start tag pos is in the name or an attribute of, and that
// attribute (nil: the name).
func (m *moduleRead) tagAt(pos buffer.Pos) (syntax.Tag, *syntax.Attribute, bool) {
	in := func(at buffer.Pos, text string) bool {
		return at.Line == pos.Line && pos.Col >= at.Col && pos.Col <= at.Col+len(text)
	}
	for _, t := range m.allTags() {
		if in(t.At, t.Name) {
			return t, nil, true
		}
		for i, a := range t.Attributes {
			if in(a.At, a.Name) || a.Value != "" && in(a.ValueAt, a.Value) {
				return t, &t.Attributes[i], true
			}
		}
	}
	return syntax.Tag{}, nil, false
}

func (m *moduleRead) allTags() []syntax.Tag {
	if !m.tagged {
		m.tags, m.tagged = syntax.TagsIn(m.lang, m.lines), true
	}
	return m.tags
}

// componentPlace is where the component tag names in file is: one the file
// imports, or one the project has everywhere (GlobalComponents).
func (r *Resolver) componentPlace(file, tag string) (Place, bool) {
	names := []string{tag, Camel(tag, false), Camel(tag, true)}
	m := r.module(file)
	for _, name := range names {
		if i, ok := m.Import(name); ok {
			return r.Import(file, i)
		}
	}
	for _, global := range r.Globals {
		for _, name := range names {
			if i, ok := r.globals(global)[name]; ok {
				return r.Import(global, i)
			}
		}
	}
	return Place{}, false
}

// componentFile is the file of the component tag names in file, written in
// one.
func (r *Resolver) componentFile(file, tag string) (string, bool) {
	p, ok := r.componentPlace(file, tag)
	return p.File, ok && component(p.File)
}

// Camel is a tag's name in a script: my-card is myCard, or MyCard (upper).
func Camel(tag string, upper bool) string {
	var b strings.Builder
	for i, part := range strings.Split(tag, "-") {
		if part != "" && (i > 0 || upper) {
			part = strings.ToUpper(part[:1]) + part[1:]
		}
		b.WriteString(part)
	}
	return b.String()
}

// globalComponent is a line of a file that declares Vue's GlobalComponents,
// as the plugins that import them by themselves write it.
var globalComponent = regexp.MustCompile(`^\s*['"]?([\w$-]+)['"]?: typeof import\(['"]([^'"]+)['"]\)(?:\[['"](\w+)['"]\]|\.(\w+))`)

// globals are the components file declares for the whole project, as imports
// of its.
func (r *Resolver) globals(file string) map[string]symbols.Import {
	if g, ok := r.declares[file]; ok {
		return g
	}
	g := map[string]symbols.Import{}
	if text, ok := r.text(file); ok && strings.Contains(text, "GlobalComponents") {
		for line := range strings.SplitSeq(text, "\n") {
			if m := globalComponent.FindStringSubmatch(line); m != nil {
				g[m[1]] = symbols.Import{Name: m[3] + m[4], Local: m[1], Path: m[2]}
			}
		}
	}
	if r.declares == nil {
		r.declares = map[string]map[string]symbols.Import{}
	}
	r.declares[file] = g
	return g
}

// event is the component's event pos in file names, and the component's
// file: where it is declared or sent, or where a template listens to it.
func (r *Resolver) event(file string, pos buffer.Pos) (child, name string, ok bool) {
	m := r.module(file)
	if !m.ok || !component(file) {
		return "", "", false
	}
	if tag, a, ok := m.tagAt(pos); ok && a != nil && a.At.Line == pos.Line && pos.Col >= a.At.Col && pos.Col <= a.At.Col+len(a.Name) {
		if name, ok := symbols.EventName(a.Name); ok {
			child, ok := r.componentFile(file, tag.Name)
			return child, name, ok
		}
		return "", "", false
	}
	if name, ok := r.events(file).At(pos); ok {
		return file, symbols.SameEvent(name), true
	}
	return "", "", false
}

func (r *Resolver) events(file string) symbols.Events {
	m := r.module(file)
	if !m.evented {
		m.events, m.evented = symbols.EventsIn(m.lang, m.text, m.scanned()), true
	}
	return m.events
}

// declaredEvent is where the component in file declares the event name, or,
// when it does not say, the one place that sends it.
func (r *Resolver) declaredEvent(file, name string) (Place, bool) {
	e := r.events(file)
	is := func(n symbols.Named) bool { return symbols.SameEvent(n.Name) == name }
	if i := slices.IndexFunc(e.Declared, is); i >= 0 {
		return Place{File: file, At: e.Declared[i].At}, true
	}
	if i := slices.IndexFunc(e.Sent, is); i >= 0 && !slices.ContainsFunc(e.Sent[i+1:], is) {
		return Place{File: file, At: e.Sent[i].At}, true
	}
	return Place{}, false
}

// EventPlaces are where a component's event is written: declared, and used:
// sent, or listened to in a template. Unsure are listeners to an event of
// that name on a component whose file is not known. Name is the event in one
// spelling (symbols.SameEvent). Of an update:x event, Models are the names in
// v-model:x on the component.
type EventPlaces struct {
	Name                           string
	Declared, Used, Unsure, Models []Place
}

// EventUsages are the places of the component's event at pos in file, its
// listeners those in the templates of files. ok is false where pos is at no
// component's event.
func (r *Resolver) EventUsages(file string, pos buffer.Pos, files []string) (out EventPlaces, ok bool) {
	child, name, ok := r.event(file, pos)
	if !ok {
		return EventPlaces{}, false
	}
	out.Name = name
	e := r.events(child)
	for _, n := range e.Declared {
		if symbols.SameEvent(n.Name) == name {
			out.Declared = append(out.Declared, Place{File: child, At: n.At})
		}
	}
	for _, n := range e.Sent {
		if symbols.SameEvent(n.Name) == name {
			out.Used = append(out.Used, Place{File: child, At: n.At})
		}
	}
	if len(out.Declared)+len(out.Used) == 0 {
		return EventPlaces{}, false // a DOM event the component passes on
	}
	model, isModel := strings.CutPrefix(name, updates)
	for _, f := range files {
		if r.Stop != nil && r.Stop() {
			return EventPlaces{}, false
		}
		text, ok := r.text(f)
		if low := strings.ToLower(text); !ok || !strings.Contains(low, "@"+name) && !strings.Contains(low, "@"+strings.ReplaceAll(name, "-", "")) &&
			!strings.Contains(low, "v-on:") && (!isModel || !strings.Contains(low, "v-model:")) {
			continue
		}
		for _, t := range r.module(f).allTags() {
			for _, a := range t.Attributes {
				into := &out.Used
				if arg, ok := strings.CutPrefix(a.Name, "v-model:"); ok && isModel {
					if arg, _, _ = strings.Cut(arg, "."); symbols.SameEvent(arg) != model {
						continue
					}
					into = &out.Models
				} else if n, ok := symbols.EventName(a.Name); !ok || n != name {
					continue
				}
				at := Place{File: f, At: buffer.Pos{Line: a.At.Line, Col: a.At.Col + strings.IndexAny(a.Name, "@:") + 1}}
				if to, ok := r.componentPlace(f, t.Name); ok && to.File == child {
					*into = append(*into, at)
				} else if !ok && (t.Name == "component" || t.Name != strings.ToLower(t.Name) || strings.Contains(t.Name, "-")) {
					out.Unsure = append(out.Unsure, at)
				}
			}
		}
	}
	return out, true
}

// updates begins the name of the event a v-model listens to.
const updates = "update:"

// ModelProp is the prop that the update event at pos in file tells the new
// value of (v-model:x's update:x), where the component declares it. model is
// false where pos is at no such event; ok is false when the prop is not
// certain: v-model's own without a name, or props declared elsewhere.
func (r *Resolver) ModelProp(file string, pos buffer.Pos) (prop Place, model, ok bool) {
	child, name, found := r.event(file, pos)
	name, model = strings.CutPrefix(name, updates)
	if !found || !model {
		return Place{}, false, false
	}
	for _, p := range r.events(child).Props {
		if symbols.SameEvent(p.Name) == name {
			if ok {
				return Place{}, true, false // declared twice
			}
			prop, ok = Place{File: child, At: p.At}, true
		}
	}
	return prop, true, ok
}

// UpdateOf is a place of the update event of the prop that p, a component's,
// declares; ok is false when p is no prop or it has none.
func (r *Resolver) UpdateOf(p Place) (Place, bool) {
	if !component(p.File) {
		return Place{}, false
	}
	e := r.events(p.File)
	i := slices.IndexFunc(e.Props, func(n symbols.Named) bool { return n.At == p.At })
	if i < 0 {
		return Place{}, false
	}
	name := updates + symbols.SameEvent(e.Props[i].Name)
	for _, n := range slices.Concat(e.Declared, e.Sent) {
		if symbols.SameEvent(n.Name) == name {
			return Place{File: p.File, At: n.At}, true
		}
	}
	return Place{}, false
}

// compiled ends a package's file that only declares its types.
var compiled = regexp.MustCompile(`\.d\.[mc]?ts$`)

// Source is where the package a declaration file is in has the code of what
// p names, when it ships it as TypeScript or as a component: beside the
// declarations, in src as they are laid out in their own folder, or among
// what its index gives. The folder a build writes to says nothing of what
// was changed on the way, so the name must be there.
func (r *Resolver) Source(p Place) (Place, bool) {
	slashed := filepath.ToSlash(p.File)
	if !compiled.MatchString(slashed) || !strings.Contains(slashed, "/node_modules/") {
		return p, false
	}
	home := ""
	up(filepath.Dir(p.File), "", func(dir string) bool {
		if m, ok := readManifest(dir); ok && m.Name != "" {
			home = dir
		}
		return home != "" || filepath.Base(dir) == "node_modules"
	})
	if home == "" {
		return p, false
	}
	name := ""
	if text, ok := r.text(p.File); ok && p.At != (buffer.Pos{}) {
		if lines := strings.Split(text, "\n"); p.At.Line < len(lines) {
			start, end := wordAt(lines[p.At.Line], p.At.Col)
			name = lines[p.At.Line][start:end]
		}
	}
	if name == "_default" { // what a compiler calls one without a name
		name = "default"
	}
	written := func(file string) bool {
		if compiled.MatchString(file) {
			return false
		}
		switch filepath.Ext(file) {
		case ".ts", ".tsx", ".mts", ".cts", ".vue":
			return true
		}
		return false
	}
	rel, err := filepath.Rel(home, compiled.ReplaceAllString(p.File, ""))
	if err != nil {
		return p, false
	}
	beside := []string{rel}
	for parts := strings.Split(filepath.ToSlash(rel), "/"); len(parts) > 1; {
		parts = parts[1:]
		beside = append(beside, "src/"+strings.Join(parts, "/"))
	}
	for _, stem := range beside {
		for _, ext := range []string{"", ".ts", ".tsx", ".mts", ".vue"} {
			file := filepath.Join(home, filepath.FromSlash(stem)) + ext
			if !written(file) || !isFile(file) {
				continue
			}
			if name == "" {
				return Place{File: file}, true
			}
			if to, ok := r.named(file, name); ok {
				return to, true
			}
		}
	}
	m, _ := readManifest(home)
	for _, entry := range []string{m.Source, "src/index", "src/main", "index"} {
		if entry == "" {
			continue
		}
		file, ok := r.file(filepath.Join(home, filepath.FromSlash(entry)))
		if !ok || !written(file) {
			continue
		}
		if name == "" {
			return Place{File: file}, true
		}
		if to, ok := r.Export(file, name); ok && written(to.File) {
			return to, true
		}
	}
	return p, false
}

// named is where file declares name: at its top level, or the one
// definition in it that is called so.
func (r *Resolver) named(file, name string) (Place, bool) {
	m := r.module(file)
	if at, ok := m.Declared[name]; ok {
		return Place{File: file, At: at}, true
	}
	if name == "default" && component(file) {
		return Place{File: file, At: buffer.Pos{Line: m.Script.Line}}, true
	}
	var found []symbols.Symbol
	for _, s := range symbols.Extract(m.lang, m.text) {
		if s.Name == name {
			found = append(found, s)
		}
	}
	if len(found) != 1 {
		return Place{}, false
	}
	return Place{File: file, At: buffer.Pos{Line: found[0].Line, Col: found[0].Col}}, true
}
