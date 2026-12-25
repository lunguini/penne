package app

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.lsp.dev/uri"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/modules"
	"github.com/lunguini/penne/internal/symbols"
)

// A rename in JavaScript, TypeScript and Vue. TypeScript renames one name
// and leaves the others that are written with it: a function that a
// composable returns becomes { addChip: pickChip }, an import { useChips as
// useTags }. (Asked for renames without aliases it renames both, wherever
// the text is one, and scrollTo({ left }) loses its option in silence.) So
// it is asked for each name by itself, and Penne says which belong
// together: an import and what it imports, what a composable or a store
// gives back and its users' names. A property that is another's keeps its
// name. An event is a word in strings and templates, which no server
// renames: its places are those of Find Usages (modules.EventUsages). The
// update:x event of a component's model is the prop x with a word before
// it: the two are renamed together, from either.

const (
	// widenTimeout bounds asking for the names that go along.
	widenTimeout = 20 * time.Second
	// maxNames is how many names are followed: past it, they keep theirs.
	maxNames = 400
)

// nameRole is what a place writes, beside the name renamed.
type nameRole uint8

const (
	roleInside  nameRole = 1 << iota // what the file calls it: a variable, an import's own name
	roleOutside                      // what others know it by: a property, an exported name
)

// renamedPlace is a place of the rename. One that names two things at once
// is written out ("total: sum") until both are renamed.
type renamedPlace struct {
	lsp.FileRange
	has  nameRole
	seen bool // what goes along with it was looked for
}

// both reports that nothing at p keeps the old name.
func (p *renamedPlace) both() bool { return p.has == roleInside|roleOutside }

// alias reports p in an import or an export: total as sum.
func (p *renamedPlace) alias() bool {
	return strings.HasSuffix(p.Before, " as ") || strings.HasPrefix(p.After, " as ")
}

// beside reports that what a rename writes around the new name at f is the
// old one, as another name for the same thing. Other text is the place's own:
// a template's :total becomes :sum="total".
func beside(f lsp.FileRange) bool {
	ends := func(s string) bool { return strings.HasSuffix(s, ": ") || strings.HasSuffix(s, " as ") }
	starts := func(s string) bool { return strings.HasPrefix(s, ": ") || strings.HasPrefix(s, " as ") }
	return ends(f.Before) || starts(f.After)
}

type placeKey struct {
	file string
	at   lsp.Position
}

// scriptRename collects the places of a rename to name.
type scriptRename struct {
	ask    *scriptAsk
	server *lsp.Service
	name   string
	places map[placeKey]*renamedPlace
	queue  []*renamedPlace // those that keep a name beside the new one
}

func (r *scriptRename) add(found []lsp.FileRange) {
	for _, f := range found {
		f.File = filepath.Clean(filepath.FromSlash(f.File))
		k := placeKey{f.File, f.Range.Start}
		p := r.places[k]
		if p == nil {
			p = &renamedPlace{FileRange: f}
			r.places[k] = p
		}
		was := p.has
		switch {
		case !beside(f):
			p.has = roleInside | roleOutside
		case f.Before != "":
			p.has |= roleInside
		default:
			p.has |= roleOutside
		}
		if p.has != was && !p.both() {
			r.queue = append(r.queue, p)
		}
	}
}

// read is a server's edit as places; false when it is written in a way that
// is not known.
func (r *scriptRename) read(edit lsp.WorkspaceEdit) bool {
	var found []lsp.FileRange
	for _, file := range edit.Files {
		u, err := uri.Parse(file.URI)
		if err != nil || !u.IsFile() {
			return false
		}
		for _, e := range file.Edits {
			f := lsp.FileRange{File: u.FsPath(), Range: e.Range}
			if e.NewText != r.name {
				before, last := strings.CutSuffix(e.NewText, r.name)
				after, first := strings.CutPrefix(e.NewText, r.name)
				switch {
				case last && beside(lsp.FileRange{Before: before}):
					f.Before = before
				case first:
					f.After = after
				default:
					return false
				}
			}
			found = append(found, f)
		}
	}
	r.add(found)
	return true
}

// ours reports file as the project's, not a package's.
func (r *scriptRename) ours(file string) bool {
	return !strings.Contains(filepath.ToSlash(file), "/node_modules/") &&
		slices.ContainsFunc(r.ask.roots, func(root string) bool { _, ok := within(root, file); return ok })
}

func (r *scriptRename) placeOf(f lsp.FileRange) modules.Place {
	return modules.Place{File: f.File, At: buffer.Pos{Line: int(f.Range.Start.Line), Col: lsp.ByteColumn(r.ask.r.Line(f.File, int(f.Range.Start.Line)), f.Range.Start.Character)}}
}

// follow asks for the names that go along with those renamed, until none is
// left. One that the server does not answer for keeps its name, which the
// place then says; only running out of time fails the rename.
func (r *scriptRename) follow(ctx context.Context) error {
	for n := 0; len(r.queue) > 0 && n < maxNames; n++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p := r.queue[0]
		r.queue = r.queue[1:]
		if p.both() || p.seen {
			continue
		}
		p.seen = true
		var found []lsp.FileRange
		var err error
		switch inside := p.has == roleInside; {
		case inside && p.alias():
			found, err = r.imported(ctx, p)
		case inside:
			found, err = r.givenBack(ctx, p)
		case !p.alias() && r.ask.r.Shorthand(r.placeOf(p.FileRange)) && !r.ask.r.GivenBack(r.placeOf(p.FileRange)):
			continue // an object made for someone: its variable has a life of its own
		default:
			found, err = r.server.RenamePlaces(ctx, p.File, p.Range.Start)
		}
		if err == nil {
			r.add(found)
		}
	}
	return ctx.Err()
}

// imported is the name p imports, renamed where the project declares it.
func (r *scriptRename) imported(ctx context.Context, p *renamedPlace) ([]lsp.FileRange, error) {
	at, err := r.server.DefinitionPlaces(ctx, p.File, p.Range.Start)
	if err != nil || len(at) == 0 || slices.ContainsFunc(at, func(d lsp.FileRange) bool { return !r.ours(d.File) }) {
		return nil, err
	}
	return r.server.RenamePlaces(ctx, at[0].File, at[0].Range.Start)
}

// givenBack is the property p takes from or gives to a variable of its name,
// renamed with all its users, when a function of the project is there to
// give it back; nothing when it is another's.
func (r *scriptRename) givenBack(ctx context.Context, p *renamedPlace) ([]lsp.FileRange, error) {
	refs, err := r.server.ReferencePlaces(ctx, p.File, p.Range.Start)
	if err != nil || slices.ContainsFunc(refs, func(f lsp.FileRange) bool { return !r.ours(f.File) }) ||
		!slices.ContainsFunc(refs, func(f lsp.FileRange) bool { return r.ask.r.GivenBack(r.placeOf(f)) }) {
		return nil, err
	}
	var found []lsp.FileRange
	has := map[placeKey]bool{}
	for _, f := range refs {
		f.File = filepath.Clean(filepath.FromSlash(f.File))
		k := placeKey{f.File, f.Range.Start}
		if r.places[k] == nil && !has[k] {
			more, err := r.server.RenamePlaces(ctx, f.File, f.Range.Start)
			if err != nil {
				return nil, err
			}
			for _, m := range more {
				has[placeKey{filepath.Clean(filepath.FromSlash(m.File)), m.Range.Start}] = true
			}
			if !has[k] {
				return nil, nil // it is written in a way the rename does not reach
			}
			found = append(found, more...)
		}
		found = append(found, lsp.FileRange{File: f.File, Range: f.Range, After: ": "}) // by the property's name; the variable's is its own rename
	}
	return found, nil
}

// kept is how many places keep the old name beside the new one.
func (r *scriptRename) kept() int {
	n := 0
	for _, p := range r.places {
		if !p.both() {
			n++
		}
	}
	return n
}

// updates adds, for the props of components among the places, their update
// events with their listeners, and is how many files listen to one on a
// component that is not known. sure asks that every v-model of the prop is
// among the places too.
func (r *scriptRename) updates(sure bool) (unsure int, err error) {
	var events []modules.Place
	for _, p := range r.places {
		if at, ok := r.ask.r.UpdateOf(r.placeOf(p.FileRange)); ok {
			events = append(events, at)
		}
	}
	files := map[string]bool{}
	for _, at := range events {
		places, ok := r.ask.usagesOf(at)
		if !ok {
			return 0, errModelEvent
		}
		for _, p := range places.Unsure {
			files[p.File] = true
		}
		for _, p := range places.Models {
			if sure && r.places[r.keyOf(p)] == nil {
				return 0, errModelEvent
			}
		}
		for _, p := range slices.Concat(places.Declared, places.Used) {
			line := r.ask.r.Line(p.File, p.At.Line)
			word := eventWord.FindString(line[min(p.At.Col, len(line)):])
			name, says := strings.CutPrefix(word, "update:")
			if !says { // defineModel('x'), which the prop's rename has
				if r.places[r.keyOf(p)] == nil {
					return 0, errModelEvent
				}
				continue
			}
			p.At.Col += len(word) - len(name)
			from := r.keyOf(p)
			to := lsp.Position{Line: from.at.Line, Character: lsp.UTF16Column(line, p.At.Col+len(name))}
			r.add([]lsp.FileRange{{File: p.File, Range: lsp.Range{Start: from.at, End: to}}})
		}
	}
	if sure && len(events) == 0 {
		return 0, errModelEvent
	}
	return len(files), nil
}

func (r *scriptRename) keyOf(p modules.Place) placeKey {
	return placeKey{filepath.Clean(p.File), lsp.Position{Line: uint32(p.At.Line), Character: lsp.UTF16Column(r.ask.r.Line(p.File, p.At.Line), p.At.Col)}}
}

// edit is the rename as one edit, its files' URIs as the server wrote them
// in was.
func (r *scriptRename) edit(was lsp.WorkspaceEdit) lsp.WorkspaceEdit {
	uris := map[string]lsp.FileEdit{}
	for _, f := range was.Files {
		if u, err := uri.Parse(f.URI); err == nil {
			uris[filepath.Clean(u.FsPath())] = lsp.FileEdit{URI: f.URI, Version: f.Version}
		}
	}
	places := make([]*renamedPlace, 0, len(r.places))
	for _, p := range r.places {
		places = append(places, p)
	}
	slices.SortFunc(places, func(a, b *renamedPlace) int {
		return cmp.Or(strings.Compare(a.File, b.File), cmp.Compare(a.Range.Start.Line, b.Range.Start.Line), cmp.Compare(a.Range.Start.Character, b.Range.Start.Character))
	})
	var out lsp.WorkspaceEdit
	for i, p := range places {
		if i == 0 || places[i-1].File != p.File {
			file, ok := uris[p.File]
			if !ok {
				file.URI = uri.File(p.File).String()
			}
			out.Files = append(out.Files, file)
		}
		text := r.spelled(p)
		if !p.both() || !beside(p.FileRange) {
			text = p.Before + text + p.After
		}
		file := &out.Files[len(out.Files)-1]
		file.Edits = append(file.Edits, lsp.TextEdit{Range: p.Range, NewText: text})
	}
	return out
}

// spelled is the new name as p writes the old one: a template may say
// user-name for userName.
func (r *scriptRename) spelled(p *renamedPlace) string {
	line := r.ask.r.Line(p.File, int(p.Range.Start.Line))
	from, to := lsp.ByteColumn(line, p.Range.Start.Character), lsp.ByteColumn(line, p.Range.End.Character)
	if p.Range.Start.Line == p.Range.End.Line && from < to && strings.Contains(line[from:to], "-") {
		return symbols.SameEvent(r.name)
	}
	return r.name
}

// widen is edit, a server's rename of one name to name, with the names that
// go along with it; kept is how many places keep the old one beside it, and
// unseen how many files keep it. An edit of a server that is not
// TypeScript's comes back as it is.
func (a *scriptAsk) widen(ctx context.Context, server *lsp.Service, edit lsp.WorkspaceEdit, name string) (renamed, error) {
	r := &scriptRename{ask: a, server: server, name: name, places: map[placeKey]*renamedPlace{}}
	if !r.read(edit) {
		return renamed{WorkspaceEdit: edit}, nil
	}
	return r.whole(ctx, edit, false)
}

// whole is the rename with all that goes along with the places it has.
func (r *scriptRename) whole(ctx context.Context, was lsp.WorkspaceEdit, sure bool) (renamed, error) {
	if len(r.queue) > 0 {
		if err := r.follow(ctx); err != nil {
			return renamed{WorkspaceEdit: was}, err
		}
	}
	unseen, err := r.updates(sure)
	return renamed{WorkspaceEdit: r.edit(was), kept: r.kept(), unseen: unseen}, err
}

// modelEdit renames the prop whose update event is at the caret to name,
// with the event and every v-model of it. ok is false where the caret is at
// no such event; one whose prop or v-models are not certain is refused.
func (a *scriptAsk) modelEdit(ctx context.Context, server *lsp.Service, name string) (out renamed, ok bool, err error) {
	prop, model, ok := a.r.ModelProp(a.file, a.at)
	if !model {
		return renamed{}, false, nil
	}
	if !ok {
		return renamed{}, true, errModelEvent
	}
	r := &scriptRename{ask: a, server: server, name: modules.Camel(name, false), places: map[placeKey]*renamedPlace{}}
	at := r.keyOf(prop)
	found, err := server.RenamePlaces(ctx, prop.File, at.at)
	if err != nil {
		return renamed{}, true, err
	}
	r.add(found)
	if r.places[at] == nil || slices.ContainsFunc(found, func(f lsp.FileRange) bool { return !r.ours(f.File) }) {
		return renamed{}, true, errModelEvent
	}
	out, err = r.whole(ctx, lsp.WorkspaceEdit{}, true)
	return out, true, err
}

// errModelEvent refuses to rename an event that a v-model listens to by its
// own name, where what that names is not certain.
var errModelEvent = errors.New("v-model listens to it by its name")

// eventEdit renames the component's event at the caret to name, everywhere
// Find Usages finds it, each place spelled as it was: change-lang stays in
// hyphens and changeLang without. unsure is how many files listen to an
// event of that name on a component that is not known. ok is false where the
// caret is at no event.
func (a *scriptAsk) eventEdit(name string) (edit lsp.WorkspaceEdit, unsure int, ok bool) {
	places, ok := a.eventPlaces()
	if !ok {
		return lsp.WorkspaceEdit{}, 0, false
	}
	type word struct {
		modules.Place
		line, text string
	}
	var words []word
	bare := false // declared as a property's name, which has no hyphens: { pick: [] }
	for i, p := range slices.Concat(places.Declared, places.Used) {
		line := a.r.Line(p.File, p.At.Line)
		col := min(p.At.Col, len(line))
		w := word{p, line, eventWord.FindString(line[col:])}
		if w.text != "" {
			words = append(words, w)
		}
		bare = bare || i < len(places.Declared) && (col == 0 || !strings.ContainsRune("'\"`", rune(line[col-1])))
	}
	slices.SortFunc(words, func(a, b word) int {
		return cmp.Or(strings.Compare(a.File, b.File), cmp.Compare(a.At.Line, b.At.Line), cmp.Compare(a.At.Col, b.At.Col))
	})
	for i, w := range words {
		text, before := name, w.line[:w.At.Col]
		listens := strings.HasSuffix(before, "@") || strings.HasSuffix(before, "v-on:")
		switch {
		case strings.Contains(w.text, "-"):
			text = symbols.SameEvent(name)
		case bare && !listens, strings.ToLower(w.text) != w.text:
			text = modules.Camel(name, false)
		}
		if i == 0 || words[i-1].File != w.File {
			edit.Files = append(edit.Files, lsp.FileEdit{URI: uri.File(w.File).String()})
		}
		at := func(col int) lsp.Position {
			return lsp.Position{Line: uint32(w.At.Line), Character: lsp.UTF16Column(w.line, col)}
		}
		file := &edit.Files[len(edit.Files)-1]
		file.Edits = append(file.Edits, lsp.TextEdit{Range: lsp.Range{Start: at(w.At.Col), End: at(w.At.Col + len(w.text))}, NewText: text})
	}
	files := map[string]bool{}
	for _, p := range places.Unsure {
		files[p.File] = true
	}
	return edit, len(files), true
}

// updateEvent is an update: event in quotes or listened to, the name of the
// model after it.
var updateEvent = regexp.MustCompile(`(?:['"\x60@]|v-on:)update:([\w$-]+)`)

// modelName is the model's name in the update: event around col of line.
func modelName(line string, col int) (from, to int, ok bool) {
	for _, m := range updateEvent.FindAllStringSubmatchIndex(line, -1) {
		if start := m[2] - len("update:"); col >= start && col <= m[3] {
			return m[2], m[3], true
		}
	}
	return 0, 0, false
}

// hyphened is the name with hyphens around col of line, where it is an
// event's: listened to in a template, or in quotes. ok is false for others,
// such as a subtraction.
func hyphened(line string, col int) (from, to int, ok bool) {
	in := func(b byte) bool { return b == '-' || b >= 0x80 || buffer.WordRune(rune(b)) }
	from = min(max(col, 0), len(line))
	to = from
	for from > 0 && in(line[from-1]) {
		from--
	}
	for to < len(line) && in(line[to]) {
		to++
	}
	name, before := line[from:to], line[:from]
	return from, to, strings.Contains(strings.Trim(name, "-"), "-") && isName(modules.Camel(name, false)) &&
		(strings.HasSuffix(before, "@") || strings.HasSuffix(before, "v-on:") ||
			before != "" && to < len(line) && before[len(before)-1] == line[to] && strings.IndexByte("'\"`", line[to]) >= 0)
}
