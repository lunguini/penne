package app

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"
	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/syntax"
)

const (
	idNavigationAnchor = "navigation.anchor"
	idGoBack           = "navigation.back"
	idGoForward        = "navigation.forward"
	idNavigationPanel  = "navigation.panel"
	idNavigationList   = "navigation.list"
	idNavigationRow    = "navigation.row:"
	idNavigationMore   = "navigation.more" // how many more there are; a press shows a page of them
	navigationLimit    = 2000
	navigationHistory  = 100 // the places Go Back keeps
	maxLastEdits       = 30  // the edits Last Edit Location steps back through
	navigationFar      = 10  // lines a caret moves within a file for a navigation
	navigationNear     = 3   // lines within which two places in a row are one
)

const (
	navigationTimeout = 5 * time.Second
	// firstAnswer is how long a server's first answer may take: it reads
	// the project for it.
	firstAnswer = 45 * time.Second
	// navigationPatience is how long a request is out before it says so.
	navigationPatience = 400 * time.Millisecond
)

type navigationKind uint8

const (
	navigationDefinitions navigationKind = iota + 1
	navigationReferences
	navigationImplementations
	navigationTypes
	navigationDeclarations
	navigationLocations // the recent locations: where the caret was, newest first
	navigationBookmarks
	navigationBookmarkKeys
)

type navigationTarget struct {
	path     string
	line     int
	col      int // UTF-8 byte column in the target file
	text     string
	bookmark string
	label    string        // what a place that is not a line of a file is called
	width    int           // how long the name there is, where it may be more than a word (an event's)
	vue      bool          // no place: the .vue files its server knows nothing of (label)
	onDisk   bool          // line is one of the file on disk (place.onDisk)
	spans    []syntax.Span // a usage's line's colors, once read (colorUsages)
}

type navigationRow struct {
	group  string
	target int // -1 for a file header
}

type navigationPopup struct {
	kind       navigationKind
	pane       int
	anchor     buffer.Pos
	targets    []navigationTarget
	rows       []navigationRow
	listScroll // cursor: a target; top: a row
	total      int
	clipped    bool
	name       string // usages: whose
	declared   int    // usages: how many targets, the first, declare it
	button     string // Back or Forward, which it hangs from ("": the anchor)
	held       bool   // that button is still down: its release picks a row
	unseen     int    // usages: the .vue files with the name that no server looked in
}

type navigationResult struct {
	targets  []navigationTarget
	total    int
	clipped  bool
	declared []navigationTarget // where the name is declared, when asked for
	unseen   int                // usages: .vue files with the name that the server does not know
	served   bool               // a server answered
	late     bool               // it did not in time: the project's symbols did (standin.go)
	guessed  bool               // late, and the name may be another's: listed, however few
	gone     string             // nothing found: the module the name is from, or the path, that is not there
}

type rawNavigationTarget struct {
	path      string
	line      int
	character uint32
}

// What a placeRequest's places are called.
const (
	placeDefinition  = "definition"
	placeType        = "type definition"
	placeDeclaration = "declaration"
)

// placeRequest is a request for the places a name has: Go to
// Definition's, Go to Implementation's or Find Usages'.
type placeRequest struct {
	name, action string // "definition" and "Go to Definition": what the notices say
	unsupported  error  // what a server that offers none answers
	fallback     bool   // the project's symbols answer when no server can
	ask          func(ctx context.Context, svc *languageService, q lsp.PositionQuery) ([]lsp.Location, error)
	// declares asks where the name is declared as well (nil: not asked).
	declares func(ctx context.Context, svc *languageService, q lsp.PositionQuery) ([]lsp.Location, error)
	// show shows the places found (nil: showPlaceTargets).
	show func(s *State, at buffer.Pos, r navigationResult, fx flatte.Effects[State])

	// What the files themselves say, for a caret in a script (nil script:
	// it is in none): certain before a server is asked, own while none has
	// answered yet, and when it finds nothing.
	script       *scriptAsk
	certain, own func(*scriptAsk) (navigationResult, bool)
	mend         func(*scriptAsk, []navigationTarget) []navigationTarget
	unseen       string // the name to look for in .vue files the server does not know ("": it knows them)
}

// Go to Definition asks the current language server, or uses the project
// symbol index if no server is configured or available. On a link it goes
// where that leads.
func (s *State) goToDefinition(fx flatte.Effects[State]) {
	if f := s.currentFile(); f.ready() {
		if link, ok := codeLinkAt(f.openFile, f.doc.Cursor()); ok && link.leads() {
			s.closeNavigation()
			s.openCodeLink(link.target, fx)
			return
		}
	}
	s.goToPlaces(placeRequest{name: placeDefinition, action: "Go to Definition", unsupported: lsp.ErrDefinitionUnsupported, fallback: true,
		script: s.scriptAtCaret(), certain: (*scriptAsk).certain, own: (*scriptAsk).definition, mend: (*scriptAsk).mend,
		ask: func(ctx context.Context, svc *languageService, q lsp.PositionQuery) ([]lsp.Location, error) {
			locs, err := svc.service.Definition(ctx, q)
			return ownDefinitions(locs), err
		}}, fx)
}

// scriptAtCaret is scriptAsk for the caret in the file shown.
func (s *State) scriptAtCaret() *scriptAsk {
	f := s.currentFile()
	if !f.ready() {
		return nil
	}
	return s.scriptAsk(f.openFile, f.doc.Cursor())
}

// ownDefinitions are the project's own places among a name's definitions,
// when it has some beside a package's: TypeScript gives a call two, the name
// and the type that makes it callable (a Pinia store's, in pinia.d.ts).
func ownDefinitions(locs []lsp.Location) []lsp.Location {
	packaged := func(l lsp.Location) bool { return strings.Contains(l.URI, "/node_modules/") }
	if !slices.ContainsFunc(locs, func(l lsp.Location) bool { return !packaged(l) }) {
		return locs
	}
	return slices.DeleteFunc(slices.Clone(locs), packaged)
}

// Go to Implementation asks the current language server for the
// implementations of the name at the caret (IntelliJ's ⌥⌘B); the
// project's symbols have none to fall back on.
func (s *State) goToImplementation(fx flatte.Effects[State]) {
	s.goToPlaces(placeRequest{name: "implementation", action: "Go to Implementation", unsupported: lsp.ErrImplementationUnsupported,
		ask: func(ctx context.Context, svc *languageService, q lsp.PositionQuery) ([]lsp.Location, error) {
			locs, err := svc.service.Implementation(ctx, q)
			if err != nil && strings.Contains(err.Error(), "no identifier") { // gopls, off a name
				err = errNoName
			}
			return locs, err
		}}, fx)
}

// Go to Type Definition goes to the type of what is at the caret
// (IntelliJ's ⇧⌘B).
func (s *State) goToTypeDefinition(fx flatte.Effects[State]) {
	s.goToPlaces(placeRequest{name: placeType, action: "Go to Type Definition", unsupported: lsp.ErrNotOffered,
		ask: func(ctx context.Context, svc *languageService, q lsp.PositionQuery) ([]lsp.Location, error) {
			return svc.service.TypeDefinition(ctx, q)
		}}, fx)
}

// Go to Declaration goes to where a name is declared and not defined (a C
// function's header); to its definition where the server does not tell the
// two apart.
func (s *State) goToDeclaration(fx flatte.Effects[State]) {
	if !s.offersFor(s.currentFile().openFile).Declaration {
		s.goToDefinition(fx)
		return
	}
	s.goToPlaces(placeRequest{name: placeDeclaration, action: "Go to Declaration", unsupported: lsp.ErrNotOffered,
		ask: func(ctx context.Context, svc *languageService, q lsp.PositionQuery) ([]lsp.Location, error) {
			return svc.service.Declaration(ctx, q)
		}}, fx)
}

// offers is what svc's servers answer: nothing for none, or one not ready.
func (svc *languageService) offers() lsp.Offers {
	if svc == nil {
		return lsp.Offers{}
	}
	out := svc.offered
	if svc.formatter != nil {
		out.RangeFormatting = svc.formatter.offered.RangeFormatting
	}
	for _, one := range svc.others() {
		out = out.Or(one.offered)
	}
	return out
}

// offersFor is what f's server answers.
func (s *State) offersFor(f *openFile) lsp.Offers { return s.servingService(f).offers() }

// declarationItem is Go to Declaration in a menu, where the server tells it
// from the definition.
func (s *State) declarationItem(f *openFile) []flatte.MenuItem {
	if !s.offersFor(f).Declaration {
		return nil
	}
	return []flatte.MenuItem{s.commandItem(mGoToDeclaration)}
}

// typeItems are Go to Declaration and Go to Type Definition in the code's
// context menu, where there is a server for them.
func (s *State) typeItems(f *openFile) []flatte.MenuItem {
	out := s.declarationItem(f)
	if s.offersFor(f).TypeDefinition {
		out = append(out, s.commandItem(mGoToTypeDefinition))
	}
	return out
}

// errNoName is a server asked for the places of what is no name: said as
// the caret's, as the other place requests do.
var errNoName = errors.New("no name at the caret")

// errNoServer is a request the files did not answer, with no server to ask.
var errNoServer = errors.New("no language server")

func (s *State) goToPlaces(r placeRequest, fx flatte.Effects[State]) {
	f := s.currentFile().openFile
	if f == nil || !f.ready() || isPage(f.path) {
		return
	}
	word, at, named := wordUnderCaret(s.currentFile().doc)
	if !named && r.script == nil {
		s.notice = "Place the caret on a name"
		return
	}
	s.syncLanguage(fx)
	s.closeNavigation()
	seq := s.navigationSeq
	svc := s.servingService(f)
	served := svc != nil && !s.servers.missing[f.lang] && f.lspVersion != 0
	if !served && r.script == nil {
		s.noServerFor(r, at, word, fx)
		return
	}
	version, root, rootAbs, path, pane := f.lspVersion, s.root, s.rootAbs(), f.path, s.pane
	docVersion := f.doc.Version()
	uri := s.fileURI(path)
	position := lsp.TextPosition(f.doc.Text(), at)
	sources := s.navigationSources()
	first := served && !svc.answered
	timeout := navigationTimeout
	if first {
		timeout = firstAnswer
	}
	waiting := s.waitForPlaces(r, svc, first, fx)
	standIn := s.standIn(r, f, at, word)
	flatte.Latest(fx, "navigation.request", func(ctx context.Context) (navigationResult, error) {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		own := func(answer func(*scriptAsk) (navigationResult, bool)) (navigationResult, bool) {
			if r.script == nil || answer == nil {
				return navigationResult{}, false
			}
			return answer(r.script.under(ctx))
		}
		if result, ok := own(r.certain); ok {
			return result, nil
		}
		if !named {
			return navigationResult{}, errNoName
		}
		if !served || first {
			if result, ok := own(r.own); ok {
				return result, nil
			}
		}
		if !served {
			return navigationResult{gone: r.script.gone()}, errNoServer
		}
		locations, instead, err := orStandIn(ctx, func(ctx context.Context) ([]lsp.Location, error) {
			return r.ask(ctx, svc, lsp.PositionQuery{URI: uri, Version: version, At: position})
		}, standIn)
		if err != nil {
			return navigationResult{}, err
		}
		if n := len(instead.targets); n > 0 {
			return navigationResult{targets: instead.targets, total: n, late: true, guessed: !instead.certain}, nil
		}
		targets, total, clipped := navigationTargets(ctx, rootAbs, locations, sources)
		if len(targets) == 0 {
			if result, ok := own(r.own); ok {
				result.served = true
				return result, nil
			}
			if r.script != nil && r.name == placeDefinition {
				return navigationResult{served: true, gone: r.script.gone()}, nil
			}
		} else if r.script != nil && r.mend != nil && !clipped {
			targets = r.mend(r.script.under(ctx), targets)
			total = len(targets)
		}
		result := navigationResult{targets: targets, total: total, clipped: clipped, served: true}
		if r.declares != nil {
			if at, err := r.declares(ctx, svc, lsp.PositionQuery{URI: uri, Version: version, At: position}); err == nil { // else it is listed with the usages
				result.declared, _, _ = navigationTargets(ctx, rootAbs, at, sources)
			}
		}
		if r.script != nil && r.unseen != "" {
			result.unseen = r.script.naming(ctx, r.unseen)
		}
		return result, ctx.Err()
	}, func(s *State, result navigationResult, err error) {
		if s.navigationSeq != seq {
			return
		}
		s.navigationWait.stop()
		if s.notice == waiting {
			s.notice = ""
		}
		if result.served {
			svc.answered = true
		}
		if s.root != root || s.pane != pane || s.currentFile().openFile != f || s.files[path] != f || f.doc.Version() != docVersion {
			return
		}
		if result.gone != "" && r.name == placeDefinition {
			s.notice = "No file found for '" + result.gone + "'"
			return
		}
		if err != nil && !r.fallback && errors.Is(err, r.unsupported) {
			s.notice = "The " + serverName(svc) + " language server does not offer " + r.action
			return
		}
		if errors.Is(err, errNoServer) || err != nil && (errors.Is(err, r.unsupported) || errors.Is(err, lsp.ErrStopped)) {
			s.noServerFor(r, at, word, fx)
			return
		}
		if errors.Is(err, errNoName) {
			s.notice = "Place the caret on a name"
			return
		}
		if errors.Is(err, context.DeadlineExceeded) {
			s.notice = r.action + ": the " + serverName(svc) + " language server did not answer in time"
			return
		}
		if err != nil {
			s.notice = r.action + " failed: " + err.Error()
			return
		}
		if result.late {
			if result.guessed {
				s.openNavigationPopup(navigationDefinitions, at, result.targets, result.total, false)
			} else {
				s.showPlaceTargets(r.name, at, result.targets, fx)
			}
			s.notice = "The " + serverName(svc) + " language server has not answered: found in the project's symbols"
			return
		}
		if !result.served { // it needed no server: nothing to say of one
			s.notice = ""
			if len(result.targets) == 1 {
				s.servers.quiet = result.targets[0].path
			}
		}
		if r.show != nil {
			r.show(s, at, result, fx)
			return
		}
		s.showPlaceTargets(r.name, at, result.targets, fx)
	})
}

// waitForPlaces has a request that is out for navigationPatience say so in
// the status bar, and is what it will say.
func (s *State) waitForPlaces(r placeRequest, svc *languageService, first bool, fx flatte.Effects[State]) string {
	if svc == nil {
		return ""
	}
	says, seq := r.action+"…", s.navigationSeq
	if first {
		says = "The " + serverName(svc) + " language server is reading the project…"
	}
	s.navigationWait.start(fx, "navigation.wait", navigationPatience, "", func(s *State) {
		if s.navigationSeq == seq {
			s.notice = says
		}
	})
	return says
}

// serverName is what a sentence calls svc's language.
func serverName(svc *languageService) string { return syntax.DisplayName(svc.key.lang) }

// noServerFor is a place request no language server can answer: the
// project's symbols, when they can stand in.
func (s *State) noServerFor(r placeRequest, at buffer.Pos, word string, fx flatte.Effects[State]) {
	if r.fallback {
		s.projectFallbackDefinition(at, word, fx)
		return
	}
	s.notice = s.needsServer(r.action)
}

func (s *State) showPlaceTargets(name string, at buffer.Pos, targets []navigationTarget, fx flatte.Effects[State]) {
	kind := navigationImplementations
	switch name {
	case placeDefinition:
		kind = navigationDefinitions
	case placeType:
		kind = navigationTypes
	case placeDeclaration:
		kind = navigationDeclarations
	}
	switch len(targets) {
	case 0:
		s.notice = "No " + name + " found"
	case 1:
		if name == placeDefinition && s.isAt(targets[0], at) { // on the declaration itself: who uses it, as IntelliJ answers
			s.findUsages(fx)
			return
		}
		if (name == placeType || name == placeDeclaration) && s.isAt(targets[0], at) {
			s.notice = "Already at the " + name
			return
		}
		s.openNavigationTarget(targets[0], fx)
	default:
		s.openNavigationPopup(kind, at, targets, len(targets), false)
	}
}

// isAt reports t being the name at at in the current file.
func (s *State) isAt(t navigationTarget, at buffer.Pos) bool {
	f, line := s.currentFile(), t.line
	if t.onDisk {
		line = f.docLine(line)
	}
	return t.path == f.path && line == at.Line && at.Col >= t.col && (at.Col == t.col || at.Col < t.col+t.width)
}

// serverMissing reports that the file shown has a language server to
// install, so that more than Penne knows by itself can be found.
func (s *State) serverMissing() bool {
	lang := s.currentFile().lang
	_, known := s.languageServerFor(lang)
	return known && s.servers.missing[s.serverLang(lang)]
}

func (s *State) projectFallbackDefinition(at buffer.Pos, word string, fx flatte.Effects[State]) {
	targets := s.projectDefinitionTargets(word)
	if s.projectSymbols.ready && len(targets) == 0 && s.serverMissing() {
		s.notice = s.needsServer("Go to Definition")
		return
	}
	if s.projectSymbols.ready {
		s.showPlaceTargets(placeDefinition, at, targets, fx)
	}
}

// Find Usages lists the server's references grouped by file, previewing
// the line's text, with the declaration apart (usages.go).
func (s *State) findUsages(fx flatte.Effects[State]) {
	word, _, _ := wordUnderCaret(s.currentFile().doc)
	script, unseen := s.scriptAtCaret(), ""
	if script != nil && s.blindToVue(s.currentFile().openFile) {
		unseen = word
	}
	open := s.syncedDocs()
	s.goToPlaces(placeRequest{name: "usage", action: "Find Usages",
		script: script, certain: (*scriptAsk).events, unseen: unseen,
		declares: func(ctx context.Context, svc *languageService, q lsp.PositionQuery) ([]lsp.Location, error) {
			return svc.service.Definition(ctx, q)
		},
		ask: func(ctx context.Context, svc *languageService, q lsp.PositionQuery) ([]lsp.Location, error) {
			locations, err := svc.service.References(ctx, lsp.ReferenceQuery{PositionQuery: q, IncludeDeclaration: true})
			if err != nil || script == nil {
				return locations, err
			}
			return script.under(ctx).through(ctx, locations, func(l lsp.Location) ([]lsp.Location, error) {
				doc, ok := open[l.URI]
				if !ok {
					return nil, nil // a server answers for the documents it has open
				}
				at := lsp.PositionQuery{URI: l.URI, Version: doc.version, At: l.Range.Start}
				return doc.svc.service.References(ctx, lsp.ReferenceQuery{PositionQuery: at, IncludeDeclaration: true})
			}), nil
		},
		show: func(s *State, at buffer.Pos, r navigationResult, fx flatte.Effects[State]) {
			s.showUsages(word, at, r)
			s.colorUsages(fx)
		}}, fx)
}

// wordUnderCaret is the word at doc's caret; none without a doc, as where a
// page or a file still loading shows.
func wordUnderCaret(doc *editor.View) (string, buffer.Pos, bool) {
	if doc == nil {
		return "", buffer.Pos{}, false
	}
	cur := doc.Cursor()
	line := doc.Line(cur.Line)
	start, end, ok := wordRange(line, cur.Col)
	if !ok {
		return "", buffer.Pos{}, false
	}
	return line[start:end], buffer.Pos{Line: cur.Line, Col: start}, true
}

func wordRange(line string, col int) (start, end int, ok bool) {
	col = min(max(col, 0), len(line))
	if col < len(line) {
		r, _ := utf8.DecodeRuneInString(line[col:])
		if !buffer.WordRune(r) {
			start = wordStart(line, col)
			return start, col, start < col
		}
	} else if col == 0 {
		return 0, 0, false
	}
	start, end = wordStart(line, col), wordEnd(line, col)
	return start, end, start < end
}

func wordAt(line string, col int) bool {
	if col < 0 || col >= len(line) {
		return false
	}
	r, _ := utf8.DecodeRuneInString(line[col:])
	return buffer.WordRune(r)
}

func (s *State) projectDefinitionTargets(word string) []navigationTarget {
	if !s.projectSymbols.ready {
		s.notice = "Project symbols are still indexing"
		return nil
	}
	var targets []navigationTarget
	for path, file := range s.projectSymbols.files {
		for _, sym := range file.symbols {
			if sym.Name != word {
				continue
			}
			text := ""
			if f := s.files[path]; f != nil && f.ready() && sym.Line < f.doc.Lines() {
				text = f.doc.Line(sym.Line)
			}
			targets = append(targets, navigationTarget{path: path, line: sym.Line, col: sym.Col, text: text})
		}
	}
	targets = sortNavigationTargets(targets)
	return targets
}

// navigationSources are the texts, by path on disk, that the servers of this
// window have in place of the disk's: those of its open files, and of files
// another window has open on one of the same servers. A file another window
// edits on a server of its own is the disk's to this window's.
func (s *State) navigationSources() map[string]buffer.Text {
	sources := make(map[string]buffer.Text, len(s.files))
	add := func(w *State, path string, f *openFile) {
		if !f.ready() {
			return
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(w.rootAbs(), filepath.FromSlash(path))
		}
		path = filepath.Clean(path)
		text, disk := f.serverText()
		if _, has := sources[path]; !has && (!f.stale() || disk != nil) {
			sources[path] = text
		}
	}
	for path, f := range s.files {
		add(s, path, f)
	}
	for _, w := range s.windowsNow() {
		for path, doc := range w.s.servers.docs {
			if w.s != s && s.wantsService(doc.key) {
				add(w.s, path, doc.file)
			}
		}
	}
	return sources
}

func navigationTargets(ctx context.Context, root string, locations []lsp.Location, sources map[string]buffer.Text) ([]navigationTarget, int, bool) {
	located := locateTargets(ctx, root, locations, sources)
	targets := located[:0]
	for _, t := range located {
		if t.path != "" {
			targets = append(targets, t)
		}
	}
	targets = sortNavigationTargets(targets)
	if len(targets) == 0 {
		return nil, 0, false
	}
	total := len(targets)
	clipped := total > navigationLimit
	targets = targets[:min(total, navigationLimit)]
	return targets, total, clipped
}

// locateTargets is each location as a target, in the same order: its
// path (relative to root inside it), line, byte column and the line's
// text, read from sources (open files' text) or the disk once per file.
// A location that is not a file, or a cancelled read, has no path.
func locateTargets(ctx context.Context, root string, locations []lsp.Location, sources map[string]buffer.Text) []navigationTarget {
	out := make([]navigationTarget, len(locations))
	byFile := map[string][]int{} // indexes into locations
	raw := make([]rawNavigationTarget, len(locations))
	for i, loc := range locations {
		parsed, err := uri.Parse(loc.URI)
		if err != nil || !parsed.IsFile() || parsed.Path() == "" {
			continue
		}
		absolute := filepath.Clean(parsed.Path())
		if !filepath.IsAbs(absolute) {
			continue
		}
		openPath := absolute
		if rel, ok := within(root, absolute); ok {
			openPath = filepath.ToSlash(rel)
		}
		raw[i] = rawNavigationTarget{path: openPath, line: int(loc.Range.Start.Line), character: loc.Range.Start.Character}
		byFile[absolute] = append(byFile[absolute], i)
	}
	for _, absolute := range slices.Sorted(maps.Keys(byFile)) {
		if ctx.Err() != nil {
			return make([]navigationTarget, len(locations))
		}
		indexes := byFile[absolute]
		text, open := sources[absolute]
		var lines map[int]string
		if !open {
			wanted := make([]rawNavigationTarget, len(indexes))
			for k, i := range indexes {
				wanted[k] = raw[i]
			}
			lines = readNavigationLines(ctx, absolute, wanted)
		}
		for _, i := range indexes {
			loc := raw[i]
			line := ""
			if open && loc.line >= 0 && loc.line < text.Lines() {
				line = text.Line(loc.line)
			} else if !open {
				line = lines[loc.line]
			}
			col := 0
			if line != "" {
				col = lsp.ByteColumn(line, loc.character)
			}
			out[i] = navigationTarget{path: loc.path, line: loc.line, col: col, text: line, onDisk: true}
		}
	}
	return out
}

func readNavigationLines(ctx context.Context, path string, locations []rawNavigationTarget) map[int]string {
	lines := map[int]string{}
	file, err := os.Open(path)
	if err != nil {
		return lines
	}
	defer file.Close()
	wanted := map[int]bool{}
	maxLine := -1
	for _, loc := range locations {
		wanted[loc.line] = true
		maxLine = max(maxLine, loc.line)
	}
	reader := bufio.NewReader(file)
	for i := 0; i <= maxLine; i++ {
		if ctx.Err() != nil {
			return lines
		}
		line, readErr := reader.ReadString('\n')
		if wanted[i] {
			lines[i] = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				return lines
			}
			break
		}
	}
	return lines
}

func sortNavigationTargets(targets []navigationTarget) []navigationTarget {
	sort.SliceStable(targets, func(i, j int) bool {
		a, b := targets[i], targets[j]
		if a.path != b.path {
			return a.path < b.path
		}
		if a.line != b.line {
			return a.line < b.line
		}
		return a.col < b.col
	})
	if len(targets) < 2 {
		return targets
	}
	out := targets[:1]
	for _, target := range targets[1:] {
		last := out[len(out)-1]
		if target.path != last.path || target.line != last.line || target.col != last.col {
			out = append(out, target)
		}
	}
	clear(targets[len(out):])
	return out
}

func (s *State) openNavigationPopup(kind navigationKind, anchor buffer.Pos, targets []navigationTarget, total int, clipped bool) {
	if len(targets) == 0 {
		return
	}
	n := &navigationPopup{kind: kind, pane: s.pane, anchor: anchor, targets: targets, total: total, clipped: clipped}
	for i := range targets {
		n.rows = append(n.rows, navigationRow{target: i})
	}
	s.navigation = n
}

func (s *State) navigationLabel(path string) string {
	if !filepath.IsAbs(path) {
		return filepath.ToSlash(path)
	}
	if rel, ok := within(s.rootAbs(), path); ok {
		return filepath.ToSlash(rel)
	}
	if folder := s.folderOf(path); folder != nil {
		if rel, ok := within(folder.path, path); ok {
			return folder.name + "/" + filepath.ToSlash(rel)
		}
	}
	return s.tildePath(path)
}

// listed are the rows that scroll: all but the word on .vue files no server
// looked in, which stays under them.
func (n *navigationPopup) listed() []navigationRow {
	if k := len(n.rows) - 1; k >= 0 && n.rows[k].target >= 0 && n.targets[n.rows[k].target].vue {
		return n.rows[:k]
	}
	return n.rows
}

// navigationRows is how many rows the list shows: as many as half the
// frame's height holds, whole, with the head and what stands under the list.
func (s *State) navigationRows() int {
	const least = 3
	nav := s.navigation
	n, fit := len(nav.listed()), 9
	under := len(nav.rows) - n // the row always in sight
	switch size := s.design().Size; {
	case s.frameH <= 0:
	case s.line > 0:
		head := size.Row
		if nav.kind == navigationReferences {
			head = size.Control
		}
		fit = int((float64(s.frameH)*s.line/2-head-2*size.MenuInset)/size.Row) - under
	default:
		fit = s.frameH/2 - 3 - under // the head and the borders
		if under > 0 {
			fit-- // its line
		}
	}
	if n <= fit {
		return n
	}
	return min(n, max(least, fit-1)) // and the row that says how many more
}

// navigationMore says how many of the list's places are out of view under it
// or, at its end, over it ("": they all show), and which way they are.
func (s *State) navigationMore() (label string, way int) {
	n := s.navigation
	listed, visible := n.listed(), s.navigationRows()
	top := max(min(n.top, len(listed)-visible), 0)
	places := func(rows []navigationRow) (count int) {
		for _, r := range rows {
			if r.target >= 0 {
				count++
			}
		}
		return count
	}
	if below := places(listed[top+visible:]); below > 0 {
		return "↓ " + strconv.Itoa(below) + " more", 1
	}
	if above := places(listed[:top]); above > 0 {
		return "↑ " + strconv.Itoa(above) + " more", -1
	}
	return "", 0
}

func (s *State) navigationView(frameW int, g bool, pal *theme.Palette) []layout.Node {
	n := s.navigation
	if n == nil || len(n.rows) == 0 {
		return nil
	}
	v := s.paneView(n.pane)
	// The list hangs from the anchor the picker was asked for; with no
	// file to anchor in (no file is open) it sits centered.
	x, y, _, anchored := v.positionPoint(n.anchor, g)
	anchor := ""
	var nodes []layout.Node
	if n.button != "" {
		anchor = n.button
	} else if anchored {
		nodes = append(nodes, v.pointAnchor(idNavigationAnchor, x, y))
		anchor = idNavigationAnchor
	}
	var rows []layout.Node
	listed, visible := n.listed(), s.navigationRows()
	top := min(n.top, len(listed)-visible)
	digits, kinds := 0, codePaletteOf(pal).kinds
	for _, row := range listed[top : top+visible] {
		if row.target >= 0 {
			digits = max(digits, len(strconv.Itoa(n.targets[row.target].line+1)))
		}
	}
	for _, row := range listed[top : top+visible] {
		if row.target < 0 {
			rows = append(rows, layout.Label{NodeBase: layout.NodeBase{H: layout.RowSize(), PadLeft: 1}, Text: row.group, Style: layout.TextStyle{Role: layout.TextSubtle, Bold: true}, Truncate: true})
			continue
		}
		target := n.targets[row.target]
		r := s.navigationRow(target, navigationRowID(row.target), row.target == n.cursor)
		if n.kind == navigationReferences {
			rows = append(rows, s.usageRow(target, digits, r, kinds))
			continue
		}
		rows = append(rows, r.Layout())
	}
	name, total := "Definitions", len(n.targets)
	switch n.kind {
	case navigationImplementations:
		name = "Implementations"
	case navigationTypes:
		name = "Type definitions"
	case navigationDeclarations:
		name = "Declarations"
	case navigationLocations:
		name = "Recent locations"
		if n.button != "" {
			name = map[bool]string{true: "Back", false: "Forward"}[n.button == idGoBack]
		}
	case navigationBookmarks:
		name = "Bookmarks"
	case navigationBookmarkKeys:
		name = "Mnemonic bookmark"
	}
	count := fmt.Sprintf("%s · %d", name, total)
	if n.kind == navigationBookmarkKeys {
		count = "Mnemonic bookmark · choose 0–9 or A–Z"
	}
	if n.clipped {
		count = fmt.Sprintf("%s · first %d of %d", name, len(n.targets), n.total)
	}
	var header, children []layout.Node
	if n.kind == navigationReferences {
		header = s.usagesHeader(n)
	} else {
		children = append(children, layout.Label{NodeBase: layout.NodeBase{H: layout.RowSize(), PadLeft: 1, PadRight: 1}, Text: count, Style: layout.TextStyle{Role: layout.TextCaption}, Truncate: true})
	}
	children = append(children,
		layout.Col{NodeBase: layout.NodeBase{ID: idNavigationList, W: layout.Grow(1)}, Children: rows})
	if more, _ := s.navigationMore(); more != "" {
		children = append(children, layout.Label{NodeBase: layout.NodeBase{ID: idNavigationMore, H: layout.RowSize(), PadLeft: 1, PadRight: 1, Box: layout.Box{Interactive: true}}, Text: more, Style: layout.TextStyle{Role: layout.TextMeta}})
	}
	if len(listed) < len(n.rows) { // always in sight, under the list
		i := n.rows[len(listed)].target
		children = append(children, hrule(g), s.navigationRow(n.targets[i], navigationRowID(i), i == n.cursor).Layout())
	}
	return append(nodes, kit.Popover{ID: idNavigationPanel, Anchor: anchor, Header: header, Width: pickerWidth(frameW, g), Children: children}.Layout())
}

// navigationRow is a target's row, as the list's kind shows it: a
// reference with its line number, else a place (its path and line) with
// the line's text.
func (s *State) navigationRow(target navigationTarget, id string, selected bool) kit.ListRow {
	if s.navigation.kind == navigationBookmarkKeys {
		return kit.ListRow{ID: id, Glyph: target.bookmark, Title: target.text, Selected: selected, Active: true, Plain: true}
	}
	if s.navigation.kind == navigationBookmarks {
		glyph := target.bookmark
		if glyph == "" {
			glyph = "●"
		}
		return kit.ListRow{ID: id, Glyph: glyph, Title: fmt.Sprintf("%s:%d", s.navigationLabel(target.path), target.line+1), Meta: target.text,
			Selected: selected, Active: true, Plain: true, KeepEnd: kit.NameEnd(target.path) + len(strconv.Itoa(target.line+1)) + 1}
	}
	if target.vue {
		return kit.ListRow{ID: id, Title: target.label, Selected: selected, Active: true, Plain: true}
	}
	if s.navigation.kind == navigationReferences {
		return kit.ListRow{ID: id, Selected: selected, Active: true, Plain: true} // usageRow has its text
	}
	if target.label != "" {
		return kit.ListRow{ID: id, Title: target.label, Meta: target.text, Selected: selected, Active: true, Plain: true}
	}
	return kit.ListRow{ID: id, Title: fmt.Sprintf("%s:%d", s.navigationLabel(target.path), target.line+1), Meta: target.text,
		Selected: selected, Active: true, Plain: true, KeepEnd: kit.NameEnd(target.path) + len(strconv.Itoa(target.line+1)) + 1}
}

func navigationRowID(index int) string { return idNavigationRow + strconv.Itoa(index) }

func (s *State) navigationKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	n := s.navigation
	if n == nil {
		return false
	}
	if s.usageKey(n, k) {
		s.keepUsages()
		return true
	}
	if k.Mod != 0 {
		s.closeNavigation()
		return true
	}
	switch k.Key {
	case flatte.KeyEscape:
		s.closeNavigation()
	case flatte.KeyUp:
		s.moveNavigation(-1)
	case flatte.KeyDown:
		s.moveNavigation(1)
	case flatte.KeyPageUp:
		s.moveNavigation(-s.navigationRows())
	case flatte.KeyPageDown:
		s.moveNavigation(s.navigationRows())
	case flatte.KeyDelete, flatte.KeyBackspace:
		if n.kind == navigationBookmarks {
			s.removeBookmarkPopupRow()
			return true
		}
	case flatte.KeyEnter:
		s.openNavigationIndex(n.cursor, fx)
	default:
		if n.kind == navigationBookmarkKeys && k.Key == flatte.KeyCharacter && k.Mod == 0 && validBookmarkMnemonic(k.Rune) {
			s.setMnemonicBookmark(string([]rune{unicode.ToUpper(k.Rune)}))
			return true
		}
		// A picker has no text field; typing closes it without leaking the
		// key into the editor.
		s.closeNavigation()
	}
	return true
}

func (s *State) moveNavigation(delta int) {
	n := s.navigation
	if n == nil || len(n.targets) == 0 {
		return
	}
	n.move(delta, len(n.targets))
	row, visible := n.rowFor(n.cursor), s.navigationRows()
	if row > 0 && n.rows[row-1].target < 0 { // with the file it is in
		n.reveal(row-1, visible)
	}
	n.reveal(row, visible)
}

func (n *navigationPopup) rowFor(target int) int {
	for i, row := range n.rows {
		if row.target == target {
			return i
		}
	}
	return 0
}

func (s *State) navigationMouse(m flatte.MouseEvent, fx flatte.Effects[State]) {
	n := s.navigation
	if n == nil {
		return
	}
	if n.wheel(m, len(n.listed()), s.navigationRows()) {
		return
	}
	if m.Action != flatte.MousePress || m.Button != flatte.MouseLeft {
		return
	}
	if strings.HasPrefix(m.Target, idNavigationRow) {
		if i, err := strconv.Atoi(strings.TrimPrefix(m.Target, idNavigationRow)); err == nil {
			s.openNavigationIndex(i, fx)
		}
		return
	}
	switch m.Target {
	case idUsagesKeep:
		s.keepUsages()
		return
	case idNavigationMore:
		_, way := s.navigationMore()
		s.moveNavigation(way * s.navigationRows())
		return
	}
	if m.Target == idNavigationPanel || m.Target == idNavigationList {
		return
	}
	s.closeNavigation()
}

func (s *State) openNavigationIndex(index int, fx flatte.Effects[State]) {
	n := s.navigation
	if n == nil || index < 0 || index >= len(n.targets) {
		return
	}
	if n.targets[index].vue {
		s.closeNavigation()
		s.findNameInVue(n.name, fx)
		return
	}
	switch n.kind {
	case navigationLocations:
		s.goToLocation(index, fx)
	case navigationBookmarkKeys:
		s.setMnemonicBookmark(n.targets[index].bookmark)
	default:
		s.openNavigationTarget(n.targets[index], fx)
	}
}

func (s *State) openNavigationTarget(target navigationTarget, fx flatte.Effects[State]) {
	s.closeNavigation()
	s.openAt(place{path: target.path, line: target.line + 1, col: target.col + 1, onDisk: target.onDisk}, fx)
}

// showRecentLocations lists where the caret was, the newest first: where
// it is, then the places Go Back and Go Forward step through (IntelliJ's
// ⇧⌘E). Picking one is that many steps back or forward.
func (s *State) showRecentLocations() {
	places := []place{s.arrive()}
	for i := len(s.navigationBack) - 1; i >= 0; i-- {
		places = append(places, s.navigationBack[i])
	}
	places = append(places, s.navigationForward...)
	if places[0].path == "" {
		places = places[1:]
	}
	if len(places) == 0 {
		s.notice = "No locations yet"
		return
	}
	s.closeOverlay()
	s.openNavigationPopup(navigationLocations, s.navigationAnchor(), s.placeTargets(places), len(places), false)
}

// placeTargets are places as rows of a list.
func (s *State) placeTargets(places []place) []navigationTarget {
	targets := make([]navigationTarget, len(places))
	for i, p := range places {
		targets[i] = navigationTarget{path: p.path, line: max(p.line, 1) - 1, col: max(p.col, 1) - 1, text: s.placeLine(p), label: s.pagePlaceLabel(p)}
	}
	return targets
}

// placeLine is the line a place is on, as its open file shows it ("" when
// the file is not open).
func (s *State) placeLine(p place) string {
	if key, ok := diffOf(p.path); ok {
		return s.diffs[key].placeLine(p)
	}
	f := s.files[p.path]
	if f == nil || !f.ready() || p.line < 1 || p.line > f.doc.Lines() {
		return ""
	}
	return f.doc.Line(p.line - 1)
}

// navigationAnchor is where the caret is, for a list that hangs from it.
func (s *State) navigationAnchor() buffer.Pos {
	if f := s.currentFile(); f.ready() {
		return f.doc.Cursor()
	}
	return buffer.Pos{}
}

// goToLocation goes to row i of the recent locations (0 is where the
// caret is): i steps back, or past the history's end, forward.
func (s *State) goToLocation(i int, fx flatte.Effects[State]) {
	button := s.navigation.button
	s.closeNavigation()
	switch button { // its list starts one step away
	case idGoBack:
		s.navigateSteps(-i-1, fx)
		return
	case idGoForward:
		s.navigateSteps(i+1, fx)
		return
	}
	if s.arrive().path == "" {
		i++ // what is shown is no place: the list starts at the last one left
	}
	if i <= len(s.navigationBack) {
		s.navigateSteps(-i, fx)
		return
	}
	s.navigateSteps(i-len(s.navigationBack), fx)
}

// caretPlace is where the caret is, or a shown diff's view, as a place to
// return to (no path: nothing is shown that can hold one, or not yet).
func (s *State) caretPlace() place {
	p := s.shownPlace()
	if p.path != "" {
		p.view = s.activePane().viewID
	}
	return p
}

// shownPlace is caretPlace without its pane.
func (s *State) shownPlace() place {
	if dv := s.shownDiff(); dv != nil {
		return s.diffPlace(dv)
	}
	if p, ok := s.listPlace(); ok {
		return p
	}
	f := s.currentFile().openFile
	if f == nil || !f.ready() {
		return place{}
	}
	cur := s.currentFile().doc.Cursor()
	p := place{path: f.path, line: cur.Line + 1, col: cur.Col + 1}
	if pane := s.activePane(); pane.posOf == f.path {
		p.scroll = scrolledAt(pane.viewPos, p.line)
	}
	return p
}

// loadingPlace is where what is shown will be once it has loaded (no path:
// nothing is loading): the place asked for, else wherever it opens (line 0).
func (s *State) loadingPlace() place {
	path := s.currentFile().path
	if dv := s.shownDiff(); dv != nil {
		if dv.err != nil || dv.computed {
			return place{}
		}
	} else if f := s.currentFile().openFile; f == nil || path == "" || isPage(path) || !f.loading {
		return place{}
	}
	if p, ok := s.jumps[path]; ok {
		return p
	}
	return place{path: path}
}

// placeVersion changes with what is shown at path other than by moving in
// it: a file's text, a diff's rows. A place in it moves then, but nobody
// navigated.
func (s *State) placeVersion(path string) uint64 {
	if key, ok := diffOf(path); ok {
		return s.diffRowsVersion(s.diffs[key])
	}
	if f := s.files[path]; f.ready() {
		return f.doc.Version()
	}
	return 0
}

// navigationWatch is where the caret last settled in the editor: a
// navigation away from it goes into the history (followNavigation).
type navigationWatch struct {
	at      place
	seen    place  // where it was last looked at: at, unless a diff scrolled since
	version uint64 // at's placeVersion then: a change since is an edit, not a navigation
	asked   bool   // a jump was asked for (openAt): any move is a navigation
	jump    bool   // a command or a press ran since: a far move is one
	pressed bool   // a press in the text ran since: it settles a scrolled diff where it is
	away    bool   // the caret moved unwatched (an overlay, another pane): a far move is one
	step    int    // the way Go Back (-1) or Forward (1) went to at, while it loads
}

// press notes a press before it is handled. The wheel and the scroll bar
// are presses too, but only scroll.
func (w *navigationWatch) press(m flatte.MouseEvent) {
	if m.Action != flatte.MousePress || isWheel(m.Button) || strings.HasSuffix(m.Target, idEditorBar) {
		return
	}
	w.jump = true
	w.pressed = w.pressed || strings.HasSuffix(m.Target, idEditorBody)
}

// followNavigation records where the caret was when it has gone
// somewhere else since it last settled: to another file or diff, to the
// place a jump asked for, or far within the file by a command, a press or
// while an overlay or another pane had the keys (its previews are not
// recorded one by one). Typing, undo and other edits never are: the text
// changed. A diff has no caret: its place is the line at its top, and
// scrolling it is no navigation. It runs after each event and as a pending
// jump lands (jump), so the place recorded is the one before the jump.
func (s *State) followNavigation() {
	if s.focused() != PaneEditor || s.activeOverlay() != overlayNone {
		w := &s.navigationWatch
		w.away = true
		if isPage(w.at.path) {
			if p := s.caretPlace(); p.path == w.at.path {
				w.seen = p // scrolled from another pane
			}
		}
		return
	}
	s.settlePlace()
}

// settlePlace is followNavigation wherever the focus is.
func (s *State) settlePlace() {
	w := &s.navigationWatch
	p := s.caretPlace()
	if p.path == "" {
		return // a page, or a file still loading: wait for it
	}
	next := navigationWatch{at: p, seen: p, version: s.placeVersion(p.path)}
	switch inDiff := isPage(p.path); {
	case w.at.path == "" || w.at.same(p) && w.seen.same(p):
	case w.at.path != p.path:
		s.rememberPlace(w.seen)
	case w.version != next.version:
		s.noteEdit(p)
	case w.asked && !w.seen.same(p), (w.jump || w.away && !inDiff) && w.seen.far(p):
		s.rememberPlace(w.seen)
	case inDiff && w.pressed && w.at.far(p):
		s.rememberPlace(w.at)
	case inDiff:
		next.at = w.at
	}
	*w = next
}

// far reports whether p and q, places in one file, are so far apart that
// going from one to the other is a navigation.
func (p place) far(q place) bool { return p.lines(q) > navigationFar }

// lines is how many lines lie between p and q, places in one file or diff.
func (p place) lines(q place) int {
	return max(p.line-q.line, q.line-p.line, p.old-q.old, q.old-p.old)
}

// arrive brings the history up to what is shown, before a step through it,
// and is where that is (no path: no place). Something still loading counts
// as reached. From a page that is no place the last one left is a step
// back, with what is ahead still ahead.
func (s *State) arrive() place {
	s.settlePlace()
	here := s.caretPlace()
	if here.path == "" {
		here = s.loadingPlace()
	}
	w := &s.navigationWatch
	if w.at.path == "" || w.at.path == here.path {
		return here
	}
	ahead := s.navigationForward
	s.rememberPlace(w.seen)
	if here.path == "" {
		s.navigationForward = ahead
	}
	*w = navigationWatch{at: here, seen: here}
	return here
}

// rememberPlace puts p at the top of the history: Go Back returns there,
// and nothing is left to go forward to. A place a few lines from the
// last one takes its place.
func (s *State) rememberPlace(p place) {
	if back := s.navigationBack; len(back) > 0 {
		if top := back[len(back)-1]; top.path == p.path && top.lines(p) <= navigationNear {
			s.navigationBack = back[:len(back)-1]
		}
	}
	s.navigationBack = append(s.navigationBack, p)
	if len(s.navigationBack) > navigationHistory {
		s.navigationBack = slices.Delete(s.navigationBack, 0, len(s.navigationBack)-navigationHistory)
	}
	s.navigationForward = nil
}

// keptPlaces are the places Penne can go to again: the history's, the last
// edits' and the closed tabs'.
func (s *State) keptPlaces() iter.Seq[*place] {
	return func(yield func(*place) bool) {
		for _, places := range [][]place{s.navigationBack, s.navigationForward, s.lastEdits} {
			for i := range places {
				if !yield(&places[i]) {
					return
				}
			}
		}
		for i := range s.closedTabs {
			if !yield(&s.closedTabs[i].place) {
				return
			}
		}
	}
}

// noteEdit remembers p as where text was last changed by hand: a file read
// again from the disk is not dirty after it.
func (s *State) noteEdit(p place) {
	if f := s.files[p.path]; !f.ready() || !f.doc.Dirty() {
		return
	}
	if n := len(s.lastEdits); n > 0 && s.lastEdits[n-1].path == p.path && !s.lastEdits[n-1].far(p) {
		s.lastEdits = s.lastEdits[:n-1] // still at it
	}
	s.lastEdits = append(s.lastEdits, p)
	if len(s.lastEdits) > maxLastEdits {
		s.lastEdits = slices.Delete(s.lastEdits, 0, len(s.lastEdits)-maxLastEdits)
	}
	s.lastEditAt = len(s.lastEdits) - 1
}

// goToLastEdit goes to where text was last changed or, from there, to the
// edit before it.
func (s *State) goToLastEdit(fx flatte.Effects[State]) {
	s.settlePlace() // what was just typed counts
	here := s.caretPlace()
	at := len(s.lastEdits) - 1
	if i := s.lastEditAt; i >= 0 && i <= at && s.lastEdits[i].path == here.path && s.lastEdits[i].lines(here) <= navigationNear {
		at = i - 1
	}
	for ; at >= 0; at-- {
		if s.placeGone(s.lastEdits[at]) == "" {
			break
		}
	}
	if at < 0 {
		s.notice = "No earlier edit"
		return
	}
	s.lastEditAt = at
	p := s.lastEdits[at]
	s.goToPlacesPane(p)
	s.openAt(p, fx)
}

// historyHoldDelay is how long Back or Forward is held before it lists where
// it can go.
const historyHoldDelay = 400 * time.Millisecond

// historyHold is Back or Forward held down: a click goes one step, on the
// release, and a longer hold lists the places.
type historyHold struct {
	button string
	wait   pause
}

// pressHistory is a press on Back or Forward.
func (s *State) pressHistory(button string, fx flatte.Effects[State]) {
	s.historyHold.button = button
	s.historyHold.wait.start(fx, "navigation.hold", historyHoldDelay, "", func(s *State) {
		if s.listPlaces(button) {
			s.historyHold.button = ""
			s.navigation.held = true
		}
	})
}

// releaseHistory ends a press on Back or Forward: a step where it was a
// click, or the place under the pointer in the list a hold opened.
func (s *State) releaseHistory(m flatte.MouseEvent, fx flatte.Effects[State]) {
	button := s.historyHold.button
	s.historyHold.wait.stop()
	s.historyHold.button = ""
	if n := s.navigation; n != nil && n.held {
		n.held = false
		if i, ok := listRowOf(m.Target, idNavigationRow); ok && !m.Cancel {
			s.openNavigationIndex(i, fx)
		}
		return
	}
	if button == "" || m.Cancel || m.Target != button {
		return
	}
	s.menu(historyCommand(button), fx)
}

func historyCommand(button string) string {
	if button == idGoForward {
		return mGoForward
	}
	return mGoBack
}

// listPlaces lists the places Back or Forward steps through, the nearest
// first, under its button; false: there are none.
func (s *State) listPlaces(button string) bool {
	s.arrive()
	places := slices.Clone(s.navigationForward)
	if button == idGoBack {
		places = slices.Clone(s.navigationBack)
		slices.Reverse(places)
	}
	if len(places) == 0 {
		return false
	}
	s.closeOverlay()
	targets, names := s.placeTargets(places), make([]string, len(places))
	for i, p := range places {
		names[i] = p.path
	}
	for i, p := range places { // by name, as the tabs say them
		if targets[i].label == "" {
			targets[i].label = distinctName(p.path, append(tabFiles(s.allTabs()), names...)) + ":" + strconv.Itoa(targets[i].line+1)
		}
	}
	s.openNavigationPopup(navigationLocations, buffer.Pos{}, targets, len(places), false)
	s.navigation.button = button
	return true
}

// historyButtons are Go Back and Go Forward, in a window's header, off when
// there is nowhere to go; each says where it leads.
func (s *State) historyButtons() layout.Node {
	button := func(id string, icon layout.IconName, label string, to *place) layout.Node {
		tip, open := label, s.navigation != nil && s.navigation.button == id
		if to != nil {
			tip += " to " + s.placeTitle(*to)
		}
		return titleIcon(id, icon, label, s.tip(tip, historyCommand(id)), !open && !s.canEditMenu(historyCommand(id)), open)
	}
	var back, forward *place
	if n := len(s.navigationBack); s.onNoPlace() {
		back = &s.navigationWatch.seen
	} else if n > 0 {
		back = &s.navigationBack[n-1]
	}
	if len(s.navigationForward) > 0 {
		forward = &s.navigationForward[0]
	}
	return layout.Row{Align: layout.AlignCenter, Children: []layout.Node{
		button(idGoBack, layout.IconArrowLeft, "Back", back),
		button(idGoForward, layout.IconArrowRight, "Forward", forward),
	}}
}

// placeTitle is p in a tooltip: a file and its line, or a page's tab.
func (s *State) placeTitle(p place) string {
	if isPage(p.path) {
		return s.tabName(p.path)
	}
	return distinctName(p.path, tabFiles(s.allTabs())) + ":" + strconv.Itoa(p.line)
}

// shiftNavigation keeps the history's places in f on their lines as its
// text changes, and those in diffs whose working side it is.
func (s *State) shiftNavigation(f *openFile, c editor.TextChange) {
	s.movePlaces(f.path, c.Hunks, f.doc.Lines())
}

// tellPlaces tells of the files Go Back and Go Forward return to, a diff's
// by its working side.
func (s *State) tellPlaces(tell func(path string)) {
	for p := range s.keptPlaces() {
		path := p.path
		if key, ok := diffOf(path); ok {
			if of, _ := splitDiffKey(key); diffFollows(path, of) {
				path = of
			}
		}
		tell(path)
	}
}

// movePlaces is shiftNavigation for the file at path, of so many lines now,
// open or not.
func (s *State) movePlaces(path string, hs editor.Hunks, lines int) {
	for p := range s.keptPlaces() {
		if p.line > 0 && (p.path == path || diffFollows(p.path, path)) {
			at, _ := hs.At(p.line - 1)
			p.line = min(at, lines-1) + 1
		}
	}
}

// historyMouse is a mouse's back and forward buttons: Go Back and Go
// Forward, wherever the pointer is.
func (s *State) historyMouse(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	if m.Action != flatte.MousePress || (m.Button != flatte.MouseBack && m.Button != flatte.MouseForward) {
		return false
	}
	if m.Button == flatte.MouseBack {
		s.navigateBack(fx)
	} else {
		s.navigateForward(fx)
	}
	return true
}

func (s *State) navigateBack(fx flatte.Effects[State]) {
	if s.arrive(); len(s.navigationBack) == 0 {
		s.notice = "No navigation history"
		return
	}
	s.navigateSteps(-1, fx)
}

// canGoBack reports whether Go Back has a place to go to: one in the
// history, or the one left for a page that is no place.
func (s *State) canGoBack() bool {
	return len(s.navigationBack) > 0 || s.onNoPlace()
}

// onNoPlace reports a page shown that is no place: the last place, not yet
// in the history, is a step back.
func (s *State) onNoPlace() bool {
	at := s.navigationWatch.at.path
	return at != "" && at != s.currentFile().path
}

func (s *State) navigateForward(fx flatte.Effects[State]) {
	if s.arrive(); len(s.navigationForward) == 0 {
		s.notice = "No location to go forward to"
		return
	}
	s.navigateSteps(1, fx)
}

// navigateSteps moves through the history by n places, as Go Back n
// times (n negative) or Go Forward n times, and shows where it lands
// without adding to the history; it reports whether there was one. A place
// in a file since deleted is dropped on the way, with a notice.
func (s *State) navigateSteps(n int, fx flatte.Effects[State]) bool {
	if n == 0 {
		return false
	}
	cur := s.arrive()
	for s.goneAt(n) { // a deleted file's place is dropped; the next one is the target
	}
	back, forward := s.navigationBack, s.navigationForward
	var target place
	step := 1
	switch {
	case n < 0 && len(back) > 0:
		n, step = min(-n, len(back)), -1
		target = back[len(back)-n]
		// Forward then steps back through the places passed on the way,
		// the nearest first, from where the caret was.
		popped := append([]place(nil), back[len(back)-n+1:]...)
		back = back[:len(back)-n]
		if cur.path != "" {
			popped = append(popped, cur)
		}
		forward = slices.Concat(popped, forward)
	case n > 0 && len(forward) > 0:
		n = min(n, len(forward))
		target = forward[n-1]
		if cur.path != "" {
			back = append(back, cur)
		}
		back = append(back, forward[:n-1]...)
		forward = forward[n:]
	default:
		return false
	}
	s.navigationBack, s.navigationForward = back, forward
	// The caret settles at the target: going there is no new navigation.
	s.navigationWatch = navigationWatch{at: target, seen: target, version: s.placeVersion(target.path), step: step}
	s.goToPlacesPane(target)
	s.openPlace(target, fx)
	return true
}

// goToPlacesPane makes the pane p was in the active one, while there is one
// and it shows no terminal; else p opens where the focus is.
func (s *State) goToPlacesPane(p place) {
	i := slices.IndexFunc(s.panes, func(pane paneState) bool { return pane.viewID == p.view })
	if p.view != 0 && i >= 0 && s.panes[i].terminal() == nil {
		s.activatePane(i)
	}
}

// forgetPane drops a closed pane from the history: its ID may be another's
// next.
func (s *State) forgetPane(view int) {
	for p := range s.keptPlaces() {
		if p.view == view {
			p.view = 0
		}
	}
	for _, p := range []*place{&s.navigationWatch.at, &s.navigationWatch.seen} {
		if p.view == view {
			p.view = 0
		}
	}
}

// goneAt drops the place n steps back (n negative) or forward when what it
// is in is no longer there, saying so; it reports whether it dropped one.
func (s *State) goneAt(n int) bool {
	stack, i := &s.navigationForward, n-1
	if n < 0 {
		stack, i = &s.navigationBack, len(s.navigationBack)+max(n, -len(s.navigationBack))
	}
	if i < 0 || i >= len(*stack) {
		return false
	}
	gone := s.placeGone((*stack)[i])
	if gone == "" {
		return false
	}
	*stack = slices.Delete(*stack, i, i+1)
	s.notice = gone + " no longer exists"
	return true
}

// placeGone names what p is in when that is no longer there ("" while it
// is).
func (s *State) placeGone(p place) string {
	if key, ok := diffOf(p.path); ok {
		return s.diffPlaceGone(key, p)
	}
	if isPage(p.path) {
		return "" // a list is read again
	}
	if _, open := s.files[p.path]; open {
		return ""
	}
	if _, err := os.Stat(onDisk(s.root, p.path)); err == nil {
		return ""
	}
	return filepath.Base(p.path)
}

func (s *State) closeNavigation() {
	s.navigationWait.stop()
	s.navigation = nil
	s.navigationSeq++
}

// openFileSymbols opens the launcher on the current file's symbols, as
// typing "@" there does: IntelliJ's ⌘F12, VS Code's ⇧⌘O.
func (s *State) openFileSymbols(fx flatte.Effects[State]) {
	if !s.currentFile().ready() {
		s.notice = "Open a file to go to its symbols"
		return
	}
	s.openQuickMode(quickFileSymbols)
	s.rerank(fx)
}

// openGoToSymbol opens the launcher on the project's symbols, as typing
// "#" there does: IntelliJ's ⌘O and ⌥⌘O go to a class and a symbol, and
// Penne's symbols are both.
func (s *State) openGoToSymbol(fx flatte.Effects[State]) {
	s.openQuickMode(quickProjectSymbols)
	s.rerank(fx)
}
