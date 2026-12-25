package app

import (
	"context"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/modules"
	"github.com/lunguini/penne/internal/search"
	"github.com/lunguini/penne/internal/symbols"
)

// What Penne reads itself of JavaScript, TypeScript and the components
// around them (internal/modules) stands in for a language server that is
// missing or still reading the project, says what a server does not (an
// import's file, a component's events), and mends what one says: a name a
// store returns leads to its declaration, a package's to its source.

// scriptAsk is a request about the caret in a script, with what it needs of
// the State: it is answered off the loop, by one goroutine.
type scriptAsk struct {
	r     *modules.Resolver
	file  string // on disk
	at    buffer.Pos
	roots []string      // the workspace's folder, by each of its names
	files *symbolLister // the project's, listed by pick
	vue   []search.File
	open  map[string]buffer.Text // the open files' texts, by path on disk
}

// scriptAsk is a request about at in f; nil when f is no script, or not the
// text on disk its places are of.
func (s *State) scriptAsk(f *openFile, at buffer.Pos) *scriptAsk {
	if f == nil || !f.ready() || f.stale() || f.light() || !symbols.Script(f.lang) {
		return nil
	}
	root := s.rootAbs()
	sources := s.navigationSources()
	a := &scriptAsk{file: filepath.Clean(onDisk(root, f.path)), at: at, roots: []string{root}, open: sources, files: s.symbolFiles().list}
	a.r = &modules.Resolver{Root: s.languageRoot(f.path), Text: func(file string) (string, bool) {
		text, ok := sources[file]
		if !ok {
			return "", false
		}
		return text.String(), true
	}}
	return a
}

// pick fills vue, the project's .vue files with the open ones' texts, and
// the Resolver's Globals, the files that may declare Global components: a
// walk of every file of the project, so not on the loop (under and naming
// call it, once).
func (a *scriptAsk) pick() {
	if a.files == nil {
		return
	}
	for rel, abs := range a.files.get().files {
		switch {
		case strings.HasSuffix(rel, ".vue"):
			one := search.File{Rel: path.Base(rel), Path: filepath.Clean(abs)}
			if text, ok := a.open[one.Path]; ok {
				one.Text = &text
			}
			a.vue = append(a.vue, one)
		case strings.HasSuffix(rel, ".d.ts") && (strings.Contains(path.Base(rel), "components") || strings.Contains(path.Base(rel), "import")):
			a.r.Globals = append(a.r.Globals, filepath.Clean(abs))
		}
	}
	a.files = nil
	slices.Sort(a.r.Globals)
}

// under is a in ctx: it stops when ctx is done, and has picked the
// project's files.
func (a *scriptAsk) under(ctx context.Context) *scriptAsk {
	a.r.Stop = func() bool { return ctx.Err() != nil }
	a.pick()
	return a
}

// target is p as the lists and the editor take it.
func (a *scriptAsk) target(p modules.Place) navigationTarget {
	t := navigationTarget{path: p.File, line: p.At.Line, col: p.At.Col, text: a.r.Line(p.File, p.At.Line), onDisk: true}
	if len(a.roots) == 1 {
		if real, err := filepath.EvalSymlinks(a.roots[0]); err == nil && real != a.roots[0] {
			a.roots = append(a.roots, real)
		} else {
			a.roots = append(a.roots, a.roots[0])
		}
	}
	for _, root := range a.roots {
		if rel, ok := within(root, p.File); ok {
			t.path = rel
			break
		}
	}
	return t
}

func (a *scriptAsk) targets(places []modules.Place) []navigationTarget {
	out := make([]navigationTarget, len(places))
	for i, p := range places {
		out[i] = a.target(p)
	}
	return out
}

func (a *scriptAsk) place(t navigationTarget) modules.Place {
	return modules.Place{File: filepath.Clean(onDisk(a.roots[0], t.path)), At: buffer.Pos{Line: t.line, Col: t.col}}
}

// certain is a definition the files say better than a server.
func (a *scriptAsk) certain() (navigationResult, bool) { return a.one(a.r.Certain(a.file, a.at)) }

// definition is what the files say of the name at the caret.
func (a *scriptAsk) definition() (navigationResult, bool) {
	return a.one(a.r.Definition(a.file, a.at))
}

func (a *scriptAsk) one(p modules.Place, ok bool) (navigationResult, bool) {
	if !ok {
		return navigationResult{}, false
	}
	if source, ok := a.r.Source(p); ok {
		p = source
	}
	t := a.target(p)
	if t.col < len(t.text) {
		t.width = len(eventWord.FindString(t.text[t.col:]))
	}
	return navigationResult{targets: []navigationTarget{t}, total: 1}, true
}

// eventWord is a name, or an event's in its quotes: "update:open".
var eventWord = regexp.MustCompile(`^[\w$-]*(?::[\w$-]+)*`)

// gone is the module that the caret's path or name is from, when no file is
// found for it.
func (a *scriptAsk) gone() string { return a.r.Unresolved(a.file, a.at) }

// events are the usages of the component's event at the caret.
func (a *scriptAsk) events() (navigationResult, bool) {
	places, err := a.eventPlaces()
	if err != nil {
		return navigationResult{}, false
	}
	declared, used := a.targets(places.Declared), a.targets(places.Used)
	return navigationResult{targets: sortNavigationTargets(slices.Concat(declared, used)), total: len(declared) + len(used), declared: declared}, true
}

// eventPlaces are where the component's event at the caret is written.
func (a *scriptAsk) eventPlaces() (modules.EventPlaces, error) {
	return a.usagesOf(modules.Place{File: a.file, At: a.at})
}

// usagesOf are where the component's event at p is written: errModelEvent
// where the caret is at no component's event, the deadline's error where the
// request was given up on the way.
func (a *scriptAsk) usagesOf(p modules.Place) (modules.EventPlaces, error) {
	files := make([]string, len(a.vue))
	for i, f := range a.vue {
		files[i] = f.Path
	}
	slices.Sort(files)
	places, ok := a.r.EventUsages(p.File, p.At, files)
	if ok {
		return places, nil
	}
	if stop := a.r.Stop; stop != nil && stop() {
		return modules.EventPlaces{}, context.DeadlineExceeded
	}
	return modules.EventPlaces{}, errModelEvent
}

// typeAlias is a declaration that only gives a value another's type, as
// bundled declarations are written.
var typeAlias = regexp.MustCompile(`\bconst ([\w$]+): typeof ([\w$]+)(?:\$\d+)?;`)

// mend is where the definitions a server found lead: from an object that
// only gives a name on to what declares it, and from a package's
// declarations to its source.
func (a *scriptAsk) mend(ts []navigationTarget) []navigationTarget {
	aliased := func(t navigationTarget) bool {
		m := typeAlias.FindStringSubmatch(t.text)
		return m != nil && strings.HasPrefix(m[2], m[1])
	}
	if slices.ContainsFunc(ts, func(t navigationTarget) bool { return !aliased(t) }) {
		ts = slices.DeleteFunc(ts, aliased)
	}
	for i, t := range ts {
		p, moved := a.r.Declared(a.place(t))
		if source, ok := a.r.Source(p); ok {
			p, moved = source, true
		}
		if moved {
			ts[i] = a.target(p)
		}
	}
	return sortNavigationTargets(ts)
}

// maxThrough is how many objects that give a name on are asked about.
const maxThrough = 4

// through adds to the usages of a name those it has under the objects it is
// given on in: what a store or a composable returns is used by that
// property, which a server takes for another name.
func (a *scriptAsk) through(ctx context.Context, locations []lsp.Location, ask func(lsp.Location) ([]lsp.Location, error)) []lsp.Location {
	seen := map[lsp.Location]bool{}
	for _, l := range locations {
		seen[l] = true
	}
	asked := 0
	for i, t := range locateTargets(ctx, a.roots[0], locations, a.open) {
		if t.path == "" || asked == maxThrough {
			continue
		}
		if at, ok := a.r.Declared(a.place(t)); !ok || at.File != a.place(t).File {
			continue
		}
		asked++
		more, err := ask(locations[i])
		if err != nil {
			continue
		}
		for _, l := range more {
			if !seen[l] {
				seen[l] = true
				locations = append(locations, l)
			}
		}
	}
	return locations
}

// naming is how many .vue files have word in them.
func (a *scriptAsk) naming(ctx context.Context, word string) int {
	n := 0
	a.pick()
	search.Run(ctx, a.vue, search.Query{Text: word, Options: wholeName}, int(^uint(0)>>1), func(b search.Batch) { n += len(b.Results) })
	return n
}

// wholeName searches for a name as code writes it.
var wholeName = editor.SearchOptions{Case: true, Word: true}

// blindToVue reports that the server of f, a TypeScript or JavaScript file,
// says nothing of .vue files: it runs without the plugin of Vue's server.
func (s *State) blindToVue(f *openFile) bool {
	if f == nil || f.lang == langVue || !symbols.Script(f.lang) {
		return false
	}
	svc := s.servingService(f)
	return svc != nil && svc.plugin == ""
}

// unseenLabel says that n .vue files have the name too.
func unseenLabel(n int) string {
	return strconv.Itoa(n) + " .vue " + pluralWord(n, "file also names it", "files also name it")
}

// findNameInVue looks word up in the .vue files with the Find window.
func (s *State) findNameInVue(word string, fx flatte.Effects[State]) {
	s.openFindWindow(false, fx)
	sr := &s.findWin.search
	s.cancelFieldPaste(&sr.query)
	s.cancelFieldPaste(&sr.include)
	sr.query.SelectAll()
	sr.query.InsertText(word)
	sr.include.SelectAll()
	sr.include.InsertText("*.vue")
	sr.exclude.SelectAll()
	sr.exclude.InsertText("")
	sr.opts = wholeName
	sr.query.SelectAll()
	s.findWinChanged(fx)
}

// scriptPath reports p on a character of a quoted path that is in no word,
// where a click may still ask for the path's file.
func (s *State) scriptPath(p buffer.Pos) bool {
	f := s.currentFile()
	line := f.doc.Line(p.Line)
	return symbols.Script(f.lang) && p.Col < len(line) && strings.IndexByte("/.@~#-", line[p.Col]) >= 0
}
