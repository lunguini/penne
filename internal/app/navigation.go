package app

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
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
)

const navigationTimeout = 5 * time.Second

type navigationKind uint8

const (
	navigationDefinitions navigationKind = iota + 1
	navigationReferences
	navigationImplementations
	navigationFiles     // the recent files
	navigationLocations // the recent locations: where the caret was, newest first
)

type navigationTarget struct {
	path string
	line int
	col  int // UTF-8 byte column in the target file
	text string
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
	places     []place // navigationLocations: where each row goes (row i: places[i])
	listScroll         // cursor: a target; top: a row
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
	byFile := map[string][]rawNavigationTarget{}
	for _, loc := range locations {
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
		line := int(loc.Range.Start.Line)
		byFile[absolute] = append(byFile[absolute], rawNavigationTarget{path: openPath, line: line, character: loc.Range.Start.Character})
	}

	paths := make([]string, 0, len(byFile))
	for path := range byFile {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	var targets []navigationTarget
	for _, absolute := range paths {
		if err := ctx.Err(); err != nil {
			return nil, 0, false
		}
		raw := byFile[absolute]
		sort.SliceStable(raw, func(i, j int) bool { return raw[i].line < raw[j].line })
		text, open := sources[absolute]
		var lines map[int]string
		if !open {
			lines = readNavigationLines(ctx, absolute, raw)
		}
		for _, loc := range raw {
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
			targets = append(targets, navigationTarget{path: loc.path, line: loc.line, col: col, text: line})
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
	if kind == navigationFiles && len(targets) > 1 {
		n.cursor = 1 // the file before this one, as Enter there switches back
	}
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
		rows = append(rows, s.navigationRow(n.targets[row.target], navigationRowID(row.target), row.target == n.cursor, g).Layout())
	}
	visible := min(navigationRows, len(n.rows))
	name, total := "Definitions", len(n.targets)
	switch n.kind {
	case navigationReferences:
		name = "References"
	case navigationImplementations:
		name = "Implementations"
	case navigationFiles:
		name = "Recent files"
	case navigationLocations:
		name = "Recent locations"
	}
	count := fmt.Sprintf("%s · %d", name, total)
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
// reference with its line number, a recent file as the launcher shows
// one, else a place (its path and line) with the line's text.
func (s *State) navigationRow(target navigationTarget, id string, selected, g bool) kit.ListRow {
	switch s.navigation.kind {
	case navigationReferences:
		runs := []layout.Run{{Text: strconv.Itoa(target.line+1) + "  ", Style: subtle}, {Text: target.text, Style: body}}
		return kit.ListRow{ID: id, Runs: runs, Selected: selected, Active: true, Plain: true}
	case navigationFiles:
		return s.recentFileRow(target.path, id, selected, g)
	}
	return kit.ListRow{ID: id, Title: fmt.Sprintf("%s:%d", s.navigationLabel(target.path), target.line+1), Meta: target.text,
		Selected: selected, Active: true, Plain: true, KeepEnd: kit.NameEnd(target.path)}
}

// recentFileRow is a recent file as the launcher shows one: its name, then
// its folder, with the file's icon in a window.
func (s *State) recentFileRow(path, id string, selected, g bool) kit.ListRow {
	dir, name := parentPath(path), baseName(path)
	runs := []layout.Run{{Text: name, Style: body}}
	if dir != "" {
		runs = append(runs, layout.Run{Text: "  " + dir, Style: subtle})
	}
	row := kit.ListRow{ID: id, Runs: runs, Selected: selected, Active: true, KeepEnd: kit.NameEnd(name)}
	if g {
		row.Icon = fileIcon(path)
	}
	return row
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
	case flatte.KeyEnter:
		s.openNavigationIndex(n.cursor, fx)
	default:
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
	case navigationFiles:
		s.closeNavigation()
		if path := n.targets[index].path; path != s.currentFile().path {
			s.open(path, fx)
		} else {
			s.focus.Select(int(PaneEditor))
		}
	case navigationLocations:
		s.goToLocation(index, fx)
	default:
		s.openNavigationTarget(n.targets[index], fx)
	}
}

func (s *State) openNavigationTarget(target navigationTarget, fx flatte.Effects[State]) {
	s.closeNavigation()
	s.openAt(place{path: target.path, line: target.line + 1, col: target.col + 1}, fx)
}

// showRecentFiles lists the files opened lately, the current one first:
// Enter on the next switches back to the file before it (IntelliJ's ⌘E).
func (s *State) showRecentFiles() {
	if len(s.recent) == 0 {
		s.notice = "No recent files"
		return
	}
	s.closeOverlay()
	targets := make([]navigationTarget, len(s.recent))
	for i, path := range s.recent {
		targets[i] = navigationTarget{path: path}
	}
	s.openNavigationPopup(navigationFiles, s.navigationAnchor(), targets, len(targets), false)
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
	anchor := buffer.Pos{}
	if cur := s.caretPlace(); cur.path != "" {
		anchor = s.currentFile().doc.Cursor()
	}
	s.openNavigationPopup(navigationLocations, anchor, targets, len(places), false)
	s.navigation.places = places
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

// rememberNavigation puts where the caret is at the top of the history
// before a jump: Go Back returns there, and nothing is left to go
// forward to.
func (s *State) rememberNavigation() {
	p := s.caretPlace()
	if p.path == "" {
		return
	}
	if back := s.navigationBack; len(back) > 0 && back[len(back)-1] == p {
		s.navigationForward = nil
		return
	}
	s.navigationBack = append(s.navigationBack, p)
	if len(s.navigationBack) > navigationHistory {
		copy(s.navigationBack, s.navigationBack[len(s.navigationBack)-navigationHistory:])
		s.navigationBack = s.navigationBack[:navigationHistory]
	}
	s.navigationForward = nil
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
// without adding to the history.
func (s *State) navigateSteps(n int, fx flatte.Effects[State]) {
	cur := s.caretPlace()
	back, forward := s.navigationBack, s.navigationForward
	var target place
	switch {
	case n < 0:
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
	case n > 0:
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
	s.openPlace(target, fx)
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
	s.quick.query.InsertText("#")
	s.rerank(fx)
}
