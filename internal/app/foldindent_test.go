package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/editor"
)

// A file no grammar reads folds by its indentation, by its arrow and by
// the commands, at the tab stops the file has now.
func TestFoldsByIndentation(t *testing.T) {
	t.Parallel()
	d := foldApp(t, "notes.txt", "server:\n\tone\n    two\nend\n\nlast\n")
	s := d.State()
	f := s.currentFile()
	if frame := frameText(d.Frame()); !strings.Contains(frame, "▾ server:") || strings.Contains(frame, "▾ end") {
		t.Fatalf("arrows:\n%s", frame)
	}
	d.Send(flatte.MouseEvent{X: s.editorBody.X + s.chevronCol(s.gutterCols(f.doc.Lines())), Y: s.editorBody.Y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Settle()
	if frame := frameText(d.Frame()); !strings.Contains(frame, "▸ server: ⋯") || strings.Contains(frame, "two") || !strings.Contains(frame, "end") {
		t.Fatalf("folded by its arrow:\n%s", frame)
	}
	d.Send(flatte.MenuEvent{ID: mUnfoldAll})
	d.Send(flatte.MenuEvent{ID: mFoldAll})
	if !f.doc.Folded(1) || !f.doc.Folded(2) || f.doc.Folded(3) {
		t.Fatalf("Fold All: %v", f.doc.Folds())
	}
	d.Send(flatte.MenuEvent{ID: mUnfoldAll})

	// The tab is two columns: "two" is under "one" now.
	s.settings.cfg.Editor.TabWidth = 2
	s.tabsChanged()
	d.Send(flatte.MouseEvent{X: 1, Y: 1, Action: flatte.MouseMotion})
	parsed(t, d)
	if got := f.structure.folds; len(got) != 2 || got[1] != (editor.Fold{Start: 1, End: 2}) {
		t.Fatalf("at a tab of two columns: %v", got)
	}
}
