package app

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/workspace"
)

// Editing files no tab has, on disk: a language server's workspace edit
// (quick fixes) and Replace in Files both go through editOnDisk, under the
// file system lock that saves and tree operations hold.

// diskEdit is one file's edit on disk: check (when set) refuses it before
// it is read; change makes its new text from the text read, keeping its
// line endings, or refuses it with an error.
type diskEdit struct {
	disk            string
	check           func() error
	change          func(buffer.Text) (buffer.Text, error)
	expected        bool
	expectedVersion workspace.Version
	expectedTarget  workspace.FileTarget
	optional        bool // a file changed since it was looked at (staleEdit) is left out, and the others are made
	readOnlyOK      bool // the user let Penne write it though it is read-only
	inPlace         bool // written into the very file (workspace.SaveInPlace): a command waits for it
}

// diskWritten is a file editOnDisk saved: its text before and now, and
// what it was saved as.
type diskWritten struct {
	disk         string
	before, text buffer.Text
	stamp        workspace.FileStamp
	saved        workspace.Saved
	inPlace      bool
	at           time.Time
	hunks        editor.Hunks // what became of its lines, when asked for (changeWrite.follow)
}

// stagedEdit is a diskEdit read and made, not yet saved.
type stagedEdit struct {
	diskEdit
	before buffer.Text
	text   buffer.Text
	file   workspace.File
	tmp    string   // where its new text is prepared, beside it
	also   []string // other paths to the same file (links), with the same edit
}

// diskWriter is how edits on disk are saved.
type diskWriter struct {
	inPlace savePathFunc // workspace.SaveInPlace, for the files a command waits for
	now     func() time.Time
	save    savePathFunc                                      // a file by itself
	place   func(*workspace.Pending) (workspace.Saved, error) // one of several, prepared
	// ready (when set) hears what is about to be saved, all of it read and
	// changed and none written, and stops it with an error.
	ready func([]stagedEdit) error
}

// editOnDisk makes edit under the file system lock: the file is read and
// changed, then saved with savePath. keep (when set) hears its text before
// that, for the local history (s.keepBefore). A read-only file is refused
// with errAskFirst until edit says readOnlyOK (askFirst asks). Several files
// are a change across files (runSteps).
func editOnDisk(edit diskEdit, savePath savePathFunc, keep func(string, buffer.Text)) (diskWritten, error) {
	w := diskWriter{save: savePath, now: time.Now}
	w.ready = func(staged []stagedEdit) error {
		if st := staged[0]; st.file.Version.ReadOnly() && !st.readOnlyOK {
			return errAskFirst{readOnly: []string{st.disk}}
		}
		if keep != nil {
			keep(staged[0].disk, staged[0].before)
		}
		return nil
	}
	written, err := w.edit([]diskEdit{edit})
	if err != nil {
		return diskWritten{}, err
	}
	return written[0], nil
}

// edit makes edits. When one cannot be saved, those saved before it are put
// back, and written is the ones that could not be (all of the files without
// an error).
func (w diskWriter) edit(edits []diskEdit) ([]diskWritten, error) {
	return withFileSystemLock(func() ([]diskWritten, error) {
		staged, err := stageEdits(edits)
		if err != nil || len(staged) == 0 {
			return nil, err
		}
		if w.ready != nil {
			if err := w.ready(staged); err != nil {
				return nil, err
			}
		}
		if len(staged) == 1 {
			saved, err := w.saveStaged(staged[0], staged[0].text, staged[0].file.Version, staged[0].file.Target)
			if err != nil {
				return nil, saveReason(err)
			}
			return staged[0].written(saved, w.now()), nil
		}
		return w.together(staged)
	})
}

// saveStaged saves text as st's file by itself.
func (w diskWriter) saveStaged(st stagedEdit, text buffer.Text, was workspace.Version, target workspace.FileTarget) (workspace.Saved, error) {
	if st.inPlace {
		return w.inPlace(st.disk, text.FileString(), was, target)
	}
	return w.save(st.disk, text.FileString(), was, target)
}

// together saves several files: the new text of every one is written beside
// it first, so a full disk or a folder that cannot be written stops it with
// no file changed; then each is renamed into its place. Those written in
// place cannot be prepared, so they go before any rename.
func (w diskWriter) together(staged []stagedEdit) ([]diskWritten, error) {
	slices.SortStableFunc(staged, func(a, b stagedEdit) int {
		switch {
		case a.inPlace == b.inPlace:
			return 0
		case a.inPlace:
			return -1
		}
		return 1
	})
	prepared := make([]*workspace.Pending, 0, len(staged))
	discard := func() {
		for _, p := range prepared {
			if p != nil {
				p.Discard()
			}
		}
	}
	for _, st := range staged {
		if st.inPlace {
			prepared = append(prepared, nil)
			continue
		}
		p, err := workspace.Prepare(st.disk, st.text.FileString(), st.file.Version, st.file.Target, st.tmp)
		if err != nil {
			discard()
			return nil, namedError(st.disk, err)
		}
		prepared = append(prepared, p)
	}
	if err := workspace.Settle(slices.DeleteFunc(slices.Clone(prepared), func(p *workspace.Pending) bool { return p == nil })); err != nil {
		discard()
		return nil, saveReason(err)
	}
	written, placed := make([]diskWritten, 0, len(staged)), make([]workspace.Saved, 0, len(staged))
	for i, st := range staged {
		var saved workspace.Saved
		var err error
		if st.inPlace {
			saved, err = w.saveStaged(st, st.text, st.file.Version, st.file.Target)
		} else {
			saved, err = w.place(prepared[i])
		}
		if err != nil {
			discard() // the placed ones have nothing left there; the rest give their room back
			var stuck []diskWritten
			for j, saved := range placed {
				if _, err := w.saveStaged(staged[j], staged[j].before, saved.Version, saved.Target); err != nil {
					stuck = append(stuck, staged[j].written(saved, w.now())...)
				}
			}
			return stuck, namedError(st.disk, err)
		}
		placed = append(placed, saved)
		written = append(written, st.written(saved, w.now())...)
	}
	return written, nil
}

// stageEdits reads and changes the files of edits. Two paths that lead to
// one file (a link) are one edit when they make the same text of it.
func stageEdits(edits []diskEdit) ([]stagedEdit, error) {
	staged := make([]stagedEdit, 0, len(edits))
	at := map[workspace.FileTarget]int{}
	tag := make([]byte, 4)
	_, _ = rand.Read(tag)
	for i, c := range edits {
		file, before, text, err := c.make()
		if err != nil && c.optional && staleEdit(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if j, ok := at[file.Target]; ok {
			if _, _, _, same := buffer.Diff(staged[j].text, text); !same {
				return nil, fmt.Errorf("%s and %s are the same file", filepath.Base(staged[j].disk), filepath.Base(c.disk))
			}
			staged[j].also = append(staged[j].also, c.disk)
			staged[j].inPlace = staged[j].inPlace || c.inPlace
			continue
		}
		at[file.Target] = len(staged)
		staged = append(staged, stagedEdit{diskEdit: c, before: before, text: text, file: file, tmp: file.Target.Beside(fmt.Sprintf("%s%x-%d", preparedPrefix, tag, i))})
	}
	return staged, nil
}

// make reads c's file and makes its new text.
func (c diskEdit) make() (file workspace.File, before, text buffer.Text, err error) {
	if c.check != nil {
		if err := c.check(); err != nil {
			return file, before, text, err
		}
	}
	if file, err = workspace.ReadPath(c.disk); err != nil {
		return file, before, text, saveReason(err)
	}
	if c.expected && file.Target != c.expectedTarget {
		return file, before, text, namedError(c.disk, workspace.ErrMoved)
	}
	if c.expected && !file.Version.Same(c.expectedVersion) {
		return file, before, text, namedError(c.disk, workspace.ErrChangedOnDisk)
	}
	before = textOf(file)
	text, err = c.change(before)
	return file, before, text, err
}

// staleEdit reports an edit refused because its file is not what it was
// made for any more.
func staleEdit(err error) bool {
	for _, stale := range []error{errChangedSince, workspace.ErrChangedOnDisk, workspace.ErrMoved, errPathMoved, fs.ErrNotExist} {
		if errors.Is(err, stale) {
			return true
		}
	}
	return false
}

// preparedPrefix starts the name of a file's new text until it is in its
// place.
const preparedPrefix = ".penne-change-"

// written is st saved, by each path that leads to it.
func (st stagedEdit) written(saved workspace.Saved, at time.Time) []diskWritten {
	d := diskWritten{disk: st.disk, before: st.before, text: st.text, stamp: workspace.StatFile(st.disk), saved: saved, inPlace: st.inPlace, at: at}
	out := []diskWritten{d}
	for _, disk := range st.also {
		d.disk = disk
		out = append(out, d)
	}
	return out
}

// namedError is err with which of several files it was.
func namedError(disk string, err error) error {
	return fmt.Errorf("%s: %w", filepath.Base(disk), saveReason(err))
}

// saveReason is what went wrong with a file without the call and the
// temporary name it was found with: "permission denied".
func saveReason(err error) error {
	var p *fs.PathError
	if errors.As(err, &p) && strings.Contains(filepath.Base(p.Path), ".penne-") {
		return p.Err
	}
	var l *os.LinkError
	if errors.As(err, &l) && strings.Contains(filepath.Base(l.Old), ".penne-") {
		return l.Err
	}
	return err
}

// textOf is a file read as the editor holds its text.
func textOf(f workspace.File) buffer.Text {
	return buffer.NewFile(f.Lines, f.CRLF, f.FinalNewline, f.AlternateEndings)
}

// lspDiskEdit is a language server's edits to the file at disk.
func lspDiskEdit(disk string, edits []lsp.TextEdit) diskEdit {
	return diskEdit{disk: disk, change: func(text buffer.Text) (buffer.Text, error) {
		return applyTextEdits(text, edits), nil
	}}
}

// applyTextEdits is text with LSP edits made, last first so the earlier
// positions hold (edits at one point go in their order).
func applyTextEdits(text buffer.Text, edits []lsp.TextEdit) buffer.Text {
	type rep struct {
		from, to buffer.Pos
		s        string
	}
	reps := make([]rep, len(edits))
	for i, e := range edits {
		reps[i] = rep{lsp.TextPos(text, e.Range.Start), lsp.TextPos(text, e.Range.End), e.NewText}
	}
	slices.SortStableFunc(reps, func(a, b rep) int {
		switch {
		case a.from.Less(b.from):
			return -1
		case b.from.Less(a.from):
			return 1
		}
		return 0
	})
	for i := len(reps) - 1; i >= 0; i-- {
		text, _ = text.Replace(reps[i].from, reps[i].to, reps[i].s)
	}
	return text
}
