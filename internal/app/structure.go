package app

import (
	"context"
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
	// generation tells the newest parse's result from a superseded one.
	generation uint64
	wait       *flatte.Scope // the pause before a parse after an edit
	symbols    []symbols.Symbol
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

// ensureStructure parses f when its structure is stale, once typing
// pauses, and reports whether the current one is ready. A key while the
// parse waits starts the wait again.
func (s *State) ensureStructure(f *openFile, fx flatte.Effects[State]) bool {
	if f == nil || !f.ready() || s.files[f.path] != f {
		return false
	}
	c := &f.structure
	version := f.doc.Version()
	if c.version == version && (c.ready || c.pending) {
		if c.wait != nil && s.keyed {
			s.waitStructure(f, fx)
		}
		return c.ready
	}
	c.version, c.ready, c.pending = version, false, true
	s.waitStructure(f, fx)
	return false
}

// waitStructure (re)starts the pause before f's parse.
func (s *State) waitStructure(f *openFile, fx flatte.Effects[State]) {
	f.structure.stopWait()
	scope := flatte.NewScope(fx, "file.structure.wait:"+f.path)
	f.structure.wait = scope
	_ = flatte.ScopeEvery(scope, fx, structureDelay, func(s *State, _ time.Time) {
		if f.structure.wait != scope {
			return
		}
		f.structure.stopWait()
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
	if f != nil && f.structure.wait != nil {
		f.structure.stopWait()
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

// stopWait drops a pending pause before a parse.
func (c *structureCache) stopWait() {
	if c.wait != nil {
		c.wait.Cancel()
		c.wait = nil
	}
}

// parseStructure parses f's current text off the loop.
func (s *State) parseStructure(f *openFile, fx flatte.Effects[State]) {
	c := &f.structure
	c.generation++
	generation, version, path, lang, source := c.generation, c.version, f.path, f.lang, f.doc.Text()
	flatte.Latest(fx, "file.structure:"+path,
		func(context.Context) (structureResult, error) {
			return structureResult{version: version, structure: symbols.Inspect(lang, source.String())}, nil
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
	c.version, c.loaded, c.ready, c.pending = version, true, true, false
}

// editedStructure keeps f's fold ranges on their lines after an edit,
// until the parse that follows it lands.
func (f *openFile) editedStructure(e editor.Edit) {
	f.structure.folds = editor.ShiftFolds(f.structure.folds, e)
}

// structureArrived follows a new parse: every view keeps the folds whose
// ranges are left, and what shows the symbols updates.
func (s *State) structureArrived(f *openFile, fx flatte.Effects[State]) {
	f.doc.ReconcileFolds(f.structure.folds)
	s.clampScroll()
	if s.quick.open && s.quick.symbolMode() == quickProjectSymbols && f.doc.Dirty() {
		s.rerank(fx) // '#' waits for unsaved files' definitions
	}
	if s.currentFile().openFile != f {
		return
	}
	if s.quick.open && s.quick.symbolMode() == quickFileSymbols {
		s.rerank(fx)
	}
	if !s.hideOutline {
		s.revealOutlineCaret()
	}
}

// ShowOutlineForSnapshot opens the Outline pane with the open file's
// symbols, for the offscreen snapshot command, which runs no update loop.
func (s *State) ShowOutlineForSnapshot() {
	s.loadStructureSync()
	s.hideOutline = false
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
	f.structure.setParsed(symbols.Inspect(f.lang, f.doc.Text().String()), f.doc.Version())
}
