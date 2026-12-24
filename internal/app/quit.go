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

// requestQuit answers a quit gesture: in a window of several (shell.go)
// every window is asked in turn; alone, it quits at once when nothing is
// unsaved, otherwise asks whether to save first.
func (s *State) requestQuit(fx flatte.Effects[State]) {
	if s.shell != nil {
		s.shell.quit()
		return
	}
	s.requestLeave("quitting", fx)
}

// requestLeave ends this window's workspace ("quitting", or "closing" its
// window): it asks first when a plain shell is running a command, which
// would stop, then about unsaved changes (leaveUnsaved). A change across
// files being written, any window's, lands first (continueAfterSave).
func (s *State) requestLeave(before string, fx flatte.Effects[State]) {
	if name := s.shared().changing(); name != "" {
		s.leaveAfterChange = before
		s.notice = "Writing " + name + " before " + before
		return
	}
	busy := s.busyPlainTerminals()
	if len(busy) == 0 {
		s.leaveUnsaved(before, fx)
		return
	}
	what, button := before, "Quit"
	if before == "closing" {
		what, button = "closing this window", "Close"
	}
	s.confirmStopBusy(len(busy), what, button, func(s *State) { s.leaveUnsaved(before, fx) }, (*State).stay, fx)
}

// leaveUnsaved goes on with requestLeave: at once when nothing is unsaved,
// otherwise once the user chose to save or discard. Unsaved edits that are
// kept come back next time.
func (s *State) leaveUnsaved(before string, fx flatte.Effects[State]) {
	dirty := s.unsavedHere()
	if kept := s.keepState(); len(dirty) == 0 || kept { // unsaved edits come back next launch
		s.leave(fx)
		return
	}
	if s.confirmingQuit {
		return
	}
	s.confirmingQuit = true
	flatte.Alert(fx, "quit.confirm", flatte.AlertDialog{
		Title:   unsavedTitle(dirty, before),
		Message: "Your changes will be lost if you don't save them.",
		Buttons: []string{"Save All", "Don't Save", "Cancel"},
	}, func(s *State, button int, err error) {
		s.confirmingQuit = false
		switch {
		case err != nil:
			// No dialogs on this host: never discard silently.
			s.notice = "Unsaved changes — save them (" + s.chord(mSave) + ") before " + before + "."
			s.stay()
		case button == quitSaveAll:
			s.quitAfterSave = true
			for _, f := range s.unsavedHere() {
				s.saveFile(f, fx)
			}
			s.continueAfterSave(fx)
		case button == quitDiscard:
			s.leave(fx)
		default:
			s.stay()
		}
	})
}

// leave ends the window's part in a quit or close: alone, Penne quits; in
// a shell, the shell goes on to the next window or closes this one.
func (s *State) leave(fx flatte.Effects[State]) {
	if s.shell != nil {
		s.shell.left(s)
		return
	}
	fx.Quit()
}

// stay is a quit or close given up (Cancel, a failed save): a shell stops
// asking the other windows.
func (s *State) stay() {
	if s.shell != nil {
		s.shell.stayed()
	}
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

// savingFiles reports whether a save, or a change across files in any
// window, is underway.
func (s *State) savingFiles() bool {
	if s.shared().changing() != "" {
		return true
	}
	for _, f := range s.files {
		if f.saving {
			return true
		}
	}
	return false
}

// continueAfterSave finishes a "Save All" quit or folder switch once every
// save has landed. A failed save cancels it and shows that file with its
// error. A quit or close that waited for a change across files is asked
// again.
func (s *State) continueAfterSave(fx flatte.Effects[State]) {
	if before := s.leaveAfterChange; before != "" && s.shared().changing() == "" {
		s.leaveAfterChange, s.switchAfterSave = "", nil
		s.requestLeave(before, fx)
		return
	}
	if !s.quitAfterSave && s.switchAfterSave == nil {
		return
	}
	if t := s.switchAfterSave; !s.quitAfterSave && t.awaiting {
		if !s.savingFiles() {
			s.switchAfterSave = nil
			t.awaiting = false
			s.requestSwitchTo(*t, fx)
		}
		return
	}
	for _, f := range s.files {
		if f.saveErr != nil {
			what := "Not quitting: "
			if !s.quitAfterSave {
				what = "Not opening the folder: "
			}
			if s.quitAfterSave {
				s.stay()
			}
			s.quitAfterSave, s.switchAfterSave = false, nil
			s.setCurrentFile(f)
			s.notice = what + baseName(f.path) + " could not be saved."
			return
		}
	}
	if s.savingFiles() || len(s.unsavedHere()) > 0 {
		return
	}
	if s.quitAfterSave {
		s.quitAfterSave = false
		s.leave(fx)
		return
	}
	t := s.switchAfterSave
	s.switchAfterSave = nil
	s.keepState() // the workspace left comes back as it is now
	s.switchTo(*t, fx)
}
