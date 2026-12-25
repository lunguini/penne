package app

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/odvcencio/gotreesitter"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/fuzzy"
	"github.com/lunguini/penne/internal/symbols"
	"github.com/lunguini/penne/internal/workspace"
)

const (
	maxProjectSymbolFiles = 10_000
	maxProjectSymbolBytes = 64 << 20
	// maxProjectSymbolCandidates bounds the files the index considers (and
	// the tree watch stats) in a project of a million files.
	maxProjectSymbolCandidates = 50_000
)

type indexedSymbolFile struct {
	symbols []symbols.Symbol
	display string
	lang    string // the language it was read as
	bytes   int64
}

// projectSymbolIndex is the definitions of the project's source files, for
// the launcher's '#'. It is built and kept up to date one way: the files
// pending (new, changed on disk, or gone) are read again off the loop.
type projectSymbolIndex struct {
	ready      bool // a build has landed
	running    bool // a pass is out: what changes meanwhile waits for the next
	generation uint64
	root       string
	files      map[string]indexedSymbolFile   // by path; replaced, never changed in place
	stamps     map[string]workspace.FileStamp // each file's as it was read; replaced, never changed in place
	pending    map[string]uint64              // files to read again, by a count of the times they were asked
	bytes      int64
	truncated  bool
}

// projectSymbolBuild is a pass over the pending files.
type projectSymbolBuild struct {
	files     map[string]indexedSymbolFile
	stamps    map[string]workspace.FileStamp
	processed map[string]bool
	bytes     int64
	truncated bool
}

type symbolFileCandidate struct {
	path    string // workspace relative, or absolute for an added folder
	root    string
	rel     string
	display string
	lang    string // as the editor would show it (languageFor)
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
	for _, file := range s.quickCandidatesUpTo(maxProjectSymbolCandidates) {
		// Shown as Go to File names it: by its folder once there are several.
		path, root, rel, display := file.path, s.root, file.path, file.label
		if folder := s.folderOf(file.path); folder != nil {
			root = folder.path
			rel = strings.TrimPrefix(filepath.Clean(file.path), filepath.Clean(folder.path)+string(filepath.Separator))
			rel = filepath.ToSlash(rel)
		} else if filepath.IsAbs(path) {
			if relative, ok := within(s.root, path); ok {
				path, rel, display = relative, relative, relative
			} else {
				continue
			}
		}
		path = filepath.ToSlash(filepath.Clean(path))
		rel = filepath.ToSlash(filepath.Clean(rel))
		lang, _ := s.languageFor(path)
		if !symbols.Indexable(rel, lang) || seen[path] {
			continue
		}
		seen[path] = true
		out = append(out, symbolFileCandidate{path: path, root: root, rel: rel, display: display, lang: lang})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].display != out[j].display {
			return out[i].display < out[j].display
		}
		return out[i].path < out[j].path
	})
	return out
}

// startProjectSymbolIndex builds the index anew: every candidate is
// pending.
func (s *State) startProjectSymbolIndex(fx flatte.Effects[State]) {
	index := &s.projectSymbols
	*index = projectSymbolIndex{
		generation: index.generation, root: s.root, pending: map[string]uint64{},
		files: map[string]indexedSymbolFile{}, stamps: map[string]workspace.FileStamp{},
	}
	for path := range s.readSymbolFiles().present {
		index.pending[path]++
	}
	s.scheduleProjectSymbolChanges(fx)
}

// symbolFileStamp is candidate's file's stamp now.
func symbolFileStamp(candidate symbolFileCandidate) workspace.FileStamp {
	return workspace.StatFile(filepath.Join(candidate.root, filepath.FromSlash(candidate.rel)))
}

// symbolFilePaths are the candidates' files by their index key, for
// workspace.WatchFiles.
func symbolFilePaths(paths []symbolFileCandidate) map[string]string {
	files := make(map[string]string, len(paths))
	for _, candidate := range paths {
		files[candidate.path] = filepath.Join(candidate.root, filepath.FromSlash(candidate.rel))
	}
	return files
}

func readProjectSymbolFile(candidate symbolFileCandidate, stamp workspace.FileStamp) (indexedSymbolFile, bool) {
	if !stamp.File() || stamp.Size > symbols.MaxBytes {
		return indexedSymbolFile{}, false
	}
	file, err := workspace.ReadFile(candidate.root, candidate.rel)
	if err != nil {
		return indexedSymbolFile{}, false
	}
	source := strings.Join(file.Lines, "\n")
	if symbols.Generated(source) {
		return indexedSymbolFile{}, false
	}
	return indexedSymbolFile{symbols: symbols.Extract(candidate.lang, source), display: candidate.display, lang: candidate.lang, bytes: stamp.Size}, true
}

// syncProjectSymbolIndex marks what changed since the index was read (and
// changed, as the tree watch saw it) to be read again. A pass that is out
// is not started over, its first one least: the next pass reads the rest.
func (s *State) syncProjectSymbolIndex(changed []string, fx flatte.Effects[State]) {
	index := &s.projectSymbols
	if index.root != s.root || !index.ready && !index.running {
		s.startProjectSymbolIndex(fx)
		return
	}
	present := s.readSymbolFiles().present
	if index.pending == nil {
		index.pending = map[string]uint64{}
	}
	for path := range index.stamps {
		if _, ok := present[path]; !ok {
			index.pending[path]++
		}
	}
	for path, candidate := range present {
		if _, ok := index.stamps[path]; !ok {
			if _, asked := index.pending[path]; !asked { // a pass out may be reading it
				index.pending[path] = 1
			}
		} else if file, ok := index.files[path]; ok && file.lang != candidate.lang {
			index.pending[path]++ // its language was chosen anew
		}
	}
	s.reindexFiles(changed, fx)
}

// reindexFiles marks files of the index as changed, and has those marked
// read again unless a pass is out.
func (s *State) reindexFiles(changed []string, fx flatte.Effects[State]) {
	index := &s.projectSymbols
	if index.pending == nil {
		index.pending = map[string]uint64{}
	}
	for _, path := range changed {
		index.pending[path]++
	}
	if len(index.pending) > 0 && !index.running {
		s.scheduleProjectSymbolChanges(fx)
	}
}

// scheduleProjectSymbolChanges reads the pending files again off the loop,
// as one pass; what a pass leaves (its byte budget spent) waits for the
// next.
func (s *State) scheduleProjectSymbolChanges(fx flatte.Effects[State]) {
	index := &s.projectSymbols
	root := s.root
	index.generation++
	index.running = true
	generation := index.generation
	pending := maps.Clone(index.pending)
	present, files, stamps := s.symbolFiles().present, index.files, index.stamps
	usedBytes, truncated := index.bytes, index.truncated
	flatte.Latest(fx, "quickopen.project-symbols",
		func(ctx context.Context) (projectSymbolBuild, error) {
			return updateProjectSymbols(ctx, pending, present, maps.Clone(files), maps.Clone(stamps), usedBytes, truncated), nil
		},
		func(s *State, result projectSymbolBuild, err error) {
			if s.root != root || s.projectSymbols.generation != generation {
				return
			}
			index := &s.projectSymbols
			index.running = false
			if err != nil {
				return
			}
			index.ready = true
			index.files, index.stamps = result.files, result.stamps
			index.bytes, index.truncated = result.bytes, result.truncated
			for path, token := range pending {
				if result.processed[path] && index.pending[path] == token {
					delete(index.pending, path)
				}
			}
			if s.quick.open && s.quick.symbolMode() == quickProjectSymbols {
				s.rerank(fx)
			}
			if len(index.pending) > 0 {
				s.scheduleProjectSymbolChanges(fx)
			}
		})
}

// updateProjectSymbols reads pending's files again into files and stamps
// (which it changes): a candidate no longer present leaves the index, one
// too large or not a file keeps only its stamp. A pass stops at the work
// caps; the index stops growing, truncated, at the total ones.
func updateProjectSymbols(ctx context.Context, pending map[string]uint64, present map[string]symbolFileCandidate, files map[string]indexedSymbolFile, stamps map[string]workspace.FileStamp, usedBytes int64, truncated bool) projectSymbolBuild {
	processed := make(map[string]bool, len(pending))
	paths := slices.Sorted(maps.Keys(pending))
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
		stamp := symbolFileStamp(candidate)
		old, hadOld := files[path]
		if hadOld {
			usedBytes -= old.bytes
		}
		delete(files, path)
		if !stamp.File() || stamp.Size > symbols.MaxBytes {
			stamps[path] = stamp
			processed[path] = true
			workFiles++
			continue
		}
		if workBytes+stamp.Size > maxProjectSymbolBytes {
			if hadOld {
				files[path] = old
				usedBytes += old.bytes
			}
			break
		}
		workFiles++
		workBytes += stamp.Size
		stamps[path] = stamp
		processed[path] = true
		if len(files) >= maxProjectSymbolFiles || usedBytes+stamp.Size > maxProjectSymbolBytes {
			truncated = true
			continue
		}
		if file, ok := readProjectSymbolFile(candidate, stamp); ok {
			files[path] = file
			usedBytes += file.bytes
		}
	}
	gotreesitter.DrainArenaPools()
	return projectSymbolBuild{files: files, stamps: stamps, processed: processed, bytes: usedBytes, truncated: truncated}
}

// projectQuickSymbolSources are the index's files, an open file with
// unsaved changes as its buffer has them (symbols the editor parsed):
// the caret goes where the editor shows the definition, not the disk.
func (s *State) projectQuickSymbolSources() []quickSymbolSource {
	sources := make([]quickSymbolSource, 0, len(s.projectSymbols.files))
	for path, file := range s.projectSymbols.files {
		syms := file.symbols
		if f := s.files[path]; f != nil && f.ready() && f.doc.Dirty() && f.structure.loaded {
			syms = f.structure.symbols
		}
		sources = append(sources, quickSymbolSource{path: file.display, openPath: path, symbols: syms})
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
			if project && (symbol.Kind == symbols.KindField || symbol.Kind == symbols.KindInterfaceMethod || symbol.Container != "" && symbol.Kind != symbols.KindMethod && !symbol.Member) {
				continue
			}
			indent := ""
			if symbol.Container != "" {
				indent = "  "
			}
			label := indent + symbolKindGlyph(symbol.Kind) + " " + symbol.Name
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
				label: label, detail: detail, text: text, labelRunes: len([]rune(label)), icon: layout.IconBlank,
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
		shift := 2 // the kind's mark and a space
		if entry.symbol.Container != "" {
			shift += 2 // child labels have a two-cell visual indent
		}
		for i := range entry.pos {
			entry.pos[i] += shift
		}
		ranked = append(ranked, entry)
	}
	return ranked
}

// symbolKindGlyph is a definition kind's mark in the launcher's symbol
// results and the Outline (Flatte has no icons for definition kinds).
func symbolKindGlyph(kind string) string {
	switch {
	case kind == symbols.KindFunction, kind == symbols.KindConstructor:
		return "ƒ"
	case kind == symbols.KindMethod, kind == symbols.KindInterfaceMethod:
		return "m"
	case symbols.TypeKind(kind):
		return "T"
	case kind == symbols.KindField:
		return "f"
	case kind == symbols.KindConstant:
		return "C"
	case kind == symbols.KindVariable:
		return "v"
	}
	return "·"
}

func quickSymbolKind(kind string) string {
	switch kind {
	case symbols.KindFunction:
		return "func"
	case symbols.KindConstant:
		return "const"
	case symbols.KindVariable:
		return "var"
	case symbols.KindInterfaceMethod:
		return symbols.KindMethod
	case symbols.KindConstructor:
		return "ctor"
	default:
		return kind
	}
}

func (s *State) previewQuickSelection() {
	if s.quick.symbolMode() != quickFileSymbols || s.quick.cursor < 0 || s.quick.cursor >= len(s.quick.entries) {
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

// buildProjectSymbolIndexForSnapshot builds the index on the calling
// goroutine, as the snapshot's single frame cannot wait for a job.
func (s *State) buildProjectSymbolIndexForSnapshot() {
	paths := s.projectSymbolCandidates()
	pending := make(map[string]uint64, len(paths))
	present := make(map[string]symbolFileCandidate, len(paths))
	for _, candidate := range paths {
		pending[candidate.path], present[candidate.path] = 1, candidate
	}
	result := updateProjectSymbols(context.Background(), pending, present, map[string]indexedSymbolFile{}, map[string]workspace.FileStamp{}, 0, false)
	s.projectSymbols = projectSymbolIndex{ready: true, root: s.root, files: result.files, stamps: result.stamps, bytes: result.bytes, truncated: result.truncated}
}

// snapshotQuickRank ranks the launcher's query on the calling goroutine,
// as rerank would, for the snapshot's single frame: the symbols it needs
// are read first.
func (s *State) snapshotQuickRank() quickRank {
	switch s.quick.symbolMode() {
	case quickFileSymbols:
		s.loadStructureSync()
	case quickProjectSymbols:
		s.buildProjectSymbolIndexForSnapshot()
	}
	rank, message, _ := s.quickRanker(flatte.Effects[State]{})
	if rank == nil {
		return quickRank{message: message}
	}
	return rank()
}
