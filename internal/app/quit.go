package app

import (
	"fmt"
	"sort"
	"strings"

	"github.com/lunguini/flatte"
)

// Quit-confirmation buttons, in the order the alert shows them (the first
// is the default; Esc chooses "Cancel").
const (
	quitSaveAll = iota
	quitDiscard
	quitCancel
)

// requestQuit answers a quit gesture: quit at once when nothing is unsaved,
// otherwise ask whether to save first.
func (s *State) requestQuit(fx flatte.Effects[State]) {
	dirty := s.dirtyFiles()
	if kept := s.keepState(); len(dirty) == 0 || kept { // unsaved edits come back next launch
		fx.Quit()
		return
	}
	if s.confirmingQuit {
		return
	}
	s.confirmingQuit = true
	flatte.Alert(fx, "quit.confirm", flatte.AlertDialog{
		Title:   unsavedTitle(dirty, "quitting"),
		Message: "Your changes will be lost if you don't save them.",
		Buttons: []string{"Save All", "Don't Save", "Cancel"},
	}, func(s *State, button int, err error) {
		s.confirmingQuit = false
		switch {
		case err != nil:
			// No dialogs on this host: never discard silently.
			s.notice = "Unsaved changes — save them (" + s.chord(mSave) + ") before quitting."
		case button == quitSaveAll:
			s.quitAfterSave = true
			for _, f := range s.dirtyFiles() {
				s.saveFile(f, fx)
			}
			s.continueAfterSave(fx)
		case button == quitDiscard:
			fx.Quit()
		}
	})
}

func unsavedTitle(dirty []*openFile, before string) string {
	if len(dirty) == 1 {
		return fmt.Sprintf("Save changes to %s before %s?", baseName(dirty[0].path), before)
	}
	names := make([]string, 0, len(dirty))
	for _, f := range dirty {
		names = append(names, baseName(f.path))
	}
	if len(names) > 4 {
		names = append(names[:3], fmt.Sprintf("and %d more", len(names)-3))
	}
	return fmt.Sprintf("Save changes to %d files before %s? (%s)", len(dirty), before, strings.Join(names, ", "))
}

// dirtyFiles lists open files with unsaved changes, by path.
func (s *State) dirtyFiles() []*openFile {
	var out []*openFile
	for _, f := range s.files {
		if f.ready() && f.doc.Dirty() {
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out
}

// savingFiles reports whether a save is underway.
func (s *State) savingFiles() bool {
	for _, f := range s.files {
		if f.saving {
			return true
		}
	}
	return false
}

// continueAfterSave finishes a "Save All" quit or folder switch once every
// save has landed. A failed save cancels it and shows that file with its
// error.
func (s *State) continueAfterSave(fx flatte.Effects[State]) {
	if !s.quitAfterSave && s.switchAfterSave == nil {
		return
	}
	if t := s.switchAfterSave; !s.quitAfterSave && t.awaiting {
		if !s.savingFiles() {
			s.switchAfterSave = nil
			s.requestSwitch(t.root, t.open, fx)
		}
		return
	}
	for _, f := range s.files {
		if f.saveErr != nil {
			what := "Not quitting: "
			if !s.quitAfterSave {
				what = "Not opening the folder: "
			}
			s.quitAfterSave, s.switchAfterSave = false, nil
			s.setCurrentFile(f)
			s.notice = what + baseName(f.path) + " could not be saved."
			return
		}
	}
	if s.savingFiles() || len(s.dirtyFiles()) > 0 {
		return
	}
	if s.quitAfterSave {
		fx.Quit()
		return
	}
	t := s.switchAfterSave
	s.switchAfterSave = nil
	s.keepState() // the saved files' tabs come back in the new workspace
	s.switchWorkspace(t.root, t.open, fx)
}
