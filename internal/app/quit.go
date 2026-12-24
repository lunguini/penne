package app

import (
	"fmt"
	"sort"
	"strings"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/restore"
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
// kept come back next time, and so do comments no agent was given: when
// they cannot be kept, that is asked about too.
func (s *State) leaveUnsaved(before string, fx flatte.Effects[State]) {
	dirty := s.unsavedHere()
	why := s.tryKeepState()
	comments := 0
	if why != nil {
		comments = s.unsentComments()
	}
	if why == nil || len(dirty)+comments == 0 { // unsaved edits come back next launch
		s.leave(fx)
		return
	}
	if s.confirmingQuit {
		return
	}
	if len(dirty) == 0 {
		s.confirmLosing(comments, why, before, fx)
		return
	}
	s.confirmingQuit = true
	message := "Your changes will be lost if you don't save them."
	if comments > 0 {
		message += fmt.Sprintf(" %s cannot be kept either way: %s.", commentsNamed(comments), why)
	}
	flatte.Alert(fx, "quit.confirm", flatte.AlertDialog{
		Title:   unsavedTitle(dirty, before),
		Message: message,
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

// confirmLosing asks before leaving loses n comments not sent, as the state
// they are in could not be written.
func (s *State) confirmLosing(n int, why error, before string, fx flatte.Effects[State]) {
	lost := commentsNamed(n)
	if s.lossTold { // it was said, on a host with no dialogs
		s.leave(fx)
		return
	}
	s.confirmingQuit = true
	button := "Quit Anyway"
	if before == "closing" {
		button = "Close Anyway"
	}
	flatte.Alert(fx, "quit.comments", flatte.AlertDialog{
		Title:   "Lose " + lost + " by " + before + "?",
		Message: "Penne could not keep what you wrote and have not sent: " + why.Error() + ".",
		Buttons: []string{"Try Again", button, "Cancel"},
	}, func(s *State, choice int, err error) {
		s.confirmingQuit = false
		switch {
		case err != nil:
			s.lossTold = true
			s.notice = lost + " could not be kept: " + why.Error() + ". Leave again to lose " + pluralWord(n, "it", "them") + "."
			s.stay()
		case choice == 0:
			s.leaveUnsaved(before, fx)
		case choice == 1:
			s.leave(fx)
		default:
			s.stay()
		}
	})
}

// unsentComments is how many comments, drafts and what is being typed
// among them, no agent was given.
func (s *State) unsentComments() int {
	sessions := s.agents.sessions.Keep(s.rootAbs())
	return restore.CountUnsent(s.keptComments(sessions), s.keptMessages(sessions))
}

func commentsNamed(n int) string { return fmt.Sprintf("%d comment%s", n, plural(n)) }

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
