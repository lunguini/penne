package app

import (
	"context"
	"errors"
	"slices"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/workspace"
)

// Saving an open file. A save is asked for (after the write under way, or
// while a read-only file's question is up), prepared (formatted) and
// written. The document is shared, so whichever window started the save,
// every window that has the file asks saveOut; what must not go before it
// (quitting, closing a window or a tab, switching workspace) asks saveWait.
// Its end is savesEnded, whoever still has the document (keeperOf).

// saveOut reports whether a save of the document is asked for, being
// prepared or being written.
func (d *fileDoc) saveOut() bool {
	return d.saving || d.formatting || d.roAsking || d.saveNext.again
}

// saveWait says what leaving waits for ("": nothing): a change across files
// any window writes, a save of one of this window's files, or one it runs
// itself for a file whose tab is gone, whose end would be lost with it.
func (s *State) saveWait() string {
	if name := s.shared().changing(); name != "" {
		return "Writing " + name
	}
	var names []string
	for _, f := range s.files {
		if f.fileDoc != nil && f.saveOut() {
			names = append(names, baseName(f.path))
		}
	}
	for _, name := range s.savesRun {
		names = append(names, name)
	}
	if len(names) == 0 {
		return ""
	}
	slices.Sort(names)
	return "Saving " + sentenceList(slices.Compact(names), 3)
}

// runsSave notes that this window prepares or writes f.
func (s *State) runsSave(f *openFile) {
	if s.savesRun == nil {
		s.savesRun = map[*fileDoc]string{}
	}
	s.savesRun[f.fileDoc] = baseName(f.path)
}

// saveKind is who asks for a save.
type saveKind int

// The lower kind wins when a save already waits.
const (
	saveAsked  saveKind = iota // the user, or what they agreed to
	saveLeft                   // auto-save as the file or Penne is left: quiet about a refused read-only file
	saveTyping                 // auto-save after a delay: quiet too, and the text stays untidied
)

// keeperOf is a window that still has d open, this one first, and its file
// for it (nil: every tab of it is gone).
func (s *State) keeperOf(d *fileDoc, fx flatte.Effects[State]) (hubWindow, *openFile) {
	if f := s.fileOf(d); f != nil {
		return hubWindow{s: s, fx: fx}, f
	}
	for _, w := range s.shared().holders(d, s) {
		return w, w.s.fileOf(d)
	}
	return hubWindow{s: s, fx: fx}, nil
}

// save writes the current file.
func (s *State) save(fx flatte.Effects[State]) { s.saveFile(s.currentFile().openFile, fx) }

// saveFile writes f off the loop. The saved version is the one at the time
// of the save, so edits made meanwhile stay unsaved.
func (s *State) saveFile(f *openFile, fx flatte.Effects[State]) { s.saveFileAs(f, saveAsked, fx) }

// saveFileAs is saveFile for kind.
func (s *State) saveFileAs(f *openFile, kind saveKind, fx flatte.Effects[State]) {
	if f.ready() && f.saving { // after the write under way (continueSaves)
		if f.saveNext.again {
			kind = min(kind, f.saveNext.kind)
		}
		f.saveNext = saveNext{again: true, kind: kind}
		return
	}
	if !f.ready() || f.formatting || f.roAsking { // that save takes the text as it is by then
		return
	}
	if s.askReadOnly(f, kind, fx) { // the save waits for the answer
		return
	}
	if kind != saveTyping && (s.formatsOnSave(f) || s.fixesOnSave(f)) {
		s.formatThenSave(f, fx) // writeFile follows
		return
	}
	s.writeFile(f, kind, fx)
}

// writeFile is the save itself, after any formatting.
func (s *State) writeFile(f *openFile, kind saveKind, fx flatte.Effects[State]) {
	if !f.ready() || f.saving {
		return
	}
	pathOp := s.pathOpFor(f)
	if pathOp.moving.Load() {
		s.notice = "File operation in progress"
		f.saveErr = errPathMoved
		s.savesEnded(fx)
		return
	}
	generation := pathOp.generation.Load()
	s.tidyForSave(f, kind, fx)
	f.saving, f.saveErr = true, nil
	s.runsSave(f)
	f.doc.Checkpoint()
	path, version, root, disk := f.path, f.doc.Version(), s.root, s.diskPath(f.path)
	text, newFinal, was, target := f.doc.Text(), f.newFinal, f.ver, f.target
	savePath, store := s.penneWrites(s.deps.savePath), s.localStore()
	if s.waitedFor(path) {
		savePath = s.penneWrites(workspace.SaveInPlace) // its caller may look for the same file
	}
	flatte.Go(fx, "file.save",
		func(context.Context) (workspace.Saved, error) {
			content := fileContent(text, newFinal)
			saved, err := withFileSystemLock(func() (workspace.Saved, error) {
				if pathOp.moving.Load() || pathOp.generation.Load() != generation {
					return workspace.Saved{}, errPathMoved
				}
				return savePath(onDisk(root, path), content, was, target)
			})
			if err == nil && store != nil {
				_, _ = store.Record(path, []byte(content), keptSaved)
			}
			return saved, err
		},
		func(s *State, saved workspace.Saved, err error) {
			delete(s.savesRun, f.fileDoc)
			f.saving, f.saveErr = false, err
			if w, g := s.keeperOf(f.fileDoc, fx); g != nil {
				at := path // renamed since, unless it is there still
				if w.s.diskPath(g.path) == disk {
					at = g.path
				}
				w.s.saveLanded(g, at, version, saved, err, w.fx)
			}
			s.savesEnded(fx)
		})
}

// saveLanded is the end of a write of f, at path, in a window that has it.
func (s *State) saveLanded(f *openFile, path string, version uint64, saved workspace.Saved, err error, fx flatte.Effects[State]) {
	switch {
	case err == nil:
		s.fileSaved(f, path, version, saved, fx)
		s.loadGitStatus(fx, onDisk(s.root, path)) // its color in the tree, now rather than at the next look
	case errors.Is(err, workspace.ErrChangedOnDisk), errors.Is(err, workspace.ErrMoved):
		f.disk = &diskChange{ver: saved.Version, blocked: true, moved: errors.Is(err, workspace.ErrMoved)}
		if f.closeAfterSave != 0 && s.tabIndex(f.path) >= 0 {
			s.open(f.path, fx) // where it is asked
		}
	}
}

// fileSaved is what follows f's text at version landing on disk at path.
func (s *State) fileSaved(f *openFile, path string, version uint64, saved workspace.Saved, fx flatte.Effects[State]) {
	f.doc.MarkSaved(version)
	f.ver, f.disk = saved.Version, nil
	s.shared().wrote(s.diskPath(f.path), lsp.FileChanged)
	s.languageSaved(f)
	s.problemsSaved(f, fx)
	s.reblameFile(f, fx)                          // its blame is asked again, now that git can name its lines
	s.settingsFileSaved(onDisk(s.root, path), fx) // the settings file applies at once
	s.languageFileSaved(onDisk(s.root, path), fx) // and a language's
	if f.path == path {                           // else renamed since, its target too
		f.target = saved.Target
	}
}

// saveNext is a save asked for while the file was written, by a save or a
// change across files: it follows, unless that failed.
type saveNext struct {
	again bool
	kind  saveKind
}

// savesEnded goes on, in every window, with what waited for a save that
// ended, well or not: another save of the file, a closing tab, a quit or
// close, a switch, a checkout.
func (s *State) savesEnded(fx flatte.Effects[State]) {
	s.continueSaves(fx)
	for _, w := range s.shared().each() {
		if w.s != s {
			w.s.continueSaves(w.fx)
		}
	}
}

// continueSaves is savesEnded in this window.
func (s *State) continueSaves(fx flatte.Effects[State]) {
	for _, f := range s.files {
		if next := f.saveNext; next.again && !f.saving {
			f.saveNext = saveNext{}
			if f.saveErr == nil && f.disk == nil && f.doc.Dirty() {
				s.saveFileAs(f, next.kind, fx)
			}
		}
	}
	s.closeSavedTabs(fx)
	s.continueCommit()
	s.continueAfterSave(fx)
	s.continueBranchAfterSave(fx)
}
