package app

import (
	"errors"

	"github.com/lunguini/flatte"
)

// errReadOnly is why a read-only file was not saved: its question was
// cancelled, or the host shows no dialogs.
var errReadOnly = errors.New("the file is read-only")

// readOnly reports a file without a write bit on disk, as vendored and
// generated files are: the status bar says so, and its first save asks.
func (f *openFile) readOnly() bool { return f.ready() && f.ver.ReadOnly() }

// modeLabel is what the status bar says of f's mode, beside its language.
func (f *openFile) modeLabel() string {
	if f.readOnly() {
		return "   Read-only"
	}
	return ""
}

// askReadOnly asks before a read-only file is written, by hand, by Save
// All or by the app itself, once per file: Save writes it from then on;
// Cancel leaves the disk alone, and what waited for the save (a quit, a
// checkout, a closing tab) stops on f.saveErr. An auto-save of a file
// whose question was cancelled stays quiet until it is saved by hand. It
// reports whether the save waits for the answer.
func (s *State) askReadOnly(f *openFile, typing bool, fx flatte.Effects[State]) bool {
	if !f.readOnly() || f.roSaved || s.shared().readOnlyOK[s.diskPath(f.path)] {
		return false
	}
	if typing && f.roRefused {
		return true
	}
	flatte.Alert(fx, "file.readOnly", flatte.AlertDialog{Title: baseName(f.path) + " is read-only. Save anyway?", Buttons: []string{"Save", "Cancel"}},
		func(s *State, button int, err error) {
			if s.files[f.path] != f || !f.ready() {
				return
			}
			if err != nil || button != 0 {
				f.roRefused = true
				f.saveErr = errReadOnly
				s.continueSaves(fx)
				return
			}
			f.roSaved = true
			s.shared().allowReadOnly(s.diskPath(f.path))
			s.saveFileAs(f, typing, fx)
		})
	return true
}

// allowReadOnly records that the user said to write the read-only file at
// disk: no save of it, nor a change across files, asks again.
func (h *hub) allowReadOnly(disk string) {
	if h.readOnlyOK == nil {
		h.readOnlyOK = map[string]bool{}
	}
	h.readOnlyOK[disk] = true
}

// readOnlyAllowed is the files of steps, by absolute path, that may be
// written though they are read-only.
func (s *State) readOnlyAllowed(steps []changeStep) map[string]bool {
	out := map[string]bool{}
	for _, st := range steps {
		if s.shared().readOnlyOK[st.path] || st.file != nil && st.file.roSaved {
			out[st.path] = true
		}
	}
	return out
}
