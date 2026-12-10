package app

import (
	"fmt"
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

// diskWritten is a file editOnDisk saved: its new text and stamp.
type diskWritten struct {
	disk  string
	text  buffer.Text
	stamp workspace.FileStamp
}

// stagedEdit is a diskEdit read and made, not yet saved.
type stagedEdit struct {
	disk string
	text buffer.Text
	file workspace.File
}

// editOnDisk makes edits under the file system lock: each file is read
// and changed first, so one that cannot be leaves every file as it was;
// then they are saved in order. A save that fails stops there; written
// says which were saved before it (all of them without an error). keep
// (when set) hears each file's text before it is saved, for the local
// history (s.keepBefore).
func editOnDisk(edits []diskEdit, savePath func(string, string, workspace.Version, workspace.FileTarget) (workspace.Saved, error), keep func(string, buffer.Text)) ([]diskWritten, error) {
	return withFileSystemLock(func() ([]diskWritten, error) {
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
					return nil, fmt.Errorf("%s: %w", c.disk, workspace.ErrMoved)
				}
				if !file.Version.Same(c.expectedVersion) {
					return nil, fmt.Errorf("%s: %w", c.disk, workspace.ErrChangedOnDisk)
				}
			}
			text, err := c.change(buffer.NewFile(file.Lines, file.CRLF, file.FinalNewline, file.AlternateEndings))
			if err != nil {
				return nil, err
			}
			staged = append(staged, stagedEdit{disk: c.disk, text: text, file: file})
		}
		written := make([]diskWritten, 0, len(staged))
		for _, st := range staged {
			if keep != nil {
				keep(st.disk, buffer.NewFile(st.file.Lines, st.file.CRLF, st.file.FinalNewline, st.file.AlternateEndings))
			}
			if _, err := savePath(st.disk, st.text.FileString(), st.file.Version, st.file.Target); err != nil {
				return written, err
			}
			written = append(written, diskWritten{disk: st.disk, text: st.text, stamp: workspace.StatFile(st.disk)})
		}
		return written, nil
	})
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
