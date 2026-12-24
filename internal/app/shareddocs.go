package app

import (
	"path/filepath"
	"slices"
)

// A file open in several windows is one document (fileDoc): one text, one
// undo history, one save state, one highlighting, what its language server
// said. Each window has its own openFile for it (its name there, whose
// file it is) and its own views (State.viewBase). The document lives while
// any window has it in State.files: there is no count to keep, a window
// letting go of it is the only release.

// diskPath is the absolute path on disk of a file this window names path
// ("" for a page or nothing).
func (s *State) diskPath(path string) string {
	if path == "" || isPage(path) {
		return ""
	}
	return filepath.Clean(onDisk(s.rootAbs(), path))
}

// docAt is the document another window than except has loaded for the
// file at abs (nil: none has).
func (h *hub) docAt(abs string, except *State) *fileDoc {
	if abs == "" {
		return nil
	}
	for _, w := range h.each() {
		if w.s == except {
			continue
		}
		for _, f := range w.s.files {
			if f.ready() && w.s.diskPath(f.path) == abs {
				return f.fileDoc
			}
		}
	}
	return nil
}

// holders are the windows other than except that have d open.
func (h *hub) holders(d *fileDoc, except *State) []hubWindow {
	var out []hubWindow
	for _, w := range h.each() {
		if w.s != except && w.s.holds(d) {
			out = append(out, w)
		}
	}
	return out
}

// holds reports whether d is one of this window's open files.
func (s *State) holds(d *fileDoc) bool {
	for _, f := range s.files {
		if f.fileDoc == d {
			return true
		}
	}
	return false
}

// openElsewhere reports whether another window has f's document open.
func (s *State) openElsewhere(f *openFile) bool {
	return f != nil && f.fileDoc != nil && len(s.shared().holders(f.fileDoc, s)) > 0
}

// adoptShared makes f, just read, the document another window has open
// for the same file, if one has: what was read gives way to it (its text
// may have edits not saved yet). It reports whether f adopted one.
func (s *State) adoptShared(f *openFile) bool {
	d := s.shared().docAt(s.diskPath(f.path), s)
	if d == nil || d == f.fileDoc {
		return false
	}
	f.fileDoc = d
	return true
}

// releaseViews takes this window's views off d: the window no longer shows
// it, another still may.
func (s *State) releaseViews(d *fileDoc) {
	if d == nil || !d.doc.Valid() {
		return
	}
	for id := s.viewBase + 1; id < s.viewBase+viewSpan; id++ {
		d.doc.DropView(id)
	}
}

// docStamp changes whenever an open file's text does, in this window or
// another: the follow-ups of an edit made elsewhere are due when it is not
// the one the window last handled (docsSeen).
func (s *State) docStamp() uint64 {
	var sum uint64
	for _, f := range s.files {
		if f.ready() {
			sum += f.doc.Version()
		}
	}
	return sum + uint64(len(s.files))
}

// noteDocs records the documents as this window has followed them.
func (s *State) noteDocs() { s.docsSeen = s.docStamp() }

// followShared runs the follow-ups of an event in every window whose
// documents changed in another (Handle with no event: highlighting, the
// language server, structure and scroll catch up with the edit).
func (h *hub) followShared() {
	for _, w := range h.each() {
		if w.s.docStamp() != w.s.docsSeen {
			Handle(w.s, nil, w.fx)
		}
	}
}

// leaveShared lets go of a closing window's documents: its views come off
// the ones other windows keep, and work this window had running on them
// (highlighting) starts again in one that keeps them, as its results would
// have landed here. A save has landed by now: leaving waits for it (saveWait).
func (s *State) leaveShared() {
	h := s.shared()
	for _, f := range s.files {
		holders := h.holders(f.fileDoc, s)
		if len(holders) == 0 {
			continue
		}
		s.releaseViews(f.fileDoc)
		if f.coloring {
			f.coloring = false
			w := holders[0]
			if g := w.s.fileOf(f.fileDoc); g != nil {
				w.s.colorize(g, w.fx)
			}
		}
		f.tokens.pending = false // a request out from here: the window keeping it asks again
	}
}

// fileOf is this window's openFile for d (nil: it does not have it open).
func (s *State) fileOf(d *fileDoc) *openFile {
	for _, f := range s.files {
		if f.fileDoc == d {
			return f
		}
	}
	return nil
}

// unsavedHere are the files with unsaved changes leaving this window
// (closing it, quitting, switching its folder) would lose: not those
// another window keeps open, nor, in a quit, those a window has asked
// about already. A document open in two windows is asked about once.
func (s *State) unsavedHere() []*openFile {
	dirty := s.dirtyFiles()
	if s.shell == nil {
		return dirty
	}
	return slices.DeleteFunc(dirty, func(f *openFile) bool {
		for _, w := range s.shared().holders(f.fileDoc, s) {
			if !s.shell.quitting || s.shell.asked(w.s) {
				return true
			}
		}
		return false
	})
}

// asked reports whether window s has had its say in the quit underway.
func (sh *Shell) asked(s *State) bool {
	w := sh.windowOf(s)
	return sh.quitting && w != nil && sh.done[w.id]
}
