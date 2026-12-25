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
// would stop, then about unsaved changes (leaveUnsaved). What is being
// saved or written lands first (saveWait, continueAfterSave).
func (s *State) requestLeave(before string, fx flatte.Effects[State]) {
	if s.leaveWaits(before, fx) {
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

// leaveWait is saveWait and, as leaving would cut it short, a git write or a
// change in Files under way, whose imports are written after it ("":
// nothing, or the user does not wait any more).
func (s *State) leaveWait() string {
	switch {
	case s.leaveNow:
		return ""
	case s.commit.busy != "":
		return strings.TrimSuffix(s.commit.busy, "…")
	case s.branchWriteActive && s.branches.busy != nil:
		return strings.TrimSuffix(*s.branches.busy, "…")
	case s.fileOp != nil && s.fileOp.running:
		return "Changing files"
	}
	return s.saveWait()
}

// askLeaveNow asks whether to leave without waiting for what is under way:
// a disk or a server that does not answer must not keep Penne open.
func (s *State) askLeaveNow(what, before string, fx flatte.Effects[State]) {
	if s.confirmingQuit {
		return
	}
	s.confirmingQuit = true
	button := "Quit Anyway"
	if before == "closing" {
		button = "Close Anyway"
	}
	s.alert(fx, "quit.now", flatte.AlertDialog{
		Title:   "Still " + strings.ToLower(what[:1]) + what[1:] + ". " + strings.TrimSuffix(button, " Anyway") + " without waiting?",
		Message: "It may be cut short.",
		Buttons: []string{"Wait", button},
	}, func(s *State, choice int, err error) {
		s.confirmingQuit = false
		switch {
		case s.leaveAfterChange == "": // it ended meanwhile, and was gone on with
		case err != nil && !s.lossTold: // no dialogs on this host
			s.lossTold = true
			s.notice = "Still " + strings.ToLower(what[:1]) + what[1:] + ". Leave again to not wait."
		case err != nil || choice == 1:
			s.leaveAfterChange, s.quitAfterSave, s.leaveNow = "", false, true
			s.requestLeave(before, fx)
		default:
			s.continueAfterSave(fx)
		}
	})
}

// writeEnded goes on with a quit or close that waited for a git write or a
// change in Files; one that failed keeps Penne open, for the user to see why.
func (s *State) writeEnded(err error, fx flatte.Effects[State]) {
	if err != nil && s.leaveAfterChange != "" {
		s.leaveAfterChange, s.quitAfterSave = "", false
		s.stay()
		s.notice = "Stayed open: " + err.Error()
		return
	}
	s.continueAfterSave(fx)
}

// leaveWaits reports whether leaving has to wait for a save, a change across
// files or git; it is asked for again after it (continueAfterSave).
func (s *State) leaveWaits(before string, fx flatte.Effects[State]) bool {
	what := s.leaveWait()
	if what == "" {
		return false
	}
	if s.leaveAfterChange != "" { // asked again: it takes long, or never ends
		s.askLeaveNow(what, before, fx)
		return true
	}
	s.leaveAfterChange = before
	s.notice = what + " before " + before
	return true
}

// leaveUnsaved goes on with requestLeave: at once when nothing is unsaved,
// otherwise once the user chose to save or discard. Unsaved edits that are
// kept come back next time, and so do comments no agent was given: when
// they cannot be kept, that is asked about too.
func (s *State) leaveUnsaved(before string, fx flatte.Effects[State]) {
	dirty, comments, why := s.leftBehind()
	if len(dirty)+comments == 0 { // unsaved edits come back next launch
		s.leave(before, fx)
		return
	}
	if s.confirmingQuit {
		return
	}
	if len(dirty) == 0 {
		button := "Quit Anyway"
		if before == "closing" {
			button = "Close Anyway"
		}
		s.confirmLosing(comments, why, before, button, func(s *State) { s.leaveUnsaved(before, fx) }, func(s *State) { s.leave(before, fx) }, (*State).stay, fx)
		return
	}
	s.confirmingQuit = true
	s.alert(fx, "quit.confirm", flatte.AlertDialog{
		Title:   unsavedTitle(dirty, before),
		Message: unsavedMessage(comments, why),
		Buttons: []string{"Save All", "Don't Save", "Cancel"},
	}, func(s *State, button int, err error) {
		s.confirmingQuit = false
		switch {
		case err != nil:
			// No dialogs on this host: never discard silently.
			s.notice = "Unsaved changes — save them (" + s.chord(mSave) + ") before " + before + "."
			s.stay()
		case button == quitSaveAll:
			s.quitAfterSave, s.leaveAfterChange = true, before
			for _, f := range s.unsavedHere() {
				s.saveFile(f, fx)
			}
			s.continueAfterSave(fx)
		case button == quitDiscard:
			s.leave(before, fx)
		default:
			s.stay()
		}
	})
}

// leftBehind is what leaving this workspace now would lose: files with
// unsaved edits and comments no agent was given, with why they cannot be
// kept. Nothing when the state could be kept: all of it comes back.
func (s *State) leftBehind() (dirty []*openFile, comments int, why error) {
	if why = s.tryKeepState(); why == nil {
		return nil, 0, nil
	}
	return s.unsavedHere(), s.unsentComments(), why
}

// unsavedMessage is the warning of a question about unsaved files, with
// comments that go too.
func unsavedMessage(comments int, why error) string {
	message := "Your changes will be lost if you don't save them."
	if comments > 0 {
		message += fmt.Sprintf(" %s cannot be kept either way: %s.", commentsNamed(comments), why)
	}
	return message
}

// confirmLosing asks before leaving loses n comments not sent, as the state
// they are in could not be written: retry tries that again, leave goes on
// (button), stay gives it up.
func (s *State) confirmLosing(n int, why error, before, button string, retry, leave, stay func(*State), fx flatte.Effects[State]) {
	lost := commentsNamed(n)
	if s.lossTold { // it was said, on a host with no dialogs
		leave(s)
		return
	}
	s.confirmingQuit = true
	s.alert(fx, "quit.comments", flatte.AlertDialog{
		Title:   "Lose " + lost + " by " + before + "?",
		Message: "Penne could not keep what you wrote and have not sent: " + why.Error() + ".",
		Buttons: []string{"Try Again", button, "Cancel"},
	}, func(s *State, choice int, err error) {
		s.confirmingQuit = false
		switch {
		case err != nil:
			s.lossTold = true
			s.notice = lost + " could not be kept: " + why.Error() + ". Leave again to lose " + pluralWord(n, "it", "them") + "."
			stay(s)
		case choice == 0:
			retry(s)
		case choice == 1:
			leave(s)
		default:
			stay(s)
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
// a shell, the shell goes on to the next window or closes this one. A save
// begun while a question was up (an auto-save) lands first.
func (s *State) leave(before string, fx flatte.Effects[State]) {
	if s.leaveWaits(before, fx) {
		return
	}
	if s.shell != nil {
		s.shell.left(s)
		return
	}
	s.endOpinions()
	fx.Quit()
}

// stay is a quit or close given up (Cancel, a failed save): a shell stops
// asking the other windows.
func (s *State) stay() {
	s.leaveNow = false
	if s.shell != nil {
		s.shell.stayed()
	}
}

func unsavedTitle(dirty []*openFile, before string) string {
	if len(dirty) == 1 {
		return fmt.Sprintf("Save changes to %s before %s?", baseName(dirty[0].path), before)
	}
	names := fileNames(dirty)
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

// failedSave is an open file whose save failed, its changes still here (nil:
// none).
func (s *State) failedSave() *openFile {
	for _, f := range s.dirtyFiles() {
		if f.saveErr != nil {
			return f
		}
	}
	return nil
}

// continueAfterSave goes on with a quit, close or switch once the saves and
// the change across files it waits for have ended. A failed save gives it up
// and shows that file with its error; what was typed since is asked about.
func (s *State) continueAfterSave(fx flatte.Effects[State]) {
	before, t := s.leaveAfterChange, s.switchAfterSave
	if before == "" && t == nil || before != "" && s.leaveWait() != "" || before == "" && s.saveWait() != "" {
		return
	}
	saved := s.quitAfterSave // asked already: "Save All"
	s.leaveAfterChange, s.quitAfterSave, s.switchAfterSave = "", false, nil
	if f := s.failedSave(); f != nil {
		what := "Not " + before
		if before == "" {
			what = "Not opening the folder"
		} else {
			s.stay()
		}
		s.setCurrentFile(f)
		s.notice = what + ": " + baseName(f.path) + " could not be saved."
		return
	}
	switch left := len(s.unsavedHere()) > 0; {
	case before != "" && saved && !left:
		s.leave(before, fx)
	case before != "":
		s.requestLeave(before, fx)
	case t.awaiting || left:
		t.awaiting = false
		s.requestSwitchTo(*t, fx)
	default:
		s.keepState() // the workspace left comes back as it is now
		s.switchTo(*t, fx)
	}
}
