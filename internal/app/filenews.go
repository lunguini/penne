package app

import (
	"cmp"

	"github.com/lunguini/penne/internal/lsp"
)

// Three things happen to the user's files, and each has one place that
// tells all that must know:
//
//   - Penne wrote one: landed (a change on disk) and fileSaved (an open
//     file's save), both through hub.wrote;
//   - the user renamed one in Files: moved (filemoves.go);
//   - one changed outside Penne: checkDisk, for an open file, whose lines
//     followText moves, and applyTreeWatch for the rest.

// wrote notes that Penne did kind to the file at disk. An edit computed for
// a text it had before is not made in it (editBase.writes), and the language
// servers hear of it now, not at the tree watch's next look: an answer asked
// for from here on is about the new text (lsp.Service.whenSynced).
func (h *hub) wrote(disk string, kind lsp.FileChangeKind) {
	if h.wroteAt == nil {
		h.wroteAt = map[string]uint64{}
	}
	h.writes++
	h.wroteAt[disk] = h.writes
	told := map[*languageService]bool{}
	for _, w := range h.each() {
		for key, svc := range w.s.servers.services {
			if !told[svc] && pathWithin(key.root, disk) && !h.servedOn(disk, key) {
				told[svc] = true
				svc.service.FilesChanged([]lsp.FileChange{{Path: disk, Kind: kind}})
			}
		}
	}
}

// did tells the language servers of what the user did to a file or folder in
// Files, those that asked to hear of it.
func (h *hub) did(op lsp.FileOperation) {
	at := cmp.Or(op.To, op.From)
	told := map[*languageService]bool{}
	for _, w := range h.each() {
		for key, svc := range w.s.servers.services {
			if !told[svc] && pathWithin(key.root, at) {
				told[svc] = true
				svc.service.FilesDone(op)
			}
		}
	}
}

// servedOn reports whether some window has the file at disk open on key's
// service, which then knows its text from the editor.
func (h *hub) servedOn(disk string, key serviceKey) bool {
	for _, w := range h.each() {
		for path, doc := range w.s.servers.docs {
			if doc.key == key && w.s.diskPath(path) == disk {
				return true
			}
		}
	}
	return false
}

// landed tells of a file Penne changed on disk: what is tied to its lines
// follows in the windows that do not have it open (an open one's follows its
// document).
func (s *State) landed(d *diskWritten) {
	s.shared().wrote(d.disk, lsp.FileChanged)
	if len(d.hunks) > 0 {
		s.followClosed(d.disk, d.hunks, d.text.Lines())
	}
}
