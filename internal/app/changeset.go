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
	name  string // "Rename Total → Sum"
	files []*changedFile
}

// changedFile is one file of a changeSet: its text on both sides.
type changedFile struct {
	disk          string // its absolute path
	before, after buffer.Text
	newFinal      bool // openFile.newFinal
	// The document that has the step in its history (nil: no window had the
	// file open), and its versions on both sides.
	doc                 *fileDoc
	beforeVer, afterVer uint64
	undone              bool
}

// keptChanges is how many changes across files Undo can take back whole.
const keptChanges = 10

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
}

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
	h := s.shared()
	if h.writing != "" {
		done(s, errors.New(h.writing+" is still being written; try again"))
		return
	}
	var disk []diskEdit
	for _, st := range steps {
		if st.disk != nil {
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
	write := changeWrite{name: name, root: s.root, save: s.deps.savePath, place: s.deps.placePrepared, store: s.localStore()}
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
	flatte.Go(fx, "change.write", func(context.Context) ([]diskWritten, error) {
		return write.together(disk)
	}, func(s *State, written []diskWritten, err error) {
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
			s.changeWritten(fx)
			return
		}
		if edited := editedSince(steps); edited != "" { // typed in while the files were written: they go back
			flatte.Go(fx, "change.write", func(context.Context) ([]diskWritten, error) {
				write.back = true
				return write.together(putBack(written))
			}, func(s *State, _ []diskWritten, err error) {
				reason := edited + " was edited meanwhile"
				if err != nil {
					reason += "; the files written are not back as they were: " + err.Error()
				}
				landed()
				done(s, errors.New(reason))
				s.changeWritten(fx)
			})
			return
		}
		landed()
		s.landSteps(name, steps, written, fx)
		done(s, nil)
		s.changeWritten(fx)
	})
}

// changeWritten goes on, in every window, with what waited for the change
// across files just written: a quit, a close, a switch, a tab's save.
func (s *State) changeWritten(fx flatte.Effects[State]) {
	s.continueSaves(fx)
	for _, w := range s.shared().each() {
		if w.s != s {
			w.s.continueSaves(w.fx)
		}
	}
}

// editedSince is the first open file edited since the steps were planned
// ("" none). One closed since needs nothing more once it is written, but
// one whose edits were only in its editor is gone with them.
func editedSince(steps []changeStep) string {
	for _, st := range steps {
		if st.file == nil {
			continue
		}
		if open := st.win.s.files[st.file.path] == st.file; !open && st.disk == nil || open && st.file.doc.Version() != st.version {
			return st.name
		}
	}
	return ""
}

// landSteps makes the steps in the open files, those written marked saved.
func (s *State) landSteps(name string, steps []changeStep, written []diskWritten, fx flatte.Effects[State]) {
	for _, st := range steps {
		f, w := st.file, st.win
		if f == nil || w.s.files[f.path] != f {
			continue
		}
		if st.disk == nil {
			w.s.keepText(f.path, f.doc.Text(), f.newFinal, "Before "+name, w.fx)
		}
		st.edit(w, f)
		if st.disk == nil {
			continue
		}
		i := slices.IndexFunc(written, func(d diskWritten) bool { return d.disk == st.disk.disk })
		if i < 0 {
			continue
		}
		if _, _, _, same := buffer.Diff(f.doc.Text(), written[i].text); same {
			f.doc.Checkpoint()
			if svc := w.s.servingService(f); svc != nil {
				w.s.syncLanguageText(svc, f) // told of the text before it is told of the save
			}
			w.s.fileSaved(f, f.path, f.doc.Version(), written[i].saved, w.fx)
		} else { // cannot be: say it is unsaved rather than guess
			f.ver, f.target = written[i].saved.Version, written[i].saved.Target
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
	save       savePathFunc
	place      func(*workspace.Pending) (workspace.Saved, error)
	store      *localhist.Store // nil: no state is kept
	back       bool             // the change is being taken out again: no version of the files
}

// changesLock is the file in the project's history folder that who writes
// a change across files holds, so a Penne that starts meanwhile does not
// take its journal for one cut short.
const changesLock = "change.lock"

// together is editOnDisk for a change across files: while it runs, a
// journal in the project's history folder says what is being written, so
// the next start can tell of a change cut short (recoverChanges). The texts
// before and after are kept too, so the history names the change they came
// with.
func (w changeWrite) together(edits []diskEdit) ([]diskWritten, error) {
	disk := diskWriter{save: w.save, place: w.place}
	if w.store == nil {
		return disk.edit(edits)
	}
	journal := ""
	disk.ready = func(staged []stagedEdit) error {
		if !w.back {
			before := make([]localhist.Text, len(staged))
			for i, st := range staged {
				before[i] = localhist.Text{Path: nameIn(w.root, st.disk), Content: []byte(textOf(st.file).FileString())}
			}
			_ = w.store.KeepAll(before, "Before "+w.name, true) // best effort, as for a save
		}
		if len(staged) < 2 {
			return nil
		}
		j := changeJournal{Name: w.name}
		for _, st := range staged {
			sum := workspace.VersionOf(st.text.FileString()).Sum
			j.Files = append(j.Files, journalFile{Disk: st.disk, Before: textOf(st.file).FileString(), Made: hex.EncodeToString(sum[:]), Prepared: st.tmp})
		}
		var err error
		if journal, err = j.write(w.store.Folder()); err != nil {
			err = fmt.Errorf("Penne could not note what it was about to write: %w", err)
		}
		return err
	}
	var written []diskWritten
	err := lockChanges(w.store.Folder(), func() error {
		var err error
		written, err = disk.edit(edits)
		if journal != "" && (err == nil || len(written) == 0) { // else some could not be put back: the next start tells
			_ = os.Remove(journal)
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
	return written, err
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
		out[i] = diskEdit{disk: w.disk, expected: true, expectedVersion: w.saved.Version, expectedTarget: w.saved.Target,
			change: func(buffer.Text) (buffer.Text, error) { return w.before, nil }}
	}
	return out
}

// keepChange keeps set for Undo in any of its files, in every window.
func (h *hub) keepChange(set *changeSet) {
	h.changes = append(h.changes, set)
	h.changes = slices.Delete(h.changes, 0, max(len(h.changes)-keptChanges, 0))
}

// changeAt is the change across files that Undo (redo: Redo) in f would
// take back (make again) now: f's text is as the change left it.
func (s *State) changeAt(f *openFile, redo bool) *changeSet {
	if !f.ready() || f.disk != nil && !f.doc.Dirty() { // the disk has another version: only the editor's step is left
		return nil
	}
	for _, set := range slices.Backward(s.shared().changes) {
		for _, c := range set.files {
			if c.doc == f.fileDoc && c.undone == redo && c.at() == f.doc.Version() {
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
			if c.disk != disk || c.doc == f.fileDoc && c.at() == f.doc.Version() {
				continue
			}
			if _, _, _, same := buffer.Diff(f.doc.Text(), c.now()); !same || !f.doc.SeedHistory(c.other(), c.undone) {
				continue
			}
			c.doc, c.beforeVer, c.afterVer = f.fileDoc, 0, 0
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
	for _, c := range set.files {
		if c.undone != redo {
			continue // left as it was by an earlier step
		}
		w, f := s.windowFile(c.disk, fx)
		st := changeStep{name: filepath.Base(c.disk), path: c.disk, win: w, file: f}
		skip := slices.Contains(stale, c.disk)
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
		case !f.ready() || c.doc != f.fileDoc || c.at() != f.doc.Version() || f.disk != nil && !f.doc.Dirty():
			skip = true
		default:
			st.version = f.doc.Version()
			if f.savedWith() {
				st.disk = w.s.saveEdit(f, to)
			}
			st.edit = func(w hubWindow, f *openFile) { w.s.stepHistory(f, redo, w.fx) }
		}
		if skip {
			p.stale = append(p.stale, filepath.Base(c.disk))
			continue
		}
		p.files, p.steps = append(p.files, c), append(p.steps, st)
	}
	return p
}

// staleOnDisk is the paths of the steps whose files are not on disk as the
// step expects. It runs off the loop.
func staleOnDisk(steps []changeStep) []string {
	var out []string
	for _, st := range steps {
		if st.disk == nil {
			continue
		}
		file, err := workspace.ReadPath(st.disk.disk)
		if err == nil && st.disk.expected && !file.Version.Same(st.disk.expectedVersion) {
			err = errChangedSince
		}
		if err == nil {
			_, err = st.disk.change(textOf(file))
		}
		if err != nil {
			out = append(out, st.path)
		}
	}
	return out
}

// stepWholeChange is Undo (redo: Redo) in the current file when its step is
// a change across files: it asks, naming the change and how many files it
// takes back, then does it. It reports whether there is one.
func (s *State) stepWholeChange(redo bool, fx flatte.Effects[State]) bool {
	set := s.changeAt(s.currentFile().openFile, redo)
	if set == nil {
		return false
	}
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
			if len(p.steps) == 0 {
				s.notice = "Nothing to " + strings.ToLower(verb) + ": " + staleWords(p.stale)
				return
			}
			names := make([]string, len(p.steps))
			for i, st := range p.steps {
				names[i] = st.name
			}
			message := sentenceList(names, 6) + "."
			if len(p.stale) > 0 {
				message += " " + staleWords(p.stale) + "."
			}
			n := len(p.steps)
			flatte.Alert(fx, "change.ask", flatte.AlertDialog{
				Title:   fmt.Sprintf("%s %s in %d file%s?", verb, set.name, n, plural(n)),
				Message: message, Buttons: []string{verb, "Cancel"},
			}, func(s *State, button int, err error) {
				if err == nil && button == 0 && s.root == root {
					s.runChange(verb+" "+set.name, s.planChange(set, redo, stale, fx), fx)
				}
			})
		})
	return true
}

// runChange makes p, a step over a whole changeSet, and says what it did.
func (s *State) runChange(name string, p changePlan, fx flatte.Effects[State]) {
	if len(p.steps) == 0 {
		s.notice = name + " was not done: " + staleWords(p.stale)
		return
	}
	s.runSteps(name, p.steps, fx, func(s *State, err error) {
		if err != nil {
			s.notice = name + " was not done: " + err.Error()
			return
		}
		for i, c := range p.files {
			version := uint64(0)
			if f := p.steps[i].file; f != nil {
				version = f.doc.Version()
			}
			c.step(version)
			if f := p.steps[i].file; f != nil {
				p.steps[i].win.s.joinChanges(f) // an earlier change may be its next step back
			}
		}
		s.notice = changeNotice(name, p.steps, p.stale)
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
	if n := len(unsaved); n > 0 {
		out += "; " + sentenceList(unsaved, 3) + pluralWord(n, " has unsaved edits and was not saved", " have unsaved edits and were not saved")
	}
	if len(stale) > 0 {
		out += "; " + staleWords(stale)
	}
	return out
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
	Name  string        `json:"name"`
	Files []journalFile `json:"files"`
}

// journalFile is one file of it: its text before, and what the change makes
// of it by its SHA-256, as the file itself has the text then.
type journalFile struct {
	Disk     string `json:"disk"`
	Before   string `json:"before"`
	Made     string `json:"made"`
	Prepared string `json:"prepared"` // where its new text waits for its place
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
	path      string
	set       *changeSet
	have, not []string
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
			cut.set = &changeSet{name: cmp.Or(j.Name, "A change across files")}
			for _, f := range j.Files {
				if strings.HasPrefix(filepath.Base(f.Prepared), preparedPrefix) {
					_ = os.Remove(f.Prepared)
				}
				name := filepath.Base(f.Disk)
				now, err := workspace.ReadPath(f.Disk)
				if err != nil || hex.EncodeToString(now.Version.Sum[:]) != f.Made {
					cut.not = append(cut.not, name)
					continue
				}
				cut.have = append(cut.have, name)
				cut.set.files = append(cut.set.files, &changedFile{disk: f.Disk, before: journalText(f.Before), after: textOf(now)})
			}
		}
		if len(cut.have) == 0 || len(cut.not) == 0 {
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

// recoverChanges tells of a change across files that Penne was writing
// when it stopped, some files with it and some without, and offers to take
// it back.
func (s *State) recoverChanges(fx flatte.Effects[State]) {
	store, root := s.localStore(), s.root
	if store == nil {
		return
	}
	flatte.Go(fx, "change.recover", func(context.Context) ([]cutShort, error) { return readCutShort(store.Folder()), nil },
		func(s *State, found []cutShort, _ error) {
			if len(found) == 0 || s.root != root {
				return
			}
			cut := found[0] // another waits for the next start
			s.shared().keepChange(cut.set)
			flatte.Alert(fx, "change.recover.ask", flatte.AlertDialog{
				Title: cut.set.name + " was cut short",
				Message: fmt.Sprintf("Penne stopped while making it: %s %s it, %s %s not.", sentenceList(cut.have, 6), pluralWord(len(cut.have), "has", "have"),
					sentenceList(cut.not, 6), pluralWord(len(cut.not), "does", "do")),
				Buttons: []string{"Take It Back", "Leave as It Is"},
			}, func(s *State, button int, err error) {
				if err != nil || button < 0 || s.root != root {
					return // asked again at the next start
				}
				_ = os.Remove(cut.path)
				if button == 0 {
					s.runChange("Undo "+cut.set.name, s.planChange(cut.set, false, nil, fx), fx)
				}
			})
		})
}
