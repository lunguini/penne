package app

import (
	"fmt"
	"path/filepath"
	"slices"

	"github.com/lunguini/penne/internal/buffer"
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
}

// diskWritten is a file editOnDisk saved: its text before and now, and
// what it was saved as.
type diskWritten struct {
	disk         string
	before, text buffer.Text
	stamp        workspace.FileStamp
	saved        workspace.Saved
}

// stagedEdit is a diskEdit read and made, not yet saved.
type stagedEdit struct {
	disk string
	text buffer.Text
	file workspace.File
}

// editOnDisk makes edits under the file system lock: each file is read
// and changed first, so one that cannot be leaves every file as it was;
// then they are saved in order. When a save fails those saved before it
// are put back, and written is the ones that could not be (all of the
// files without an error). keep (when set) hears each file's text before
// it is saved, for the local history (s.keepBefore).
func editOnDisk(edits []diskEdit, savePath func(string, string, workspace.Version, workspace.FileTarget) (workspace.Saved, error), keep func(string, buffer.Text)) ([]diskWritten, error) {
	return editOnDiskAfter(edits, savePath, keep, nil)
}

// editOnDiskAfter is editOnDisk; ready (when set) hears what is about to
// be saved, and stops it with an error.
func editOnDiskAfter(edits []diskEdit, savePath func(string, string, workspace.Version, workspace.FileTarget) (workspace.Saved, error),
	keep func(string, buffer.Text), ready func([]stagedEdit) error) ([]diskWritten, error) {
	return withFileSystemLock(func() ([]diskWritten, error) {
		named := func(disk string, err error) error { // which of several files it was
			if len(edits) < 2 {
				return err
			}
			return fmt.Errorf("%s: %w", filepath.Base(disk), err)
		}
		staged := make([]stagedEdit, 0, len(edits))
		for _, c := range edits {
			if c.check != nil {
				if err := c.check(); err != nil {
					return nil, err
				}
			}
			file, err := workspace.ReadPath(c.disk)
			if err != nil {
				return nil, err
			}
			if c.expected {
				if file.Target != c.expectedTarget {
					return nil, fmt.Errorf("%s: %w", filepath.Base(c.disk), workspace.ErrMoved)
				}
				if !file.Version.Same(c.expectedVersion) {
					return nil, fmt.Errorf("%s: %w", filepath.Base(c.disk), workspace.ErrChangedOnDisk)
				}
			}
			text, err := c.change(textOf(file))
			if err != nil {
				return nil, err
			}
			staged = append(staged, stagedEdit{disk: c.disk, text: text, file: file})
		}
		if ready != nil {
			if err := ready(staged); err != nil {
				return nil, err
			}
		}
		written := make([]diskWritten, 0, len(staged))
		for _, st := range staged {
			if keep != nil {
				keep(st.disk, textOf(st.file))
			}
			saved, err := savePath(st.disk, st.text.FileString(), st.file.Version, st.file.Target)
			if err != nil {
				return slices.DeleteFunc(written, func(w diskWritten) bool {
					_, err := savePath(w.disk, w.before.FileString(), w.saved.Version, w.saved.Target)
					return err == nil
				}), named(st.disk, err)
			}
			written = append(written, diskWritten{disk: st.disk, before: textOf(st.file), text: st.text, stamp: workspace.StatFile(st.disk), saved: saved})
		}
		return written, nil
	})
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
