package app

import (
	"path/filepath"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
)

// choose right-clicks line, column col of the pane's code at body, and
// picks the item.
func choose(t *testing.T, d *flatest.Driver[State], target string, x, y int, id string) {
	t.Helper()
	n := -1
	k := 0
	for _, it := range ContextMenu(d.State(), target) {
		if it.Separator || it.Disabled {
			continue
		}
		if it.ID == id {
			n = k
		}
		k++
	}
	if n < 0 {
		t.Fatalf("no %s for %q", id, target)
	}
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseRight, Action: flatte.MousePress})
	for range n {
		d.Send(key(flatte.KeyDown))
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
}

func TestEditorContextMenu(t *testing.T) {
	withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "one two\nthree\nfour\n", "b.txt": "bee\n"})
	d := launch(t, root)
	d.Resize(140, 40)
	openAll(t, d, "a.txt")
	s := d.State()
	if got := ContextMenu(s, idTreePane); got != nil {
		t.Errorf("a menu off the editor: %+v", got)
	}
	g := gutterWidth(s.file.doc.Lines())
	b := s.editorBody

	// Away from any selection, the caret goes where the menu was opened.
	choose(t, d, idEditorBody, b.X+g+2, b.Y+1, mCut)
	if s.file.doc.Line(1) != "four" || s.file.doc.Line(0) != "one two" {
		t.Fatalf("cut where clicked: %q %q", s.file.doc.Line(0), s.file.doc.Line(1))
	}
	// Inside a selection, the selection stays.
	s.file.doc.SetSels([]editor.Sel{{Anchor: buffer.Pos{}, Cursor: buffer.Pos{Col: 4}}}, 0)
	choose(t, d, idEditorBody, b.X+g+1, b.Y, mCut)
	if s.file.doc.Line(0) != "two" {
		t.Fatalf("cut the selection: %q", s.file.doc.Line(0))
	}
	// Select All does not move the place first; Escape leaves all as it is.
	choose(t, d, idEditorBody, b.X+g, b.Y, mSelectAll)
	if got := s.file.doc.SelectedText(); got != "two\nfour" && got != "two\nfour\n" {
		t.Fatalf("select all: %q", got)
	}
	s.file.doc.SetCursor(buffer.Pos{}, false)
	d.Send(flatte.MouseEvent{X: b.X + g, Y: b.Y + 1, Button: flatte.MouseRight, Action: flatte.MousePress})
	d.Send(key(flatte.KeyEscape))
	if s.file.doc.Cursor() != (buffer.Pos{}) {
		t.Errorf("a dismissed menu moved the caret to %v", s.file.doc.Cursor())
	}

	// On an inactive pane it acts in that pane.
	d.Send(cmdChord('\\'))
	d.Settle()
	openAll(t, d, "b.txt")
	if s.pane != 1 {
		t.Fatalf("pane %d", s.pane)
	}
	b0 := s.paneBodies[0]
	choose(t, d, paneID(0)+idEditorBody, b0.X+g, b0.Y+1, mSplitDown)
	if s.file.path != "a.txt" || len(s.panes) != 3 {
		t.Fatalf("split down in the clicked pane: %q, %d panes", s.file.path, len(s.panes))
	}

	// The find bar does not take what was chosen on the code.
	s.activatePane(1)
	d.Settle()
	d.Send(cmdChord('f'))
	d.Settle()
	b = s.editorBody
	choose(t, d, idEditorBody, b.X+g+1, b.Y, mSelectAll)
	if s.file.doc.SelectedText() != "bee" && s.file.doc.SelectedText() != "bee\n" {
		t.Fatalf("select all with the find bar open: %q", s.file.doc.SelectedText())
	}
}

func TestEditorContextMenuOnADiff(t *testing.T) {
	d := openWorkspace(t, gitWorkspace(t, map[string]string{"a.txt": "a\n"}, map[string]string{"a.txt": "b\n"}), 140)
	openForDiff(t, d, "a.txt")
	s := d.State()
	ids := map[string]bool{}
	for _, it := range ContextMenu(s, idEditorBody) {
		ids[it.ID] = true
	}
	if !ids[mNextChange] || !ids[mPrevChange] || !ids[mShowChanges] || ids[mCut] || ids[mPaste] {
		t.Fatalf("diff menu: %v", ids)
	}
}

func TestContextPath(t *testing.T) {
	s := New(t.TempDir())
	for in, want := range map[string]string{"a/b.go": filepath.Join(s.rootAbs(), "a/b.go"), "/x/y": "/x/y", diffTab(diffKey("a/b.go", "HEAD")): filepath.Join(s.rootAbs(), "a/b.go")} {
		if got := s.copyPath(in); got != want {
			t.Errorf("copyPath(%q) = %q, want %q", in, got, want)
		}
	}
}
