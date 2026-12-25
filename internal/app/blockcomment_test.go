package app

import (
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
)

func blockCommentDoc(t *testing.T, d *flatest.Driver[State], text string) *editor.View {
	t.Helper()
	s := d.State()
	f := s.currentFile().openFile
	f.doc = editor.New(buffer.FromString(text))
	f.doc.SetTabs(editor.Tabs(s.settings.cfg.Editor.Tabs()))
	s.ensureViewsForFile(f)
	return s.currentFile().doc
}

func blockComment(d *flatest.Driver[State]) {
	d.Send(flatte.MenuEvent{ID: mBlockComment})
	d.Settle()
}

// ⌥⌘/ wraps a selection in the block comment, and takes the delimiters
// off what they hold; each is one undo step.
func TestToggleBlockCommentAroundASelection(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	v := blockCommentDoc(t, d, "alpha beta\ngamma\n")
	v.Select(buffer.Pos{Line: 0, Col: 6}, buffer.Pos{Line: 0, Col: 11})
	blockComment(d)
	if got := v.Text().String(); got != "alpha /* beta */\ngamma\n" {
		t.Fatalf("wrapped: %q", got)
	}
	if got := v.SelectedText(); got != "beta" {
		t.Fatalf("selection after wrapping = %q", got)
	}
	blockComment(d)
	if got := v.Text().String(); got != "alpha beta\ngamma\n" || v.SelectedText() != "beta" {
		t.Fatalf("unwrapped: %q, selection %q", got, v.SelectedText())
	}
	d.Send(cmdKey('z'))
	if got := v.Text().String(); got != "alpha /* beta */\ngamma\n" {
		t.Fatalf("undo of the unwrapping = %q", got)
	}
	d.Send(cmdKey('z'))
	if got := v.Text().String(); got != "alpha beta\ngamma\n" {
		t.Fatalf("undo of the wrapping = %q", got)
	}
	if !hasSelection(v) {
		t.Fatal("undo lost the selection")
	}
	// A multi-line selection too.
	v.Select(buffer.Pos{Line: 0, Col: 6}, buffer.Pos{Line: 1, Col: 5})
	blockComment(d)
	if got := v.Text().String(); got != "alpha /* beta\ngamma */\n" {
		t.Fatalf("wrapped over lines: %q", got)
	}
	blockComment(d)
	if got := v.Text().String(); got != "alpha beta\ngamma\n" {
		t.Fatalf("unwrapped over lines: %q", got)
	}
}

// Two selections on one line each get a comment and keep what they held.
func TestBlockCommentTwoSelectionsOnALine(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	v := blockCommentDoc(t, d, "ab cd ef\n")
	v.SetSels([]editor.Sel{
		{Anchor: buffer.Pos{Col: 0}, Cursor: buffer.Pos{Col: 2}},
		{Anchor: buffer.Pos{Col: 5}, Cursor: buffer.Pos{Col: 3}}, // backwards
		{Anchor: buffer.Pos{Col: 8}, Cursor: buffer.Pos{Col: 8}},
	}, 1)
	blockComment(d)
	if got := v.Text().String(); got != "/* ab */ /* cd */ ef/**/\n" {
		t.Fatalf("wrapped: %q", got)
	}
	sels, primary := v.Sels()
	want := []editor.Sel{
		{Anchor: buffer.Pos{Col: 3}, Cursor: buffer.Pos{Col: 5}},
		{Anchor: buffer.Pos{Col: 14}, Cursor: buffer.Pos{Col: 12}},
		{Anchor: buffer.Pos{Col: 22}, Cursor: buffer.Pos{Col: 22}},
	}
	if primary != 1 || len(sels) != 3 {
		t.Fatalf("selections %+v primary %d", sels, primary)
	}
	for i := range want {
		if sels[i].Anchor != want[i].Anchor || sels[i].Cursor != want[i].Cursor {
			t.Fatalf("selection %d = %+v, want %+v", i, sels[i], want[i])
		}
	}
}

// A caret inside a comment loses its delimiters; a bare one opens an
// empty comment around itself.
func TestToggleBlockCommentAtACaret(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	v := blockCommentDoc(t, d, "x /* one\ntwo */ y\nz\n")
	v.SetCursor(buffer.Pos{Line: 1, Col: 1}, false)
	blockComment(d)
	if got := v.Text().String(); got != "x one\ntwo y\nz\n" {
		t.Fatalf("caret in a comment: %q", got)
	}
	if got := v.Cursor(); got != (buffer.Pos{Line: 1, Col: 1}) {
		t.Fatalf("caret = %+v", got)
	}
	d.Send(cmdKey('z'))
	if got := v.Text().String(); got != "x /* one\ntwo */ y\nz\n" {
		t.Fatalf("undo = %q", got)
	}
	v = blockCommentDoc(t, d, "ab\ncd\n")
	v.SetCursor(buffer.Pos{Line: 0, Col: 2}, false)
	blockComment(d)
	if got := v.Text().String(); got != "ab/**/\ncd\n" {
		t.Fatalf("empty comment: %q", got)
	}
	if got := v.Cursor(); got != (buffer.Pos{Line: 0, Col: 4}) {
		t.Fatalf("caret after an empty comment = %+v, want inside it", got)
	}
	// With a selection inside a comment, the selection is wrapped again.
	v = blockCommentDoc(t, d, "/* one two */\n")
	v.Select(buffer.Pos{Line: 0, Col: 3}, buffer.Pos{Line: 0, Col: 6})
	blockComment(d)
	if got := v.Text().String(); got != "/* /* one */ two */\n" {
		t.Fatalf("selection inside a comment: %q", got)
	}
}

// A language without block comments says so; elsewhere the terminal's
// ⌃⌥/ runs it.
func TestBlockCommentNeedsASyntax(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "docs/notes.md")
	s := d.State()
	s.currentFile().lang = "python"
	if s.canEditMenu(mBlockComment) {
		t.Fatal("Python can toggle a block comment")
	}
	s.toggleBlockComment(flatte.Effects[State]{})
	if s.notice != "No block comment syntax for python." {
		t.Fatalf("notice %q", s.notice)
	}
	d, _ = editing(t, "cmd/demo/main.go")
	v := blockCommentDoc(t, d, "ab cd\n")
	v.Select(buffer.Pos{Line: 0}, buffer.Pos{Line: 0, Col: 2})
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: '_', Mod: flatte.ModCtrl | flatte.ModAlt})
	d.Settle()
	if got := v.Text().String(); got != "/* ab */ cd\n" {
		t.Fatalf("⌃⌥/ in a terminal: %q", got)
	}
}
