package app

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"image/color"
	"io"
	"os"
	"path/filepath"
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
)

const navigationTimeout = 5 * time.Second

type navigationKind uint8

const (
	navigationDefinitions navigationKind = iota + 1
	navigationReferences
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
	kind    navigationKind
	pane    int
	anchor  buffer.Pos
	targets []navigationTarget
	rows    []navigationRow
	cursor  int
	top     int
	total   int
	clipped bool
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

// Go to Definition asks the current language server, or uses the project
// symbol index if no server is configured or available.
func (s *State) goToDefinition(fx flatte.Effects[State]) {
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
	svc := s.servers.services[f.lang]
	if svc == nil || s.servers.missing[f.lang] || s.servers.failed[f.lang] {
		s.projectFallbackDefinition(at, word, fx)
		return
	}
	version, root, rootAbs, path, pane := f.lspVersion, s.root, s.rootAbs(), f.path, s.pane
	docVersion := f.doc.Version()
	if version == 0 {
		s.projectFallbackDefinition(at, word, fx)
		return
	}
	uri := s.fileURI(path)
	position := lsp.TextPosition(f.doc.Text(), at)
	sources := s.navigationSources()
	flatte.Latest(fx, "navigation.request", func(ctx context.Context) (navigationResult, error) {
		ctx, cancel := context.WithTimeout(ctx, navigationTimeout)
		defer cancel()
		locations, err := svc.service.Definition(ctx, lsp.PositionQuery{URI: uri, Version: version, At: position})
		if err != nil {
			return navigationResult{}, err
		}
		targets, total, clipped := navigationTargets(ctx, rootAbs, locations, sources)
		return navigationResult{targets: targets, total: total, clipped: clipped}, nil
	}, func(s *State, result navigationResult, err error) {
		if s.navigationSeq != seq || s.root != root || s.pane != pane || s.currentFile().openFile != f || s.files[path] != f || f.doc.Version() != docVersion {
			return
		}
		if errors.Is(err, lsp.ErrDefinitionUnsupported) || errors.Is(err, lsp.ErrStopped) {
			s.projectFallbackDefinition(at, word, fx)
			return
		}
		if err != nil {
			s.notice = "Go to Definition failed: " + err.Error()
			return
		}
		s.showDefinitionTargets(at, result.targets, fx)
	})
}

func (s *State) showDefinitionTargets(at buffer.Pos, targets []navigationTarget, fx flatte.Effects[State]) {
	switch len(targets) {
	case 0:
		s.notice = "No definition found"
	case 1:
		s.openNavigationTarget(targets[0], fx)
	default:
		s.openNavigationPopup(navigationDefinitions, at, targets, len(targets), false)
	}
}

func (s *State) projectFallbackDefinition(at buffer.Pos, word string, fx flatte.Effects[State]) {
	targets := s.projectDefinitionTargets(word)
	if s.projectSymbols.ready {
		s.showDefinitionTargets(at, targets, fx)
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
	svc := s.servers.services[f.lang]
	if svc == nil || s.servers.missing[f.lang] || s.servers.failed[f.lang] || f.lspVersion == 0 {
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
	x, y, _, ok := v.positionPoint(n.anchor, g)
	if !ok {
		return nil
	}
	mark := layout.Col{NodeBase: layout.NodeBase{
		ID: idNavigationAnchor, Overlay: true, Anchor: v.id(idEditorBody), At: &layout.Point{X: x, Y: y},
		W: layout.Fixed(1), H: layout.Fixed(1), NoPadding: true, Box: layout.Box{Background: color.Transparent},
	}}
	var rows []layout.Node
	for _, row := range n.rows {
		if row.target < 0 {
			rows = append(rows, layout.Label{NodeBase: layout.NodeBase{H: layout.RowSize(), PadLeft: 1}, Text: row.group, Style: layout.TextStyle{Role: layout.TextSubtle, Bold: true}, Truncate: true})
			continue
		}
		target := n.targets[row.target]
		id := navigationRowID(row.target)
		selected := row.target == n.cursor
		if n.kind == navigationReferences {
			runs := []layout.Run{{Text: strconv.Itoa(target.line+1) + "  ", Style: subtle}, {Text: target.text, Style: body}}
			rows = append(rows, kit.ListRow{ID: id, Runs: runs, Selected: selected, Active: true, Plain: true}.Layout())
		} else {
			title := fmt.Sprintf("%s:%d", s.navigationLabel(target.path), target.line+1)
			rows = append(rows, kit.ListRow{ID: id, Title: title, Meta: target.text, Selected: selected, Active: true, Plain: true, KeepEnd: len(filepath.Ext(target.path))}.Layout())
		}
	}
	visible := min(navigationRows, len(n.rows))
	name, total := "Definitions", len(n.targets)
	if n.kind == navigationReferences {
		name = "References"
	}
	count := fmt.Sprintf("%s · %d", name, total)
	if n.clipped {
		count = fmt.Sprintf("%s · first %d of %d", name, len(n.targets), n.total)
	}
	children := []layout.Node{
		layout.Label{NodeBase: layout.NodeBase{H: layout.RowSize(), PadLeft: 1, PadRight: 1}, Text: count, Style: layout.TextStyle{Role: layout.TextCaption}, Truncate: true},
		layout.Scroll{NodeBase: layout.NodeBase{ID: idNavigationList, W: layout.Grow(1), H: layout.Fixed(visible)}, OffsetY: n.top, Child: layout.Col{Children: rows}},
	}
	return []layout.Node{mark, kit.Popover{ID: idNavigationPanel, Anchor: idNavigationAnchor, Width: pickerWidth(frameW, g), Children: children}.Layout()}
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
	n.cursor = min(max(n.cursor+delta, 0), len(n.targets)-1)
	row := n.rowFor(n.cursor)
	visible := min(navigationRows, len(n.rows))
	if row < n.top {
		n.top = row
	} else if row >= n.top+visible {
		n.top = row - visible + 1
	}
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
	switch m.Button {
	case flatte.MouseWheelUp:
		n.top = max(n.top-wheelLines, 0)
		return
	case flatte.MouseWheelDown:
		n.top = min(n.top+wheelLines, max(len(n.rows)-navigationRows, 0))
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
	s.openNavigationTarget(n.targets[index], fx)
}

func (s *State) openNavigationTarget(target navigationTarget, fx flatte.Effects[State]) {
	s.closeNavigation()
	s.pushNavigationBack(target)
	s.openAt(place{path: target.path, line: target.line + 1, col: target.col + 1}, fx)
}

func (s *State) pushNavigationBack(target navigationTarget) {
	f := s.currentFile().openFile
	if f == nil || !f.ready() {
		return
	}
	cur := s.currentFile().doc.Cursor()
	if f.path == target.path && cur.Line == target.line && cur.Col == target.col {
		return
	}
	p := place{path: f.path, line: cur.Line + 1, col: cur.Col + 1}
	if len(s.navigationBack) > 0 && s.navigationBack[len(s.navigationBack)-1] == p {
		return
	}
	s.navigationBack = append(s.navigationBack, p)
	if len(s.navigationBack) > 100 {
		copy(s.navigationBack, s.navigationBack[len(s.navigationBack)-100:])
		s.navigationBack = s.navigationBack[:100]
	}
}

func (s *State) navigateBack(fx flatte.Effects[State]) {
	if len(s.navigationBack) == 0 {
		s.notice = "No navigation history"
		return
	}
	i := len(s.navigationBack) - 1
	p := s.navigationBack[i]
	s.navigationBack = s.navigationBack[:i]
	s.closeNavigation()
	s.openAt(p, fx)
}

func (s *State) closeNavigation() {
	s.navigation = nil
	s.navigationSeq++
}
