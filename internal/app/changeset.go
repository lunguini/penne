package app

import (
	"cmp"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"weak"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/localhist"
	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/workspace"
)

// A change across files (a rename, an extraction to another file, any
// server's edit that touches more than the file in front) is one step: it
// lands in every file or in none, and Undo in any of its files takes it
// back in all of them. Files no tab has, and open files without unsaved
// edits, are written together (runSteps); a file with unsaved edits
// changes in its editor alone, and the status says so.
//
// Each one made is kept as a changeSet for every window (hub.changes).
// Undo and Redo reach it through a file's own history: the set's step is
// the document's last (or next) one. A file opened since gets that step as
// it loads (joinChanges).

// changeSet is a change across files as it was made.
type changeSet struct {
	name    string // "Rename Total → Sum"
	files   []*changedFile
	move    *movedPath // a file or folder it moved too (movefiles.go)
	journal string     // where it was found cut short ("": it was not)
}

// changedFile is one file of a changeSet: its text on both sides.
type changedFile struct {
	disk          string // its absolute path
	before, after buffer.Text
	newFinal      bool // openFile.newFinal
	// The document that has the step in its history (nil: no window had the
	// file open), and its versions on both sides. It is not kept for this:
	// once its last window closes it, joinChanges finds the file by its text.
	doc                 weak.Pointer[fileDoc]
	beforeVer, afterVer uint64
	undone              bool
}

// keptChanges is how many changes across files Undo can take back whole,
// and undoLimit the most text they, and the journal of one, hold (its
// default: deps.undoLimit). A larger change asks first, and is made without
// (errAskFirst).
const (
	keptChanges = 10
	undoLimit   = 64 << 20
)

// size is the bytes of text kept to take c back, and to make it again.
func (c *changeSet) size() (n int) {
	for _, f := range c.files {
		n += f.before.Len() + f.after.Len()
	}
	return n
}

// in reports d the document that has the step.
func (c *changedFile) in(d *fileDoc) bool { return c.doc == weak.Make(d) }

// now is the file's text as the set left it, and other the one Undo (or
// Redo, once undone) goes to.
func (c *changedFile) now() buffer.Text {
	if c.undone {
		return c.before
	}
	return c.after
}

func (c *changedFile) other() buffer.Text {
	if c.undone {
		return c.after
	}
	return c.before
}

// at is the version of the file's document as the set left it.
func (c *changedFile) at() uint64 {
	if c.undone {
		return c.beforeVer
	}
	return c.afterVer
}

// step moves the file to its other side, which its document has at version.
func (c *changedFile) step(version uint64) {
	c.undone = !c.undone
	if c.undone {
		c.beforeVer = version
	} else {
		c.afterVer = version
	}
}

// changeStep is one file's part in making a change across files.
type changeStep struct {
	name    string    // what the status calls it
	path    string    // its absolute path
	win     hubWindow // the window that has it open
	file    *openFile // as that window has it; nil: no window does
	version uint64    // its document's version now
	disk    *diskEdit // nil: only the editor's text changes (it has unsaved edits)
	edit    func(w hubWindow, f *openFile)
	written *diskWritten // what was written of it, once it is
	here    bool         // the user asked for it in this file (changeFile): a question need not say what changes it
}

// left reports a step not made though the others were: its file had changed
// (diskEdit.optional).
func (st changeStep) left() bool { return st.disk != nil && st.written == nil }

// windowFile is the open file at the absolute path disk: this window's, or
// another's.
func (s *State) windowFile(disk string, fx flatte.Effects[State]) (hubWindow, *openFile) {
	for _, w := range append([]hubWindow{{s: s, fx: fx}}, s.shared().each()...) {
		for _, f := range w.s.files {
			if f.path != "" && !isPage(f.path) && f.err == nil && w.s.diskPath(f.path) == disk {
				return w, f
			}
		}
	}
	return hubWindow{}, nil
}

// openedFile is an open file and the window that has it.
type openedFile struct {
	hubWindow
	file *openFile
}

// openByDisk is windowFile for every open file, by absolute path.
func (s *State) openByDisk(fx flatte.Effects[State]) map[string]openedFile {
	out := map[string]openedFile{}
	for _, w := range append([]hubWindow{{s: s, fx: fx}}, s.shared().each()...) {
		for _, f := range w.s.files {
			if f.path == "" || isPage(f.path) || f.err != nil {
				continue
			}
			if disk := w.s.diskPath(f.path); out[disk].file == nil {
				out[disk] = openedFile{w, f}
			}
		}
	}
	return out
}

// savedWith reports whether f's file is written with a change to f: it has
// no unsaved edits and nothing else is under way with it.
func (f *openFile) savedWith() bool {
	return !f.doc.Dirty() && !f.saving && !f.formatting && f.disk == nil && f.ver.Known() && !f.ver.Gone
}

// saveEdit is the disk side of a change to f: text, written over the
// version f was read from or saved as.
func (s *State) saveEdit(f *openFile, text buffer.Text) *diskEdit {
	op := s.pathOpFor(f)
	generation := op.generation.Load()
	return &diskEdit{disk: s.diskPath(f.path), expected: true, expectedVersion: f.ver, expectedTarget: f.target,
		check: func() error {
			if op.moving.Load() || op.generation.Load() != generation {
				return errPathMoved
			}
			return nil
		},
		change: func(buffer.Text) (buffer.Text, error) { return text, nil }}
}

// runSteps makes the steps of the change name: the disk edits together
// first (changeWrite.together), then the open files' text. Either all is made, or
// nothing and done hears why. One change is written at a time, in all the
// windows: another planned meanwhile was planned on texts that are going,
// so it is refused. Quitting, closing a window and leaving a workspace wait
// for it (hub.writing).
func (s *State) runSteps(name string, steps []changeStep, fx flatte.Effects[State], done func(*State, error)) {
	s.runStepsOf(name, steps, false, fx, done)
}

// runStepsOf is runSteps; large: the user agreed to a change too large to
// take back.
func (s *State) runStepsOf(name string, steps []changeStep, large bool, fx flatte.Effects[State], done func(*State, error)) {
	h := s.shared()
	if h.writing != "" {
		done(s, errors.New(h.writing+" is still being written; try again"))
		return
	}
	if edited := s.editedSince(steps); edited != "" { // while it was asked about
		done(s, errors.New(edited))
		return
	}
	var disk []diskEdit
	waited := s.waitedPaths()
	for _, st := range steps {
		if st.disk != nil {
			st.disk.inPlace = waited[st.disk.disk]
			disk = append(disk, *st.disk)
			if st.file != nil {
				st.file.saving = true // no save and no look at the disk meanwhile
			}
		}
	}
	if len(disk) == 0 {
		s.landSteps(name, steps, nil, fx)
		done(s, nil)
		return
	}
	writer, keep := s.penneChange()
	write := changeWrite{name: name, root: s.root, disk: writer, keep: keep, store: s.localStore(), limit: s.deps.undoLimit, large: large, follow: s.closedMarks(), allowed: s.readOnlyAllowed(steps)}
	if len(steps) == 1 && steps[0].here { // Undo does not keep it: its Local History does
		write.limit = 0
	}
	for _, st := range steps {
		if st.disk == nil {
			write.unsaved = append(write.unsaved, st.name)
		}
	}
	h.writing = name
	// landed lets go of the files; the end of it is told once done has.
	landed := func() {
		h.writing = ""
		for _, st := range steps {
			if st.disk != nil && st.file != nil {
				st.file.saving = false
			}
		}
	}
	flatte.Go(fx, "change.write", func(context.Context) (changeWritten, error) {
		return write.together(disk)
	}, func(s *State, made changeWritten, err error) {
		written := made.files
		if ask := (errAskFirst{}); errors.As(err, &ask) {
			landed()
			if s.leaveAfterChange != "" {
				s.notice = "" // that it is being written
			}
			s.askChange(ask, name, steps, fx, done)
			s.changeNotMade(name, fx)
			return
		}
		if err != nil {
			if len(written) > 0 {
				names := make([]string, len(written))
				for i, w := range written {
					names[i] = filepath.Base(w.disk)
				}
				err = fmt.Errorf("%w. It could not be taken out of %s again: their Local History has the text before", err, sentenceList(names, 6))
			}
			landed()
			done(s, err)
			s.changeNotMade(name, fx)
			return
		}
		if edited := s.editedSince(steps); edited != "" { // typed in while the files were written: they go back
			flatte.Go(fx, "change.write", func(context.Context) (struct{}, error) {
				back := write
				back.back = true
				done, err := back.together(putBack(written))
				if err == nil {
					done.forget()
					made.forget()
				}
				return struct{}{}, err
			}, func(s *State, _ struct{}, err error) {
				reason := edited
				if err != nil {
					reason += "; the files written are not back as they were: " + err.Error()
				}
				landed()
				done(s, errors.New(reason))
				s.changeNotMade(name, fx)
			})
			return
		}
		landed()
		s.landSteps(name, steps, written, fx)
		done(s, nil)
		s.settleChange(made, steps, fx)
	})
}

// changeFile makes edit, which the user asked for in the file it is of and
// no tab has, as the change name: a change across files of the one. done
// hears what was written.
func (s *State) changeFile(name string, edit diskEdit, fx flatte.Effects[State], done func(*State, *diskWritten, error)) {
	steps := []changeStep{{name: filepath.Base(edit.disk), path: edit.disk, disk: &edit, here: true}}
	s.runSteps(name, steps, fx, func(s *State, err error) { done(s, steps[0].written, err) })
}

// askChange asks about a change of which nothing was written yet: ask says
// what of it needs the user's word. Going on writes its read-only files
// without another question, by this change, its Undo or a save.
func (s *State) askChange(ask errAskFirst, name string, steps []changeStep, fx flatte.Effects[State], done func(*State, error)) {
	ask.here = len(steps) == 1 && steps[0].here
	s.alert(fx, "change.askFirst", ask.dialog(name), func(s *State, button int, err error) {
		switch {
		case err != nil: // no dialogs on this host
			done(s, ask)
		case button != 0:
			done(s, errors.New("cancelled"))
		default:
			for _, disk := range ask.readOnly {
				s.shared().allowReadOnly(disk)
			}
			s.runStepsOf(name, steps, ask.size > 0, fx, done)
		}
	})
}

// errAskFirst stops a change before anything of it is written, for the user
// to say whether to go on.
type errAskFirst struct {
	size, limit int      // more text than Undo keeps (0: it is not)
	readOnly    []string // its read-only files, by absolute path
	here        bool     // the user just asked for it, in the one file
}

func (e errAskFirst) readOnlyNames() string {
	names := make([]string, len(e.readOnly))
	for i, disk := range e.readOnly {
		names[i] = filepath.Base(disk)
	}
	return sentenceList(names, 6)
}

func (e errAskFirst) Error() string {
	if e.size > 0 {
		return fmt.Sprintf("Undo would have to keep %s of text for it, which is too much", byteSize(int64(e.size)))
	}
	return e.readOnlyNames() + pluralWord(len(e.readOnly), " is", " are") + " read-only"
}

// dialog is the one question about all of it.
func (e errAskFirst) dialog(name string) flatte.AlertDialog {
	n := len(e.readOnly)
	out := flatte.AlertDialog{Buttons: []string{"Go On", "Cancel"}}
	if e.size > 0 {
		out.Title = "Go on without Undo?"
		out.Message = fmt.Sprintf("Undo would have to keep %[2]s of text for %[1]s. It keeps at most %[3]s, so it could not take this back.", name, byteSize(int64(e.size)), byteSize(int64(e.limit)))
		if n > 0 {
			out.Message += " " + e.readOnlyNames() + pluralWord(n, " is", " are") + " read-only."
		}
		return out
	}
	out.Title, out.Message = fmt.Sprintf("%d files are read-only. Change them anyway?", n), name+" changes "+e.readOnlyNames()+"."
	if n == 1 {
		out.Title, out.Message = e.readOnlyNames()+" is read-only. Change it anyway?", name+" changes it."
	}
	if e.here {
		out.Message = ""
	}
	return out
}

// settleChange ends a change across files that landed. Its journal goes
// once nothing of it is in memory alone: at once, or when the kept state
// has the files it left unsaved. Until then leaving waits.
func (s *State) settleChange(made changeWritten, steps []changeStep, fx flatte.Effects[State]) {
	var states []func() ([]byte, error)
	var in []*State
	for _, st := range steps {
		if w := st.win.s; st.disk == nil && w != nil && !slices.Contains(in, w) && w.restore.dir != "" && w.restore.loaded {
			ws, d := w.snapshotDrafts()
			k, ticket, checkpoint := w.keeping(ws), writes.ticket(), w.restore.checkpoint
			in = append(in, w)
			states = append(states, func() ([]byte, error) {
				d.fill(&k.w)
				return k.write(checkpoint, ticket)
			})
		}
	}
	if made.journal == "" || len(states) == 0 {
		made.forget()
		s.changeWritten(fx)
		return
	}
	s.shared().settling++
	flatte.Go(fx, "change.settle", func(context.Context) ([][]byte, error) {
		shared := make([][]byte, len(states))
		for i, write := range states {
			var err error
			if shared[i], err = write(); err != nil {
				return shared, err // the journal stays, for the next start
			}
		}
		made.forget()
		return shared, nil
	}, func(s *State, shared [][]byte, _ error) {
		s.shared().settling--
		for i, data := range shared {
			if data != nil {
				in[i].space.shared = data
			}
		}
		s.changeWritten(fx)
	})
}

// changing names the change across files that leaving waits for ("": none).
func (h *hub) changing() string {
	if h.writing == "" && h.settling > 0 {
		return "the last change"
	}
	return h.writing
}

// changeWritten goes on, in every window, with what waited for the change
// across files just written: a quit, a close, a switch, a tab's save.
func (s *State) changeWritten(fx flatte.Effects[State]) {
	s.savesEnded(fx)
}

// changeNotMade is changeWritten for the change name when it failed, or asks
// first: what waited to leave after it stays, in every window, for the user
// to see why.
func (s *State) changeNotMade(name string, fx flatte.Effects[State]) {
	for _, w := range s.windowsNow() {
		if w.s.leaveAfterChange == "" && !w.s.quitAfterSave && w.s.switchAfterSave == nil {
			continue
		}
		w.s.leaveAfterChange, w.s.quitAfterSave, w.s.switchAfterSave = "", false, nil
		w.s.stay()
		if w.s != s {
			w.s.notice = "Stayed open: " + name + " was not made"
		}
	}
	s.changeWritten(fx)
}

// editedSince says which open file was edited since the steps were planned
// ("" none). One closed since needs nothing more once it is written, but
// one whose edits were only in its editor is gone with them.
func (s *State) editedSince(steps []changeStep) string {
	for _, st := range steps {
		if st.file == nil {
			continue
		}
		switch _, f := s.holderOf(st); {
		case f == nil && st.disk == nil:
			return st.name + " was closed meanwhile"
		case f != nil && f.doc.Version() != st.version:
			return st.name + " was edited meanwhile"
		case f != nil && st.disk != nil && st.written == nil && s.shared().writing == "" && !f.savedWith():
			return st.name + " is being saved, or changed on disk"
		}
	}
	return ""
}

// holderOf is the window that has st's document open now, and its file
// there: st's own window, or another when that one closed it.
func (s *State) holderOf(st changeStep) (hubWindow, *openFile) {
	if st.file == nil {
		return hubWindow{}, nil
	}
	for _, w := range append([]hubWindow{st.win}, s.shared().holders(st.file.fileDoc, st.win.s)...) {
		if f := w.s.fileOf(st.file.fileDoc); f != nil {
			return w, f
		}
	}
	return hubWindow{}, nil
}

// landSteps makes the steps in the open files, those written marked saved.
// A step whose file nobody has open any more loses it, and each keeps what
// was written for it.
func (s *State) landSteps(name string, steps []changeStep, written []diskWritten, fx flatte.Effects[State]) {
	at := make(map[string]int, len(written))
	for i, d := range written {
		at[d.disk] = i
	}
	for i := range steps {
		st := &steps[i]
		if st.disk != nil {
			if j, ok := at[st.disk.disk]; ok {
				st.written = &written[j]
				s.landed(st.written)
			}
		}
		w, f := s.holderOf(*st)
		if st.win, st.file = w, f; f == nil || st.left() {
			continue
		}
		if st.disk == nil {
			w.s.keepText(f.path, f.doc.Text(), f.newFinal, "Before "+name, w.fx)
		}
		st.edit(w, f)
		if st.disk == nil {
			continue
		}
		if equalText(f.doc.Text(), st.written.text) {
			f.doc.Checkpoint()
			if svc := w.s.servingService(f); svc != nil {
				w.s.syncLanguageText(svc, f) // told of the text before it is told of the save
			}
			path := f.path
			if w.s.diskPath(path) != st.path { // renamed since: it was written under its old name
				path = ""
			}
			w.s.fileSaved(f, path, f.doc.Version(), st.written.saved, w.fx)
		} else { // cannot be: say it is unsaved rather than guess
			f.ver, f.target = st.written.saved.Version, st.written.saved.Target
			f.doc.MarkSaved(^uint64(0))
		}
	}
	if len(written) > 0 {
		s.loadGitStatus(fx)
	}
	if s.focused() == PaneEditor && s.currentFile().ready() {
		s.ensureVisible()
	}
}

// changeWrite is how a change across files is written on disk.
type changeWrite struct {
	name, root string
	disk       diskWriter
	keep       func([]localhist.Text) // hears each file as it ends up (nil: nobody)
	store      *localhist.Store       // nil: no state is kept
	limit      int                    // the most text the journal and Undo keep (0: any)
	large      bool                   // the user agreed to more than that, which they do without
	allowed    map[string]bool        // the read-only files the user let Penne write, by absolute path
	follow     map[string]bool        // the files whose lines something is tied to though they are closed (closedMarks)
	unsaved    []string               // the files that change in their editors alone
	back       bool                   // the change is being taken out again: no version of the files
}

// changesLock is the file in the project's history folder that who writes
// a change across files holds, so a Penne that starts meanwhile does not
// take its journal for one cut short.
const changesLock = "change.lock"

// together writes a change across files: while it runs, a
// journal in the project's history folder says what is being written, so
// the next start can tell of a change cut short (recoverChanges). The texts
// before and after are kept too, so the history names the change they came
// with. The journal stays until the caller forgets it.
func (w changeWrite) together(edits []diskEdit) (changeWritten, error) {
	disk := w.disk
	journal := ""
	disk.ready = func(staged []stagedEdit) error {
		if ask := w.askFirst(staged); !w.back && (ask.size > 0 || len(ask.readOnly) > 0) {
			return ask
		}
		if w.store == nil {
			return nil
		}
		if !w.back {
			before := make([]localhist.Text, len(staged))
			for i, st := range staged {
				before[i] = localhist.Text{Path: nameIn(w.root, st.disk), Content: []byte(st.before.FileString())}
			}
			_ = w.store.KeepAll(before, "Before "+w.name, true) // best effort, as for a save
		}
		if len(staged)+len(w.unsaved) < 2 {
			return nil
		}
		j := changeJournal{Name: w.name, Unsaved: w.unsaved}
		for _, st := range staged {
			sum := workspace.VersionOf(st.text.FileString()).Sum
			f := journalFile{Disk: st.disk, Was: hex.EncodeToString(st.file.Version.Sum[:]), Made: hex.EncodeToString(sum[:]), Prepared: st.tmp, InPlace: st.inPlace}
			if !w.large {
				f.Before = st.before.FileString()
			} else {
				j.Large = true
			}
			j.Files = append(j.Files, f)
		}
		var err error
		if journal, err = j.write(w.store.Folder()); err != nil {
			err = fmt.Errorf("Penne could not note what it was about to write: %w", err)
		}
		return err
	}
	if w.store == nil {
		written, err := disk.edit(edits)
		w.told(written)
		return changeWritten{files: written}, err
	}
	var written []diskWritten
	err := lockChanges(w.store.Folder(), func() error {
		var err error
		written, err = disk.edit(edits)
		w.told(written)
		if err != nil && len(written) == 0 { // else some could not be put back: the next start tells
			changeWritten{journal: journal}.forget()
		}
		return err
	})
	if err == nil && !w.back {
		after := make([]localhist.Text, len(written))
		for i, d := range written {
			after[i] = localhist.Text{Path: nameIn(w.root, d.disk), Content: []byte(d.text.FileString())}
		}
		_ = w.store.KeepAll(after, w.name, false)
	}
	return changeWritten{files: written, journal: journal}, err
}

// told passes on what the files written, or not put back, hold now, and
// notes what became of the lines something follows.
func (w changeWrite) told(written []diskWritten) {
	for i := range written {
		if d := &written[i]; w.follow[d.disk] {
			d.hunks = textHunks(context.Background(), d.before, d.text)
		}
	}
	var texts []localhist.Text
	for _, d := range written {
		if d.keep != nil {
			d.keep(d)
			continue
		}
		texts = append(texts, localhist.Text{Path: d.disk, Content: []byte(d.text.FileString()), At: d.at})
	}
	if w.keep != nil && len(texts) > 0 {
		w.keep(texts)
	}
}

// askFirst is what of staged the user has not agreed to.
func (w changeWrite) askFirst(staged []stagedEdit) (ask errAskFirst) {
	size := 0
	for _, st := range staged {
		size += st.before.Len() + st.text.Len()
		if st.file.Version.ReadOnly() && !w.allowed[st.disk] {
			ask.readOnly = append(ask.readOnly, st.disk)
		}
	}
	if w.limit > 0 && size > w.limit && !w.large {
		ask.size, ask.limit = size, w.limit
	}
	return ask
}

// changeWritten is what a changeWrite wrote, and its journal ("": none).
type changeWritten struct {
	files   []diskWritten
	journal string
}

// forget removes the journal: the change is in every file, or in none.
func (w changeWritten) forget() {
	if w.journal != "" {
		_ = os.Remove(w.journal)
	}
}

// lockChanges runs work holding changesLock in dir.
func lockChanges(dir string, work func() error) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return restore.WithLock(filepath.Join(dir, changesLock), work)
}

// putBack is the edits that undo written, refused for a file changed since.
func putBack(written []diskWritten) []diskEdit {
	out := make([]diskEdit, len(written))
	for i, w := range written {
		out[i] = diskEdit{disk: w.disk, expected: true, expectedVersion: w.saved.Version, expectedTarget: w.saved.Target, inPlace: w.inPlace,
			change: func(buffer.Text) (buffer.Text, error) { return w.before, nil }}
	}
	return out
}

// keepChange keeps set for Undo in any of its files, in every window: one
// opened while it was made, or before it was read back, has its step too.
// One larger than limit is not kept, and older ones make room.
func (h *hub) keepChange(set *changeSet, limit int) {
	if set.size() > limit {
		return
	}
	h.changes = append(h.changes, set)
	total, first := 0, len(h.changes)
	for first > 0 && len(h.changes)-first < keptChanges {
		if total += h.changes[first-1].size(); total > limit {
			break
		}
		first--
	}
	h.changes = slices.Delete(h.changes, 0, first)
	for _, w := range h.each() {
		for _, f := range w.s.files {
			w.s.joinChanges(f)
		}
	}
}

// landed takes into c what its step st did.
func (c *changedFile) landed(st changeStep) {
	if st.written != nil {
		c.before, c.after = st.written.before, st.written.text
	}
	if f := st.file; f != nil {
		c.doc, c.after, c.afterVer = weak.Make(f.fileDoc), f.doc.Text(), f.doc.Version()
		c.disk = st.win.s.diskPath(f.path) // it may have been renamed meanwhile
	}
}

// changeAt is the change across files that Undo (redo: Redo) in f would
// take back (make again) now: f's text is as the change left it, also when
// the disk has another version since (planChange leaves f out then).
func (s *State) changeAt(f *openFile, redo bool) *changeSet {
	if !f.ready() {
		return nil
	}
	for _, set := range slices.Backward(s.shared().changes) {
		for _, c := range set.files {
			if c.in(f.fileDoc) && c.undone == redo && c.at() == f.doc.Version() {
				return set
			}
		}
	}
	return nil
}

// joinChanges gives f, just loaded or just stepped back, the step of the
// newest change across files that left its file as it is, when f has no
// step of its own that way: Undo and Redo then work in it as in the files
// that were open.
func (s *State) joinChanges(f *openFile) {
	if !f.ready() || f.doc.Dirty() || len(s.shared().changes) == 0 {
		return
	}
	disk := s.diskPath(f.path)
	for _, set := range slices.Backward(s.shared().changes) {
		for _, c := range set.files {
			if c.disk != disk || c.in(f.fileDoc) && c.at() == f.doc.Version() {
				continue
			}
			if !equalText(f.doc.Text(), c.now()) || !f.doc.SeedHistory(c.other(), c.undone) {
				continue
			}
			c.doc, c.beforeVer, c.afterVer = weak.Make(f.fileDoc), 0, 0
			if c.undone {
				c.beforeVer = f.doc.Version()
			} else {
				c.afterVer = f.doc.Version()
			}
		}
	}
}

// changePlan is what a step over a whole changeSet does now: its steps,
// and the names of the files that changed since, which stay as they are.
type changePlan struct {
	files []*changedFile
	steps []changeStep
	stale []string
}

// errChangedSince is a file that is not as the change across files left it.
var errChangedSince = errors.New("changed since")

// planChange plans Undo (redo: Redo) of set, leaving out the files at the
// paths in stale.
func (s *State) planChange(set *changeSet, redo bool, stale []string, fx flatte.Effects[State]) changePlan {
	var p changePlan
	open := s.openByDisk(fx)
	since := make(map[string]bool, len(stale))
	for _, path := range stale {
		since[path] = true
	}
	for _, c := range set.files {
		if c.undone != redo {
			continue // left as it was by an earlier step
		}
		at := open[c.disk]
		w, f := at.hubWindow, at.file
		st := changeStep{name: filepath.Base(c.disk), path: c.disk, win: w, file: f}
		skip := since[c.disk]
		from, to := c.now(), c.other()
		switch {
		case skip:
		case f == nil:
			st.disk = &diskEdit{disk: c.disk, change: func(text buffer.Text) (buffer.Text, error) {
				if text.FileString() != fileContent(from, c.newFinal) {
					return text, fmt.Errorf("%s: %w", filepath.Base(c.disk), errChangedSince)
				}
				return to, nil
			}}
		case !f.ready() || f.stale() || c.in(f.fileDoc) && c.at() != f.doc.Version() || !equalText(f.doc.Text(), from):
			skip = true
		default:
			st.version = f.doc.Version()
			if f.savedWith() {
				st.disk = w.s.saveEdit(f, to)
			}
			joined := c.in(f.fileDoc)
			st.edit = func(w hubWindow, f *openFile) {
				if !joined { // opened with the change and edited since, back to the same text: that history gives way to this step
					f.doc.ForgetHistory()
					f.doc.SeedHistory(to, redo)
				}
				w.s.stepHistory(f, redo, w.fx)
			}
		}
		if skip {
			p.stale = append(p.stale, filepath.Base(c.disk))
			continue
		}
		p.files, p.steps = append(p.files, c), append(p.steps, st)
	}
	return p
}

func equalText(a, b buffer.Text) bool {
	_, _, _, same := buffer.Diff(a, b)
	return same
}

// staleOnDisk is the paths of the steps whose files are not on disk as the
// step expects. It runs off the loop.
func staleOnDisk(steps []changeStep) []string {
	stale, _ := stagedSteps(steps)
	return stale
}

// stagedSteps is staleOnDisk with what the other files would become, nothing
// written: changeWrite.askFirst can be asked of it beforehand.
func stagedSteps(steps []changeStep) (stale []string, staged []stagedEdit) {
	for _, st := range steps {
		if st.disk == nil {
			continue
		}
		file, err := workspace.ReadPath(st.disk.disk)
		if err == nil && st.disk.expected && !file.Version.Same(st.disk.expectedVersion) {
			err = errChangedSince
		}
		before, after := textOf(file), buffer.Text{}
		if err == nil {
			after, err = st.disk.change(before)
		}
		if err != nil {
			stale = append(stale, st.path)
			continue
		}
		staged = append(staged, stagedEdit{diskEdit: *st.disk, file: file, before: before, text: after})
	}
	return stale, staged
}

// stepWholeChange is Undo (redo: Redo) in the current file when its step is
// a change across files: it asks, naming the change, how many files it takes
// back and those changed since, this one too, which stay as they are; then
// it does it. It never steps one file alone. It reports whether there is one.
func (s *State) stepWholeChange(redo bool, fx flatte.Effects[State]) bool {
	f := s.currentFile().openFile
	set := s.changeAt(f, redo)
	if set == nil {
		return false
	}
	s.askStep(set, redo, f, fx)
	return true
}

// askStep is stepWholeChange for set, f being the file it was asked in (nil:
// in Files). A move is taken back with its imports at once, unless a file
// that changed since has to keep its own.
func (s *State) askStep(set *changeSet, redo bool, f *openFile, fx flatte.Effects[State]) {
	verb, root := "Undo", s.root
	if redo {
		verb = "Redo"
	}
	steps := s.planChange(set, redo, nil, fx).steps
	flatte.Latest(fx, "change.look", func(context.Context) ([]string, error) { return staleOnDisk(steps), nil },
		func(s *State, stale []string, _ error) {
			if s.root != root {
				return
			}
			p := s.planChange(set, redo, stale, fx)
			moves := set.move != nil && set.move.undone == redo
			if moves && len(p.stale) == 0 {
				s.runChange(verb+" "+set.name, set, redo, p, fx, func(bool) {})
				return
			}
			if len(p.steps) == 0 && !moves {
				s.notice = "Nothing to " + strings.ToLower(verb) + ": " + staleWords(p.stale)
				if f != nil && f.stale() && !f.disk.ver.Gone {
					s.notice = baseName(f.path) + " changed on disk: choose a version first"
				}
				return
			}
			names := make([]string, len(p.steps))
			for i, st := range p.steps {
				names[i] = st.name
			}
			n := len(p.steps)
			title, message := fmt.Sprintf("%s %s in %d file%s?", verb, set.name, n, plural(n)), sentenceList(names, 6)+"."
			if n == 0 { // the move alone is left
				title, message = verb+" "+set.name+" without its imports?", ""
			}
			switch {
			case moves:
				message += " " + sentenceList(p.stale, 6) + pluralWord(len(p.stale), " has", " have") + " changed since: " + pluralWord(len(p.stale), "its", "their") + " imports stay as they are."
			case len(p.stale) > 0:
				message += " " + staleWords(p.stale) + "."
			}
			s.alert(fx, "change.ask", flatte.AlertDialog{
				Title:   title,
				Message: strings.TrimSpace(message), Buttons: []string{verb, "Cancel"},
			}, func(s *State, button int, err error) {
				if err == nil && button == 0 && s.root == root {
					s.runChange(verb+" "+set.name, set, redo, s.planChange(set, redo, stale, fx), fx, func(bool) {})
				}
			})
		})
}

// runChange makes p, a step over all of set, and says what it did; done
// hears whether it was, or there was nothing to do.
func (s *State) runChange(name string, set *changeSet, redo bool, p changePlan, fx flatte.Effects[State], done func(ok bool)) {
	switch {
	case set.move != nil && set.move.undone == redo:
		s.runMovedChange(name, set, redo, p, fx, done)
	case len(p.steps) == 0:
		s.notice = name + " was not done: " + staleWords(p.stale)
		done(true)
	default:
		s.stepTexts(name, p, fx, done)
	}
}

// runMovedChange is runChange of a set that moved a file: its texts first,
// the same under either name, then the file. All of it is made or nothing:
// whether the file can move is looked at before a text changes, and when it
// still cannot after, the texts are made again.
func (s *State) runMovedChange(name string, set *changeSet, redo bool, p changePlan, fx flatte.Effects[State], done func(ok bool)) {
	refuse := func(s *State, reason string) {
		s.notice = name + " was not done: " + reason
		done(false)
	}
	op, reason := s.movedBack(set)
	if reason != "" {
		refuse(s, reason)
		return
	}
	move := func(s *State) {
		said := s.notice
		s.moveBack(set, fx, func(s *State, reason string) {
			switch {
			case reason == "" && len(p.steps) > 0:
				s.notice = said
			case reason == "" && len(p.stale) > 0:
				s.notice = name + "; " + staleWords(p.stale)
			case reason == "":
				s.notice = name
			case len(p.steps) == 0:
				refuse(s, reason)
				return
			default:
				again := s.planChange(&changeSet{name: set.name, files: p.files}, !redo, nil, fx)
				s.stepTexts(name, again, fx, func(ok bool) {
					if !ok || len(again.stale) > 0 {
						reason += "; not all imports are as they were before"
					}
					refuse(s, reason)
				})
				return
			}
			done(true)
		})
	}
	flatte.Go(fx, "change.move", func(context.Context) (string, error) { return op.blocked(), nil }, func(s *State, reason string, _ error) {
		switch {
		case s.root != op.stateRoot:
			done(false)
		case reason != "":
			refuse(s, reason)
		case len(p.steps) == 0:
			move(s)
		default:
			s.stepTexts(name, p, fx, func(ok bool) {
				if !ok {
					done(false)
					return
				}
				move(s)
			})
		}
	})
}

// stepTexts makes the steps of p in the files, and says so.
func (s *State) stepTexts(name string, p changePlan, fx flatte.Effects[State], done func(ok bool)) {
	s.runSteps(name, p.steps, fx, func(s *State, err error) {
		if err != nil {
			s.notice = name + " was not done: " + err.Error()
			done(false)
			return
		}
		for i, c := range p.files {
			version := uint64(0)
			if f := p.steps[i].file; f != nil {
				c.doc, version = weak.Make(f.fileDoc), f.doc.Version()
			}
			c.step(version)
			if f := p.steps[i].file; f != nil {
				p.steps[i].win.s.joinChanges(f) // an earlier change may be its next step back
			}
		}
		s.notice = changeNotice(name, p.steps, p.stale)
		done(true)
	})
}

// changeNotice says what a change across files did: how many files, those
// with unsaved edits it did not save, and those it left alone.
func changeNotice(name string, steps []changeStep, stale []string) string {
	out := fmt.Sprintf("%s: %d file%s", name, len(steps), plural(len(steps)))
	var unsaved []string
	for _, st := range steps {
		if st.disk == nil {
			unsaved = append(unsaved, st.name)
		}
	}
	out += unsavedWords(unsaved)
	if len(stale) > 0 {
		out += "; " + staleWords(stale)
	}
	return out
}

// unsavedWords adds to a status that a change across files did not save the
// files names.
func unsavedWords(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return "; " + sentenceList(names, 3) + pluralWord(len(names), " has unsaved edits and was not saved", " have unsaved edits and were not saved")
}

// staleWords says that the files names changed since a change across files.
func staleWords(names []string) string {
	return sentenceList(names, 3) + pluralWord(len(names), " has changed since and stays as it is", " have changed since and stay as they are")
}

// sentenceList is names in a sentence, sorted: "a, b and c", at most most of
// them and how many more.
func sentenceList(names []string, most int) string {
	names = slices.Sorted(slices.Values(names))
	if n := len(names) - most; n > 0 {
		names = append(names[:most:most], fmt.Sprintf("%d more", n))
	}
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	last := len(names) - 1
	return strings.Join(names[:last], ", ") + " and " + names[last]
}

// stepHistory undoes (redo: redoes) f's last step, finding what changed by
// comparing the two texts.
func (s *State) stepHistory(f *openFile, redo bool, fx flatte.Effects[State]) {
	v := s.viewForFile(f)
	before := v.Text()
	step := v.Undo
	if redo {
		step = v.Redo
	}
	if !step() {
		return
	}
	if e, ok := editor.EditBetween(before, v.Text()); ok {
		s.afterFileEdit(f, e, fx)
	}
}

// changeJournal is a change across files being written, kept beside the
// project's local history until every file has it.
type changeJournal struct {
	Name string `json:"name"`
	// Unsaved are the files that change in their editors alone: they have
	// it once the kept state does (settleChange).
	Unsaved []string      `json:"unsaved,omitempty"`
	Large   bool          `json:"large,omitempty"` // the texts before are not in it: more than undoLimit
	Files   []journalFile `json:"files"`
}

// journalFile is one file of it: its text before, and by their SHA-256
// that and what the change makes of it, which the file itself has then.
type journalFile struct {
	Disk     string `json:"disk"`
	Before   string `json:"before"`
	Was      string `json:"was"`
	Made     string `json:"made"`
	Prepared string `json:"prepared"` // where its new text waits for its place
	InPlace  bool   `json:"inPlace,omitempty"`
}

const journalPattern = "change-*.json"

// write puts the journal in dir and returns its path.
func (j changeJournal) write(dir string) (string, error) {
	data, err := json.Marshal(j)
	if err != nil {
		return "", err
	}
	sum := workspace.VersionOf(string(data)).Sum
	path := filepath.Join(dir, strings.Replace(journalPattern, "*", fmt.Sprintf("%x", sum[:8]), 1))
	return path, workspace.WriteAtomic(path, data, 0o600, 0o700)
}

// cutShort is a journal found at a start: the change it was for and which
// of its files have it.
type cutShort struct {
	path    string
	set     *changeSet
	have    []string
	not     []string // as they were before it
	other   []string // changed since, or gone: no telling
	unsaved []string // journal's Unsaved
	large   bool     // journal's Large
}

// message says which files have the change and which not.
func (c cutShort) message() string {
	out := fmt.Sprintf("Penne stopped while making it: %s %s it", sentenceList(c.have, 6), pluralWord(len(c.have), "has", "have"))
	if n := len(c.not); n > 0 {
		out += fmt.Sprintf(", %s %s not", sentenceList(c.not, 6), pluralWord(n, "does", "do"))
	}
	out += "."
	if n := len(c.other); n > 0 {
		out += fmt.Sprintf(" %s %s changed since.", sentenceList(c.other, 6), pluralWord(n, "has", "have"))
	}
	if n := len(c.unsaved); n > 0 {
		out += fmt.Sprintf(" %s had unsaved edits and may not have it.", sentenceList(c.unsaved, 6))
	}
	return out
}

// readCutShort reads the journals in dir. One whose change is in every
// file, or in none, only needs to go, with the texts prepared for it. It
// runs off the loop.
func readCutShort(dir string) (out []cutShort) {
	if paths, _ := filepath.Glob(filepath.Join(dir, journalPattern)); len(paths) == 0 {
		return nil
	}
	_ = lockChanges(dir, func() error { // one being written, here or in another Penne, is not cut short
		out = readJournals(dir)
		return nil
	})
	return out
}

func readJournals(dir string) []cutShort {
	paths, _ := filepath.Glob(filepath.Join(dir, journalPattern))
	var out []cutShort
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var j changeJournal
		cut := cutShort{path: path}
		if json.Unmarshal(data, &j) == nil {
			cut.unsaved, cut.large = j.Unsaved, j.Large
			cut.set = &changeSet{name: cmp.Or(j.Name, "A change across files")}
			for _, f := range j.Files {
				if strings.HasPrefix(filepath.Base(f.Prepared), preparedPrefix) {
					_ = os.Remove(f.Prepared)
				}
				name := filepath.Base(f.Disk)
				now, err := workspace.ReadPath(f.Disk)
				switch {
				case err == nil && hex.EncodeToString(now.Version.Sum[:]) == f.Made:
				case err == nil && hex.EncodeToString(now.Version.Sum[:]) == f.Was:
					cut.not = append(cut.not, name)
					continue
				case err == nil && f.InPlace: // cut short within the file: it has a part of it
				default:
					cut.other = append(cut.other, name)
					continue
				}
				cut.have = append(cut.have, name)
				cut.set.files = append(cut.set.files, &changedFile{disk: f.Disk, before: journalText(f.Before), after: textOf(now)})
			}
		}
		if len(cut.have) == 0 || len(cut.not)+len(cut.other)+len(cut.unsaved) == 0 {
			_ = os.Remove(path)
			continue
		}
		out = append(out, cut)
	}
	return out
}

// journalText is a file's content as the editor holds it.
func journalText(content string) buffer.Text {
	f, err := workspace.Parse("", []byte(content))
	if err != nil { // it was text when it was written
		return buffer.FromString(content)
	}
	return textOf(f)
}

// takeBack undoes set in the files that still are as it left them.
func (s *State) takeBack(set *changeSet, fx flatte.Effects[State], done func(ok bool)) {
	root, steps := s.root, s.planChange(set, false, nil, fx).steps
	flatte.Go(fx, "change.look", func(context.Context) ([]string, error) { return staleOnDisk(steps), nil },
		func(s *State, stale []string, _ error) {
			if s.root == root {
				s.runChange("Undo "+set.name, set, false, s.planChange(set, false, stale, fx), fx, done)
			}
		})
}

// recoverChanges tells of a change across files that Penne was writing
// when it stopped, some files with it and some without, and offers to take
// it back.
func (s *State) recoverChanges(fx flatte.Effects[State]) {
	store, root := s.localStore(), s.root
	if store == nil || s.shared().changing() != "" { // one being made here is no news
		return
	}
	flatte.Go(fx, "change.recover", func(context.Context) ([]cutShort, error) { return readCutShort(store.Folder()), nil },
		func(s *State, found []cutShort, _ error) {
			if len(found) == 0 || s.root != root {
				return
			}
			cut := found[0] // another waits for the next start
			if cut.large {
				s.alert(fx, "change.recover.ask", flatte.AlertDialog{Title: cut.set.name + " was cut short",
					Message: cut.message() + " It was too large to take back.", Buttons: []string{"OK"}},
					func(_ *State, _ int, err error) {
						if err == nil {
							changeWritten{journal: cut.path}.forget()
						}
					})
				return
			}
			if i := slices.IndexFunc(s.shared().changes, func(set *changeSet) bool { return set.journal == cut.path }); i >= 0 {
				cut.set = s.shared().changes[i] // told before, and not taken back
			} else {
				cut.set.journal = cut.path
				s.shared().keepChange(cut.set, s.deps.undoLimit)
			}
			s.alert(fx, "change.recover.ask", flatte.AlertDialog{
				Title:   cut.set.name + " was cut short",
				Message: cut.message(),
				Buttons: []string{"Take It Back", "Leave as It Is"},
			}, func(s *State, button int, err error) {
				if err != nil || button < 0 || s.root != root {
					return // asked again at the next start
				}
				told := changeWritten{journal: cut.path}
				if button != 0 {
					told.forget()
					return
				}
				s.takeBack(cut.set, fx, func(ok bool) {
					if ok { // else the change is still half made: the next start asks again
						told.forget()
					}
				})
			})
		})
}
