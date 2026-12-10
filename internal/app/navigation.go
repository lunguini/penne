package app

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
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
	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/lsp"
)

const (
	idNavigationAnchor = "navigation.anchor"
	idNavigationPanel  = "navigation.panel"
	idNavigationList   = "navigation.list"
	idNavigationRow    = "navigation.row:"
	navigationRows     = 9
	navigationLimit    = 2000
	navigationHistory  = 100 // the places Go Back keeps
	navigationFar      = 10  // lines a caret moves within a file for a navigation
	navigationNear     = 3   // lines within which two places in a row are one
)

const navigationTimeout = 5 * time.Second

type navigationKind uint8

const (
	navigationDefinitions navigationKind = iota + 1
	navigationReferences
	navigationImplementations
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
}

type navigationResult struct {
	targets []navigationTarget
	total   int
	clipped bool
}

type rawNavigationTarget struct {
	path      string
	line      int
	character uint32
}

// placeDefinition names Go to Definition's places in a placeRequest.
const placeDefinition = "definition"

// placeRequest is a request for the places a name has: Go to
// Definition's or Go to Implementation's.
type placeRequest struct {
	name, title string // "definition" and "Definition": what the notices say
	unsupported error  // what a server that offers none answers
	fallback    bool   // the project's symbols answer when no server can
	ask         func(ctx context.Context, svc *languageService, q lsp.PositionQuery) ([]lsp.Location, error)
}

// Go to Definition asks the current language server, or uses the project
// symbol index if no server is configured or available.
func (s *State) goToDefinition(fx flatte.Effects[State]) {
	s.goToPlaces(placeRequest{name: placeDefinition, title: "Definition", unsupported: lsp.ErrDefinitionUnsupported, fallback: true,
		ask: func(ctx context.Context, svc *languageService, q lsp.PositionQuery) ([]lsp.Location, error) {
			return svc.service.Definition(ctx, q)
		}}, fx)
}

// Go to Implementation asks the current language server for the
// implementations of the name at the caret (IntelliJ's ⌥⌘B); the
// project's symbols have none to fall back on.
func (s *State) goToImplementation(fx flatte.Effects[State]) {
	s.goToPlaces(placeRequest{name: "implementation", title: "Implementation", unsupported: lsp.ErrImplementationUnsupported,
		ask: func(ctx context.Context, svc *languageService, q lsp.PositionQuery) ([]lsp.Location, error) {
			return svc.service.Implementation(ctx, q)
		}}, fx)
}

func (s *State) goToPlaces(r placeRequest, fx flatte.Effects[State]) {
	f := s.currentFile().openFile
	if f == nil || !f.ready() || isPage(f.path) {
		return
	}
	word, at, ok := wordUnderCaret(s.currentFile().doc)
	if !ok {
		s.notice = "Place the caret on a name"
		return
	}
	s.syncLanguage(fx)
	s.closeNavigation()
	seq := s.navigationSeq
	svc := s.servingService(f)
	if svc == nil || s.servers.missing[f.lang] {
		s.noServerFor(r, at, word, fx)
		return
	}
	version, root, rootAbs, path, pane := f.lspVersion, s.root, s.rootAbs(), f.path, s.pane
	docVersion := f.doc.Version()
	if version == 0 {
		s.noServerFor(r, at, word, fx)
		return
	}
	uri := s.fileURI(path)
	position := lsp.TextPosition(f.doc.Text(), at)
	sources := s.navigationSources()
	flatte.Latest(fx, "navigation.request", func(ctx context.Context) (navigationResult, error) {
		ctx, cancel := context.WithTimeout(ctx, navigationTimeout)
		defer cancel()
		locations, err := r.ask(ctx, svc, lsp.PositionQuery{URI: uri, Version: version, At: position})
		if err != nil {
			return navigationResult{}, err
		}
		targets, total, clipped := navigationTargets(ctx, rootAbs, locations, sources)
		return navigationResult{targets: targets, total: total, clipped: clipped}, nil
	}, func(s *State, result navigationResult, err error) {
		if s.navigationSeq != seq || s.root != root || s.pane != pane || s.currentFile().openFile != f || s.files[path] != f || f.doc.Version() != docVersion {
			return
		}
		if errors.Is(err, r.unsupported) || errors.Is(err, lsp.ErrStopped) {
			s.noServerFor(r, at, word, fx)
			return
		}
		if err != nil {
			s.notice = "Go to " + r.title + " failed: " + err.Error()
			return
		}
		s.showPlaceTargets(r.name, at, result.targets, fx)
	})
}

// noServerFor is a place request no language server can answer: the
// project's symbols, when they can stand in.
func (s *State) noServerFor(r placeRequest, at buffer.Pos, word string, fx flatte.Effects[State]) {
	if r.fallback {
		s.projectFallbackDefinition(at, word, fx)
		return
	}
	s.notice = "Go to " + r.title + " needs an active language server"
}

func (s *State) showPlaceTargets(name string, at buffer.Pos, targets []navigationTarget, fx flatte.Effects[State]) {
	kind := navigationDefinitions
	if name != placeDefinition {
		kind = navigationImplementations
	}
	switch len(targets) {
	case 0:
		s.notice = "No " + name + " found"
	case 1:
		s.openNavigationTarget(targets[0], fx)
	default:
		s.openNavigationPopup(kind, at, targets, len(targets), false)
	}
}

func (s *State) projectFallbackDefinition(at buffer.Pos, word string, fx flatte.Effects[State]) {
	targets := s.projectDefinitionTargets(word)
	if s.projectSymbols.ready {
		s.showPlaceTargets(placeDefinition, at, targets, fx)
	}
}

// Find Usages lists the server's references, with a declaration included,
// grouped by file and previewing the line text.
func (s *State) findUsages(fx flatte.Effects[State]) {
	f := s.currentFile().openFile
	if f == nil || !f.ready() || isPage(f.path) {
		return
	}
	_, at, ok := wordUnderCaret(s.currentFile().doc)
	if !ok {
		s.notice = "Place the caret on a name"
		return
	}
	s.syncLanguage(fx)
	s.closeNavigation()
	seq := s.navigationSeq
	svc := s.servingService(f)
	if svc == nil || s.servers.missing[f.lang] || f.lspVersion == 0 {
		s.notice = "Find Usages needs an active language server"
		return
	}
	version, root, rootAbs, path, pane := f.lspVersion, s.root, s.rootAbs(), f.path, s.pane
	docVersion := f.doc.Version()
	uri := s.fileURI(path)
	position := lsp.TextPosition(f.doc.Text(), at)
	sources := s.navigationSources()
	flatte.Latest(fx, "navigation.request", func(ctx context.Context) (navigationResult, error) {
		ctx, cancel := context.WithTimeout(ctx, navigationTimeout)
		defer cancel()
		locations, err := svc.service.References(ctx, lsp.ReferenceQuery{
			PositionQuery: lsp.PositionQuery{URI: uri, Version: version, At: position}, IncludeDeclaration: true,
		})
		if err != nil {
			return navigationResult{}, err
		}
		targets, total, clipped := navigationTargets(ctx, rootAbs, locations, sources)
		return navigationResult{targets: targets, total: total, clipped: clipped}, nil
	}, func(s *State, result navigationResult, err error) {
		if s.navigationSeq != seq || s.root != root || s.pane != pane || s.currentFile().openFile != f || s.files[path] != f || f.doc.Version() != docVersion {
			return
		}
		if err != nil {
			s.notice = "Find Usages failed: " + err.Error()
			return
		}
		if len(result.targets) == 0 {
			s.notice = "No usages found"
			return
		}
		s.openNavigationPopup(navigationReferences, at, result.targets, result.total, result.clipped)
	})
}

func wordUnderCaret(doc *editor.View) (string, buffer.Pos, bool) {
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

func (s *State) navigationSources() map[string]buffer.Text {
	sources := make(map[string]buffer.Text, len(s.files))
	for path, f := range s.files {
		if !f.ready() {
			continue
		}
		absolute := path
		if !filepath.IsAbs(absolute) {
			absolute = filepath.Join(s.rootAbs(), filepath.FromSlash(absolute))
		}
		sources[filepath.Clean(absolute)] = f.doc.Text()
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
			out[i] = navigationTarget{path: loc.path, line: loc.line, col: col, text: line}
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
	if kind == navigationReferences {
		last := ""
		for i, target := range targets {
			if target.path != last {
				n.rows = append(n.rows, navigationRow{group: s.navigationLabel(target.path), target: -1})
				last = target.path
			}
			n.rows = append(n.rows, navigationRow{target: i})
		}
	} else {
		for i := range targets {
			n.rows = append(n.rows, navigationRow{target: i})
		}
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
	return tildePath(path)
}

func (s *State) navigationView(frameW int, g bool) []layout.Node {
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
	if anchored {
		nodes = append(nodes, v.pointAnchor(idNavigationAnchor, x, y))
		anchor = idNavigationAnchor
	}
	var rows []layout.Node
	for _, row := range n.rows {
		if row.target < 0 {
			rows = append(rows, layout.Label{NodeBase: layout.NodeBase{H: layout.RowSize(), PadLeft: 1}, Text: row.group, Style: layout.TextStyle{Role: layout.TextSubtle, Bold: true}, Truncate: true})
			continue
		}
		rows = append(rows, s.navigationRow(n.targets[row.target], navigationRowID(row.target), row.target == n.cursor).Layout())
	}
	visible := min(navigationRows, len(n.rows))
	name, total := "Definitions", len(n.targets)
	switch n.kind {
	case navigationReferences:
		name = "References"
	case navigationImplementations:
		name = "Implementations"
	case navigationLocations:
		name = "Recent locations"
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
	children := []layout.Node{
		layout.Label{NodeBase: layout.NodeBase{H: layout.RowSize(), PadLeft: 1, PadRight: 1}, Text: count, Style: layout.TextStyle{Role: layout.TextCaption}, Truncate: true},
		layout.Scroll{NodeBase: layout.NodeBase{ID: idNavigationList, W: layout.Grow(1), H: layout.Fixed(visible)}, OffsetY: n.top, Child: layout.Col{Children: rows}},
	}
	return append(nodes, kit.Popover{ID: idNavigationPanel, Anchor: anchor, Width: pickerWidth(frameW, g), Children: children}.Layout())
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
			Selected: selected, Active: true, Plain: true, KeepEnd: kit.NameEnd(target.path)}
	}
	if s.navigation.kind == navigationReferences {
		runs := []layout.Run{{Text: strconv.Itoa(target.line+1) + "  ", Style: subtle}, {Text: target.text, Style: body}}
		return kit.ListRow{ID: id, Runs: runs, Selected: selected, Active: true, Plain: true}
	}
	return kit.ListRow{ID: id, Title: fmt.Sprintf("%s:%d", s.navigationLabel(target.path), target.line+1), Meta: target.text,
		Selected: selected, Active: true, Plain: true, KeepEnd: kit.NameEnd(target.path)}
}

func navigationRowID(index int) string { return idNavigationRow + strconv.Itoa(index) }

func (s *State) navigationKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	n := s.navigation
	if n == nil {
		return false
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
		s.moveNavigation(-navigationRows)
	case flatte.KeyPageDown:
		s.moveNavigation(navigationRows)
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
	n.reveal(n.rowFor(n.cursor), min(navigationRows, len(n.rows)))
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
	if n.wheel(m, len(n.rows), navigationRows) {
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
	s.openAt(place{path: target.path, line: target.line + 1, col: target.col + 1}, fx)
}

// showRecentLocations lists where the caret was, the newest first: where
// it is, then the places Go Back and Go Forward step through (IntelliJ's
// ⇧⌘E). Picking one is that many steps back or forward.
func (s *State) showRecentLocations() {
	places := []place{s.caretPlace()}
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
	targets := make([]navigationTarget, len(places))
	for i, p := range places {
		targets[i] = navigationTarget{path: p.path, line: max(p.line, 1) - 1, col: max(p.col, 1) - 1, text: s.placeLine(p)}
	}
	s.openNavigationPopup(navigationLocations, s.navigationAnchor(), targets, len(places), false)
}

// placeLine is the line a place is on, as its open file shows it ("" when
// the file is not open).
func (s *State) placeLine(p place) string {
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
	s.closeNavigation()
	if s.caretPlace().path == "" {
		i++ // no file shows a caret: the list starts at the last place left
	}
	if i <= len(s.navigationBack) {
		s.navigateSteps(-i, fx)
		return
	}
	s.navigateSteps(i-len(s.navigationBack), fx)
}

// caretPlace is where the caret is, as a place to return to (no path:
// no file is shown that can hold one).
func (s *State) caretPlace() place {
	f := s.currentFile().openFile
	if f == nil || !f.ready() {
		return place{}
	}
	cur := s.currentFile().doc.Cursor()
	return place{path: f.path, line: cur.Line + 1, col: cur.Col + 1}
}

// navigationWatch is where the caret last settled in the editor: a
// navigation away from it goes into the history (followNavigation).
type navigationWatch struct {
	at      place
	version uint64 // at's file's text then: a change since is an edit, not a navigation
	asked   bool   // a jump was asked for (openAt): any move is a navigation
	jump    bool   // a command or a press ran since: a far move is one
	away    bool   // the caret moved unwatched (an overlay, another pane): a far move is one
}

// followNavigation records where the caret was when it has gone
// somewhere else since it last settled: to another file, to the place a
// jump asked for, or far within the file by a command, a press or while
// an overlay or another pane had the keys (its previews are not recorded
// one by one). Typing, undo and other edits never are: the text changed.
// It runs after each event and as a pending jump lands (jump), so the
// place recorded is the one before the jump.
func (s *State) followNavigation() {
	w := &s.navigationWatch
	if s.focused() != PaneEditor || s.activeOverlay() != overlayNone {
		w.away = true
		return
	}
	p := s.caretPlace()
	if p.path == "" {
		return // a page, or a file still loading: wait for it
	}
	version := s.currentFile().openFile.doc.Version()
	switch moved := p.line - w.at.line; {
	case w.at.path == "" || w.at == p:
	case w.at.path != p.path:
		s.rememberPlace(w.at)
	case w.version != version:
	case w.asked, (w.jump || w.away) && max(moved, -moved) > navigationFar:
		s.rememberPlace(w.at)
	}
	*w = navigationWatch{at: p, version: version}
}

// rememberPlace puts p at the top of the history: Go Back returns there,
// and nothing is left to go forward to. A place a few lines from the
// last one takes its place.
func (s *State) rememberPlace(p place) {
	if back := s.navigationBack; len(back) > 0 {
		if top := back[len(back)-1]; top.path == p.path && max(top.line-p.line, p.line-top.line) <= navigationNear {
			s.navigationBack = back[:len(back)-1]
		}
	}
	s.navigationBack = append(s.navigationBack, p)
	if len(s.navigationBack) > navigationHistory {
		s.navigationBack = slices.Delete(s.navigationBack, 0, len(s.navigationBack)-navigationHistory)
	}
	s.navigationForward = nil
}

// shiftNavigation keeps the history's places in f on their lines as e
// changes it (a place on a replaced line goes to the edit's start).
func (s *State) shiftNavigation(path string, e editor.Edit) {
	for _, places := range [][]place{s.navigationBack, s.navigationForward} {
		for i := range places {
			if p := &places[i]; p.path == path && p.line > 0 {
				line, ok := e.Moved(p.line - 1)
				if !ok {
					line = e.From
				}
				p.line = line + 1
			}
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
	if len(s.navigationBack) == 0 {
		s.notice = "No navigation history"
		return
	}
	s.navigateSteps(-1, fx)
}

func (s *State) navigateForward(fx flatte.Effects[State]) {
	if len(s.navigationForward) == 0 {
		s.notice = "No location to go forward to"
		return
	}
	s.navigateSteps(1, fx)
}

// navigateSteps moves through the history by n places, as Go Back n
// times (n negative) or Go Forward n times, and shows where it lands
// without adding to the history. A place in a file since deleted is
// dropped on the way, with a notice.
func (s *State) navigateSteps(n int, fx flatte.Effects[State]) {
	if n == 0 {
		return
	}
	for s.goneAt(n) { // a deleted file's place is dropped; the next one is the target
	}
	cur := s.caretPlace()
	back, forward := s.navigationBack, s.navigationForward
	var target place
	switch {
	case n < 0 && len(back) > 0:
		n = min(-n, len(back))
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
		return
	}
	s.navigationBack, s.navigationForward = back, forward
	// The caret settles at the target: going there is no new navigation.
	s.navigationWatch = navigationWatch{at: place{path: target.path, line: target.line, col: target.col}}
	if f := s.files[target.path]; f.ready() {
		s.navigationWatch.version = f.doc.Version()
	}
	s.openPlace(target, fx)
}

// goneAt drops the place n steps back (n negative) or forward when its
// file is no longer there, saying so; it reports whether it dropped one.
func (s *State) goneAt(n int) bool {
	stack, i := &s.navigationForward, n-1
	if n < 0 {
		stack, i = &s.navigationBack, len(s.navigationBack)+max(n, -len(s.navigationBack))
	}
	if i < 0 || i >= len(*stack) {
		return false
	}
	p := (*stack)[i]
	if _, open := s.files[p.path]; open {
		return false
	}
	if _, err := os.Stat(onDisk(s.root, p.path)); err == nil {
		return false
	}
	*stack = slices.Delete(*stack, i, i+1)
	s.notice = filepath.Base(p.path) + " no longer exists"
	return true
}

func (s *State) closeNavigation() {
	s.navigation = nil
	s.navigationSeq++
}

// openGoToSymbol opens the launcher on the project's symbols, as typing
// "#" there does: IntelliJ's ⌘O and ⌥⌘O go to a class and a symbol, and
// Penne's symbols are both.
func (s *State) openGoToSymbol(fx flatte.Effects[State]) {
	s.openQuickMode(quickProjectSymbols)
	s.rerank(fx)
}
