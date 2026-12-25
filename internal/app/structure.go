package app

import (
	"context"
	"slices"
	"time"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/symbols"
)

// structureCache is one file's parse: its symbols and the ranges a fold can
// hide. It lives on the file, so every pane showing it shares the ranges
// while each pane's view keeps its own folds. The launcher's '@', the
// Outline and folding all read it.
type structureCache struct {
	loaded  bool   // a parse has landed; its results stay while a newer one waits or runs
	ready   bool   // the results are for the text's current version
	pending bool   // a parse of version waits for typing to pause, or runs
	version uint64 // the text version the results are for, or the pending parse is
	tab     int    // the columns between tab stops they were read with
	// generation tells the newest parse's result from a superseded one.
	generation uint64
	wait       pause        // the pause before a parse after an edit
	folding    func(*State) // the fold command that waits for the pending parse (withFolds)
	symbols    []symbols.Symbol
	scopes     scopeIndex    // symbols as a tree (scopes.go): breadcrumbs and sticky scroll
	folds      []editor.Fold // sorted by start line, one per start
}

type structureResult struct {
	version   uint64
	structure symbols.Structure
}

// structureDelay is the pause in typing a parse waits for: a parse of a
// long file is too much work to repeat for every keystroke, or to run
// beside them (its allocations slow the loop down).
const structureDelay = 300 * time.Millisecond

// syncStructure keeps every shown file's symbols and fold ranges current.
func (s *State) syncStructure(fx flatte.Effects[State]) {
	for i := range s.panes {
		s.ensureStructure(s.paneFileAt(i).openFile, fx)
	}
}

// ensureStructure parses f when its structure is stale, at once when it
// opens and once typing pauses after an edit, and reports whether the current one is ready. A key while the
// parse waits starts the wait again.
func (s *State) ensureStructure(f *openFile, fx flatte.Effects[State]) bool {
	if f == nil || !f.ready() || f.light() || s.files[f.path] != f {
		return false
	}
	c := &f.structure
	version, tab := f.doc.Version(), f.doc.Tabs().Width()
	if c.version == version && c.tab == tab && (c.ready || c.pending) {
		if c.wait.waiting() && s.keyed {
			s.waitStructure(f, fx)
		}
		return c.ready
	}
	c.version, c.tab, c.ready, c.pending = version, tab, false, true
	c.folding = nil // it was for the text before
	if c.generation == 0 {
		s.parseStructure(f, fx)
		return false
	}
	s.waitStructure(f, fx)
	return false
}

// waitStructure (re)starts the pause before f's parse.
func (s *State) waitStructure(f *openFile, fx flatte.Effects[State]) {
	f.structure.wait.start(fx, "file.structure.wait:"+f.path, structureDelay, "", func(s *State) {
		if s.files[f.path] == f && f.ready() && f.structure.version == f.doc.Version() {
			s.parseStructure(f, fx)
		}
	})
}

// structureNow is ensureStructure for a reader that cannot wait for
// typing to pause (the launcher's '@', the Outline's first look): a
// waiting parse starts at once.
func (s *State) structureNow(f *openFile, fx flatte.Effects[State]) bool {
	if s.ensureStructure(f, fx) {
		return true
	}
	if f != nil && f.structure.wait.waiting() {
		f.structure.wait.stop()
		s.parseStructure(f, fx)
	}
	return false
}

// unsavedStructureNow is structureNow for every indexed file open with
// unsaved changes, whose definitions '#' takes from the buffer: whether
// all are read.
func (s *State) unsavedStructureNow(fx flatte.Effects[State]) bool {
	all := true
	for path, f := range s.files {
		if _, indexed := s.projectSymbols.files[path]; indexed && f.ready() && f.doc.Dirty() && !s.structureNow(f, fx) {
			all = false
		}
	}
	return all
}

// parseStructure parses f's current text off the loop.
func (s *State) parseStructure(f *openFile, fx flatte.Effects[State]) {
	c := &f.structure
	c.generation++
	generation, version, path, lang, source, tab := c.generation, c.version, f.path, f.lang, f.doc.Text(), c.tab
	flatte.Latest(fx, "file.structure:"+path,
		func(context.Context) (structureResult, error) {
			return structureResult{version: version, structure: symbols.Inspect(lang, source.String(), tab)}, nil
		},
		func(s *State, res structureResult, err error) {
			if err != nil || s.files[path] != f || f.structure.generation != generation || f.doc.Version() != res.version {
				return
			}
			f.structure.setParsed(res.structure, res.version)
			s.structureArrived(f, fx)
		})
}

// setParsed takes a parse of version.
func (c *structureCache) setParsed(st symbols.Structure, version uint64) {
	c.symbols, c.folds = st.Symbols, st.Folds
	c.scopes = buildScopes(st.Symbols)
	c.version, c.loaded, c.ready, c.pending = version, true, true, false
}

// follow keeps the symbols on their lines until the next parse.
func (c *structureCache) follow(hs editor.Hunks) {
	if !hs.Moves() || len(c.symbols) == 0 {
		return
	}
	syms := slices.Clone(c.symbols) // others read the parse's
	for i := range syms {
		syms[i].Line, _ = hs.At(syms[i].Line)
		syms[i].EndLine, _ = hs.At(syms[i].EndLine)
	}
	c.symbols, c.scopes.syms = syms, syms
}

// structureArrived follows a new parse: every view keeps the folds whose
// ranges are left, and what shows the symbols updates.
func (s *State) structureArrived(f *openFile, fx flatte.Effects[State]) {
	f.doc.ReconcileFolds(f.structure.folds)
	s.clampScroll()
	if run := f.structure.folding; run != nil {
		f.structure.folding = nil
		if s.currentFile().openFile == f {
			run(s)
		}
	}
	if s.quick.open && s.quick.symbolMode() == quickProjectSymbols && f.doc.Dirty() {
		s.rerank(fx) // '#' waits for unsaved files' definitions
	}
	if s.currentFile().openFile != f {
		return
	}
	if s.quick.open && s.quick.symbolMode() == quickFileSymbols {
		s.rerank(fx)
	}
	if s.toolOn(toolOutline) {
		s.revealOutlineCaret()
	}
}

// ShowOutlineForSnapshot opens the Outline pane with the open file's
// symbols, for the offscreen snapshot command, which runs no update loop.
func (s *State) ShowOutlineForSnapshot() {
	s.loadStructureSync()
	s.setTool(toolOutline, true)
	s.leaveHidden()
	s.revealOutlineCaret()
}

// FoldForSnapshot folds the foldable ranges that start on lines (0-based),
// for the offscreen snapshot command.
func (s *State) FoldForSnapshot(lines ...int) {
	s.loadStructureSync()
	v := s.paneView(s.pane)
	for _, line := range lines {
		if r, ok := v.regionAt(line); ok {
			v.file.doc.ToggleFold(r)
		}
	}
	s.clampScroll()
}

// loadStructureSync parses the current file on the calling goroutine, as
// the snapshot's single frame cannot wait for a job.
func (s *State) loadStructureSync() {
	f := s.currentFile()
	if !f.ready() || f.structure.ready && f.structure.version == f.doc.Version() {
		return
	}
	f.structure.tab = f.doc.Tabs().Width()
	f.structure.setParsed(symbols.Inspect(f.lang, f.doc.Text().String(), f.structure.tab), f.doc.Version())
}
