package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/odvcencio/gotreesitter"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/fuzzy"
	"github.com/lunguini/penne/internal/symbols"
	"github.com/lunguini/penne/internal/workspace"
)

const (
	maxProjectSymbolFiles = 10_000
	maxProjectSymbolBytes = 64 << 20
)

type indexedSymbolFile struct {
	symbols []symbols.Symbol
	display string
	bytes   int64
}

type symbolDiskStamp struct {
	exists  bool
	regular bool
	modTime int64
	size    int64
}

type projectSymbolIndex struct {
	ready      bool
	generation uint64
	root       string
	files      map[string]indexedSymbolFile
	stamps     map[string]symbolDiskStamp
	pending    map[string]uint64
	bytes      int64
	truncated  bool
	elapsed    time.Duration
}

type projectSymbolBuild struct {
	files     map[string]indexedSymbolFile
	stamps    map[string]symbolDiskStamp
	processed map[string]bool
	bytes     int64
	truncated bool
	elapsed   time.Duration
}

type symbolFileCandidate struct {
	path    string // workspace relative, or absolute for an added folder
	root    string
	rel     string
	display string
}

type currentSymbolState struct {
	path       string
	version    uint64
	symbols    []symbols.Symbol
	ready      bool
	pending    bool
	generation uint64
}

type currentSymbolResult struct {
	path    string
	version uint64
	symbols []symbols.Symbol
}

type quickSymbolSource struct {
	path     string // display path
	openPath string
	symbols  []symbols.Symbol
}

type quickPreview struct {
	path       string
	file       *openFile
	pane       int
	viewID     int
	selections []editor.Sel
	primary    int
	scroll     int
	frac       float64
	left       int
	col        int
}

func (s *State) projectSymbolCandidates() []symbolFileCandidate {
	seen := make(map[string]bool)
	var out []symbolFileCandidate
	for _, file := range s.quickCandidates() {
		path, root, rel, display := file.path, s.root, file.path, file.path
		if folder := s.folderOf(file.path); folder != nil {
			root = folder.path
			rel = strings.TrimPrefix(filepath.Clean(file.path), filepath.Clean(folder.path)+string(filepath.Separator))
			rel = filepath.ToSlash(rel)
			display = file.label
		} else if filepath.IsAbs(path) {
			if relative, ok := within(s.root, path); ok {
				path, rel, display = relative, relative, relative
			} else {
				continue
			}
		}
		path = filepath.ToSlash(filepath.Clean(path))
		rel = filepath.ToSlash(filepath.Clean(rel))
		if !symbols.SourceFiles(rel) || seen[path] {
			continue
		}
		seen[path] = true
		out = append(out, symbolFileCandidate{path: path, root: root, rel: rel, display: display})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].display != out[j].display {
			return out[i].display < out[j].display
		}
		return out[i].path < out[j].path
	})
	return out
}

func (s *State) startProjectSymbolIndex(fx flatte.Effects[State]) {
	root := s.root
	paths := s.projectSymbolCandidates()
	index := &s.projectSymbols
	index.generation++
	index.root, index.ready, index.pending = root, false, nil
	generation := index.generation
	flatte.Latest(fx, "quickopen.project-symbols",
		func(ctx context.Context) (projectSymbolBuild, error) {
			return buildProjectSymbols(ctx, paths), nil
		},
		func(s *State, result projectSymbolBuild, err error) {
			if s.root != root || s.projectSymbols.generation != generation {
				return
			}
			if err != nil {
				s.projectSymbols = projectSymbolIndex{ready: true, generation: generation, root: root}
				return
			}
			s.projectSymbols = projectSymbolIndex{
				ready: true, generation: generation, root: root,
				files: result.files, stamps: result.stamps, bytes: result.bytes,
				truncated: result.truncated, elapsed: result.elapsed,
			}
			if s.quick.open && quickSymbolScope(s.quick.query.Value) == '#' {
				s.rerank(fx)
			}
		})
}

func buildProjectSymbols(ctx context.Context, paths []symbolFileCandidate) projectSymbolBuild {
	started := time.Now()
	result := projectSymbolBuild{files: make(map[string]indexedSymbolFile), stamps: make(map[string]symbolDiskStamp, len(paths))}
	usedFiles := 0
	usedBytes := int64(0)
	for _, candidate := range paths {
		if err := ctx.Err(); err != nil {
			break
		}
		stamp := statSymbolFile(candidate)
		result.stamps[candidate.path] = stamp
		if !stamp.regular {
			continue
		}
		if usedFiles >= maxProjectSymbolFiles || stamp.size > symbols.MaxBytes || usedBytes+stamp.size > maxProjectSymbolBytes {
			result.truncated = true
			continue
		}
		usedFiles++
		usedBytes += stamp.size
		file, ok := readProjectSymbolFile(candidate, stamp)
		if !ok {
			continue
		}
		result.bytes += file.bytes
		result.files[candidate.path] = file
	}
	gotreesitter.DrainArenaPools()
	result.elapsed = time.Since(started)
	return result
}

func statSymbolFile(candidate symbolFileCandidate) symbolDiskStamp {
	info, err := os.Stat(filepath.Join(candidate.root, filepath.FromSlash(candidate.rel)))
	if err != nil {
		return symbolDiskStamp{}
	}
	return symbolDiskStamp{exists: true, regular: info.Mode().IsRegular(), modTime: info.ModTime().UnixNano(), size: info.Size()}
}

func readProjectSymbolFile(candidate symbolFileCandidate, stamp symbolDiskStamp) (indexedSymbolFile, bool) {
	if !stamp.regular || stamp.size > symbols.MaxBytes {
		return indexedSymbolFile{}, false
	}
	file, err := workspace.ReadFile(candidate.root, candidate.rel)
	if err != nil {
		return indexedSymbolFile{}, false
	}
	source := strings.Join(file.Lines, "\n")
	if generatedSource(source) {
		return indexedSymbolFile{}, false
	}
	return indexedSymbolFile{symbols: symbols.Extract(candidate.rel, source), display: candidate.display, bytes: stamp.size}, true
}

func generatedSource(source string) bool {
	if len(source) > 4096 {
		source = source[:4096]
	}
	lower := strings.ToLower(source)
	return strings.Contains(lower, "code generated") && strings.Contains(lower, "do not edit") ||
		strings.Contains(lower, "@generated") || strings.Contains(lower, "auto-generated file")
}

func (s *State) syncProjectSymbolIndex(changed []string, fx flatte.Effects[State]) {
	index := &s.projectSymbols
	if !index.ready || index.root != s.root {
		s.startProjectSymbolIndex(fx)
		return
	}
	paths := s.projectSymbolCandidates()
	present := make(map[string]symbolFileCandidate, len(paths))
	for _, candidate := range paths {
		present[candidate.path] = candidate
	}
	if index.pending == nil {
		index.pending = map[string]uint64{}
	}
	for path := range index.stamps {
		if _, ok := present[path]; !ok {
			index.pending[path]++
		}
	}
	for path := range present {
		if _, ok := index.stamps[path]; !ok {
			index.pending[path]++
		}
	}
	for _, path := range changed {
		index.pending[path]++
	}
	if len(index.pending) == 0 {
		return
	}
	s.scheduleProjectSymbolChanges(paths, fx)
}

func (s *State) scheduleProjectSymbolChanges(paths []symbolFileCandidate, fx flatte.Effects[State]) {
	index := &s.projectSymbols
	root := s.root
	index.generation++
	generation := index.generation
	pending := make(map[string]uint64, len(index.pending))
	for path, token := range index.pending {
		pending[path] = token
	}
	present := make(map[string]symbolFileCandidate, len(paths))
	for _, candidate := range paths {
		present[candidate.path] = candidate
	}
	oldFiles := cloneIndexedFiles(index.files)
	oldStamps := cloneSymbolStamps(index.stamps)
	oldBytes := index.bytes
	oldTruncated := index.truncated
	flatte.Latest(fx, "quickopen.project-symbols",
		func(ctx context.Context) (projectSymbolBuild, error) {
			return updateProjectSymbols(ctx, pending, present, oldFiles, oldStamps, oldBytes, oldTruncated), nil
		},
		func(s *State, result projectSymbolBuild, err error) {
			if s.root != root || s.projectSymbols.generation != generation || err != nil {
				return
			}
			index := &s.projectSymbols
			index.files, index.stamps = result.files, result.stamps
			index.bytes, index.truncated = result.bytes, result.truncated
			for path, token := range pending {
				if result.processed[path] && index.pending[path] == token {
					delete(index.pending, path)
				}
			}
			if s.quick.open && quickSymbolScope(s.quick.query.Value) == '#' {
				s.rerank(fx)
			}
			if len(index.pending) > 0 {
				s.scheduleProjectSymbolChanges(s.projectSymbolCandidates(), fx)
			}
		})
}

func updateProjectSymbols(ctx context.Context, pending map[string]uint64, present map[string]symbolFileCandidate, files map[string]indexedSymbolFile, stamps map[string]symbolDiskStamp, usedBytes int64, truncated bool) projectSymbolBuild {
	started := time.Now()
	processed := make(map[string]bool, len(pending))
	paths := make([]string, 0, len(pending))
	for path := range pending {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	workFiles := 0
	workBytes := int64(0)
	for _, path := range paths {
		if ctx.Err() != nil || workFiles >= maxProjectSymbolFiles {
			break
		}
		candidate, found := present[path]
		if !found {
			if old, ok := files[path]; ok {
				usedBytes -= old.bytes
				delete(files, path)
			}
			delete(stamps, path)
			processed[path] = true
			workFiles++
			continue
		}
		stamp := statSymbolFile(candidate)
		old, hadOld := files[path]
		if hadOld {
			usedBytes -= old.bytes
		}
		delete(files, path)
		if !stamp.regular || stamp.size > symbols.MaxBytes {
			stamps[path] = stamp
			processed[path] = true
			workFiles++
			continue
		}
		if workBytes+stamp.size > maxProjectSymbolBytes {
			if hadOld {
				files[path] = old
				usedBytes += old.bytes
			}
			break
		}
		workFiles++
		workBytes += stamp.size
		stamps[path] = stamp
		if len(files) >= maxProjectSymbolFiles || usedBytes+stamp.size > maxProjectSymbolBytes {
			truncated = true
			processed[path] = true
			continue
		}
		file, ok := readProjectSymbolFile(candidate, stamp)
		if !ok {
			processed[path] = true
			continue
		}
		files[path] = file
		usedBytes += file.bytes
		processed[path] = true
	}
	gotreesitter.DrainArenaPools()
	return projectSymbolBuild{files: files, stamps: stamps, processed: processed, bytes: usedBytes, truncated: truncated, elapsed: time.Since(started)}
}

func cloneIndexedFiles(files map[string]indexedSymbolFile) map[string]indexedSymbolFile {
	clone := make(map[string]indexedSymbolFile, len(files))
	for path, file := range files {
		clone[path] = file
	}
	return clone
}

func cloneSymbolStamps(stamps map[string]symbolDiskStamp) map[string]symbolDiskStamp {
	clone := make(map[string]symbolDiskStamp, len(stamps))
	for path, stamp := range stamps {
		clone[path] = stamp
	}
	return clone
}

func watchProjectSymbolFiles(ctx context.Context, paths []symbolFileCandidate, before map[string]symbolDiskStamp) ([]string, map[string]symbolDiskStamp, error) {
	current := make(map[string]symbolDiskStamp, len(paths))
	var changed []string
	for _, candidate := range paths {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		stamp := statSymbolFile(candidate)
		current[candidate.path] = stamp
		if old, ok := before[candidate.path]; !ok || old != stamp {
			changed = append(changed, candidate.path)
		}
	}
	for path := range before {
		if _, ok := current[path]; !ok {
			changed = append(changed, path)
		}
	}
	slices.Sort(changed)
	return changed, current, nil
}

func (s *State) ensureCurrentSymbols(f *openFile, fx flatte.Effects[State]) bool {
	if f == nil || !f.ready() {
		return false
	}
	version := f.doc.Version()
	cache := &s.currentSymbols
	if cache.path == f.path && cache.version == version && cache.ready {
		return true
	}
	if cache.path == f.path && cache.version == version && cache.pending {
		return false
	}
	cache.generation++
	cache.path, cache.version = f.path, version
	cache.symbols, cache.ready, cache.pending = nil, false, true
	generation, path, source := cache.generation, f.path, f.doc.Text()
	flatte.Latest(fx, "quickopen.current-symbols",
		func(context.Context) (currentSymbolResult, error) {
			return currentSymbolResult{path: path, version: version, symbols: symbols.Extract(path, source.String())}, nil
		},
		func(s *State, result currentSymbolResult, err error) {
			cache := &s.currentSymbols
			if err != nil || cache.generation != generation || cache.path != path || cache.version != version || s.files[path] != f || f.doc.Version() != version {
				return
			}
			cache.symbols, cache.ready, cache.pending = result.symbols, true, false
			if s.quick.open && quickSymbolScope(s.quick.query.Value) == '@' && s.currentFile().path == path {
				s.rerank(fx)
			}
		})
	return false
}

func (s *State) projectQuickSymbolSources() []quickSymbolSource {
	sources := make([]quickSymbolSource, 0, len(s.projectSymbols.files))
	for path, file := range s.projectSymbols.files {
		sources = append(sources, quickSymbolSource{path: file.display, openPath: path, symbols: file.symbols})
	}
	sort.Slice(sources, func(i, j int) bool {
		if sources[i].path != sources[j].path {
			return sources[i].path < sources[j].path
		}
		return sources[i].openPath < sources[j].openPath
	})
	return sources
}

func rankQuickSymbols(sources []quickSymbolSource, query string, project bool) []quickEntry {
	var entries []quickEntry
	for _, source := range sources {
		for _, symbol := range source.symbols {
			if project && (symbol.Kind == "field" || symbol.Kind == "interface method" || symbol.Container != "" && symbol.Kind != "method") {
				continue
			}
			label := symbol.Name
			if symbol.Container != "" {
				label = "  " + label
			}
			detail := quickSymbolKind(symbol.Kind)
			if symbol.Container != "" {
				detail += " · " + symbol.Container
			}
			switch {
			case project && source.path != "":
				detail += " · " + filepath.ToSlash(source.path) + ":" + fmt.Sprint(symbol.Line+1)
			default: // the current file: its name is already in the tab
				detail += " · line " + fmt.Sprint(symbol.Line+1)
			}
			text := quickDisplayText(label, detail, "")
			entries = append(entries, quickEntry{
				kind: quickEntrySymbol, group: "Symbols", key: fmt.Sprintf("symbol:%s:%d:%d:%s", source.openPath, symbol.Line, symbol.Col, symbol.Name),
				symbolPath: source.openPath, symbol: symbol, projectSymbol: project,
				label: label, detail: detail, text: text, labelRunes: len([]rune(label)),
			})
		}
	}
	if query == "" {
		return entries[:min(len(entries), quickLimit)]
	}
	texts := make([]string, len(entries))
	for i := range entries {
		texts[i] = entries[i].symbol.Name
	}
	var ranked []quickEntry
	for _, hit := range fuzzy.Rank(query, texts, quickLimit) {
		entry := entries[hit.Index]
		entry.pos, entry.score = hit.Pos, hit.Score
		if entry.symbol.Container != "" {
			for i := range entry.pos {
				entry.pos[i] += 2 // child labels have a two-cell visual indent
			}
		}
		ranked = append(ranked, entry)
	}
	return ranked
}

func quickSymbolKind(kind string) string {
	switch kind {
	case "function":
		return "func"
	case "constant":
		return "const"
	case "variable":
		return "var"
	case "interface method":
		return "method"
	case "constructor":
		return "ctor"
	default:
		return kind
	}
}

func quickSymbolScope(input string) rune {
	if input == "" {
		return 0
	}
	if input[0] == '@' || input[0] == '#' {
		return rune(input[0])
	}
	return 0
}

func (s *State) previewQuickSelection() {
	if quickSymbolScope(s.quick.query.Value) != '@' || s.quick.cursor < 0 || s.quick.cursor >= len(s.quick.entries) {
		return
	}
	entry := s.quick.entries[s.quick.cursor]
	if entry.kind != quickEntrySymbol || entry.projectSymbol {
		return
	}
	if s.quick.preview == nil {
		current := s.currentFile()
		if !current.ready() {
			return
		}
		selections, primary := current.doc.Sels()
		s.quick.preview = &quickPreview{
			path: current.path, file: current.openFile, pane: s.pane, viewID: current.viewID,
			selections: selections, primary: primary,
			scroll: current.scroll, frac: current.frac,
			left: current.left, col: current.col,
		}
	}
	current := s.currentFile()
	if current.path != entry.symbolPath || current.openFile != s.quick.preview.file {
		return
	}
	current.doc.SetCursor(buffer.Pos{Line: entry.symbol.Line, Col: entry.symbol.Col}, false)
	s.ensureVisible()
}

func (s *State) restoreQuickPreview() {
	preview := s.quick.preview
	if preview == nil || preview.pane < 0 || preview.pane >= len(s.panes) || s.files[preview.path] != preview.file {
		return
	}
	if view := preview.file.doc.View(preview.viewID); view != nil {
		view.SetSels(preview.selections, preview.primary)
	}
	pane := &s.panes[preview.pane]
	pane.scroll, pane.frac, pane.left, pane.col = preview.scroll, preview.frac, preview.left, preview.col
}

func (s *State) acceptQuickSymbol(entry quickEntry, fx flatte.Effects[State], alternate bool) {
	if !entry.projectSymbol {
		current := s.currentFile()
		if current.ready() && current.path == entry.symbolPath {
			current.doc.SetCursor(buffer.Pos{Line: entry.symbol.Line, Col: entry.symbol.Col}, false)
			s.ensureVisible()
			s.focus.Select(int(PaneEditor))
			s.quick.keepPreview = true
		}
		s.closeQuick()
		return
	}
	path := entry.symbolPath
	if s.jumps == nil {
		s.jumps = map[string]place{}
	}
	s.jumps[path] = place{path: path, line: entry.symbol.Line + 1, col: entry.symbol.Col + 1}
	s.closeQuick()
	s.openQuickFile(path, alternate, fx)
	if f := s.files[path]; f != nil && f.ready() {
		s.jump(f)
	}
}

func (s *State) buildProjectSymbolIndexForSnapshot() {
	root := s.root
	result := buildProjectSymbols(context.Background(), s.projectSymbolCandidates())
	s.projectSymbols = projectSymbolIndex{ready: true, root: root, files: result.files, stamps: result.stamps, bytes: result.bytes, truncated: result.truncated, elapsed: result.elapsed}
}

func (s *State) snapshotQuickRank(input string) quickRank {
	switch scope := quickSymbolScope(input); scope {
	case '@':
		current := s.currentFile()
		if !current.ready() {
			return quickRank{message: "Open a source file to search its symbols"}
		}
		source := current.openFile.doc.Text().String()
		found := symbols.Extract(current.path, source)
		return quickRank{entries: rankQuickSymbols([]quickSymbolSource{{path: current.path, openPath: current.path, symbols: found}}, strings.TrimSpace(input[1:]), false)}
	case '#':
		s.buildProjectSymbolIndexForSnapshot()
		return quickRank{entries: rankQuickSymbols(s.projectQuickSymbolSources(), strings.TrimSpace(input[1:]), true)}
	default:
		return rankQuickEntries(s.quick.candidates, s.quick.catalog, input, false)
	}
}
