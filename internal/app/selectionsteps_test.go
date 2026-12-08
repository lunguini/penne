package app

import (
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
)

var (
	altUp   = flatte.KeyEvent{Key: flatte.KeyUp, Mod: flatte.ModAlt}
	altDown = flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModAlt}
)

// ⌥↑ steps the selection out through the word, its expression, the
// statement, the block and the function; ⌥↓ steps back in.
func TestExtendAndShrinkSelection(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	s.settings.cfg.Keymap.Preset = "intellij"
	s.resolveKeys()
	v := blockCommentDoc(t, d, "package p\n\nfunc add(a, b int) int {\n\tx := a + b\n\treturn x\n}\n")
	v.SetCursor(buffer.Pos{Line: 3, Col: 8}, false)
	d.Send(altUp)
	d.Settle()
	if got := v.SelectedText(); got != "a + b" {
		t.Fatalf("first step: %q", got)
	}
	if got := v.Cursor(); got != (buffer.Pos{Line: 3, Col: 11}) {
		t.Fatalf("cursor after the step: %+v", got)
	}
	d.Send(altUp)
	d.Settle()
	if got := v.SelectedText(); got != "x := a + b" {
		t.Fatalf("second step: %q", got)
	}
	d.Send(altDown)
	d.Settle()
	if got := v.SelectedText(); got != "a + b" {
		t.Fatalf("shrink: %q", got)
	}
	// Two presses while the first parse runs are two steps: the statement,
	// then its line with the indentation.
	d.Send(altUp)
	d.Send(altUp)
	waitFor(t, d, "two steps", func(s *State) bool { return s.currentFile().doc.SelectedText() == "\tx := a + b" })
	d.Send(altDown)
	d.Settle()
	if got := v.SelectedText(); got != "x := a + b" {
		t.Fatalf("shrink to the largest statement: %q", got)
	}
	// A caret moved meanwhile drops the step that was asked for.
	d.Send(altUp)
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 1}, false)
	d.Settle()
	if hasSelection(v) {
		t.Fatalf("a step landed after the caret moved: %q", v.SelectedText())
	}
	// A word shrinks to a caret at its end.
	v.SetCursor(buffer.Pos{Line: 3, Col: 6}, false)
	d.Send(altUp)
	d.Settle()
	if got := v.SelectedText(); got != "a" {
		t.Fatalf("a word: %q", got)
	}
	d.Send(altDown)
	d.Settle()
	if hasSelection(v) || v.Cursor() != (buffer.Pos{Line: 3, Col: 7}) {
		t.Fatalf("shrink from a word: %q, caret %+v", v.SelectedText(), v.Cursor())
	}
}

// Without a syntax tree the steps are the word, the line, the paragraph
// and the file; the whole file is as far as it goes.
func TestExtendSelectionInPlainLines(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt") // plain text: no syntax tree
	v := blockCommentDoc(t, d, "alpha beta\n\ngamma delta")
	v.SetCursor(buffer.Pos{Line: 2, Col: 8}, false)
	d.Send(flatte.MenuEvent{ID: mExtendSelection})
	d.Settle()
	if got := v.SelectedText(); got != "delta" {
		t.Fatalf("word: %q", got)
	}
	d.Send(flatte.MenuEvent{ID: mExtendSelection})
	d.Settle()
	if got := v.SelectedText(); got != "gamma delta" || v.Cursor() != (buffer.Pos{Line: 2, Col: 11}) {
		t.Fatalf("line: %q, caret %+v", got, v.Cursor())
	}
	d.Send(flatte.MenuEvent{ID: mExtendSelection})
	d.Settle()
	if got := v.SelectedText(); got != "alpha beta\n\ngamma delta" || v.Cursor() != (buffer.Pos{Line: 2, Col: 11}) {
		t.Fatalf("file: %q, caret %+v", got, v.Cursor())
	}
	d.Send(flatte.MenuEvent{ID: mExtendSelection})
	d.Settle()
	if got := v.SelectedText(); got != "alpha beta\n\ngamma delta" {
		t.Fatalf("past the file: %q", got)
	}
	d.Send(flatte.MenuEvent{ID: mShrinkSelection})
	d.Settle()
	if got := v.SelectedText(); got != "gamma delta" {
		t.Fatalf("shrink from the file: %q", got)
	}
}

// ⇧⌘↑ and ⇧⌘↓ move the statement the caret is in over its neighbour,
// with the caret; where there is none to move, the lines move.
func TestMoveStatement(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	s.settings.cfg.Keymap.Preset = "intellij"
	s.resolveKeys()
	down := flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModSuper | flatte.ModShift}
	v := blockCommentDoc(t, d, "package p\n\nfunc add(a, b int) int {\n\tx := a +\n\t\tb\n\treturn x\n}\n")
	v.SetCursor(buffer.Pos{Line: 4, Col: 2}, false) // in b: the two-line statement's last line
	d.Send(flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModSuper | flatte.ModShift})
	d.Settle()
	if got := v.Text().String(); got != "package p\n\nfunc add(a, b int) int {\n\treturn x\n\tx := a +\n\t\tb\n}\n" {
		t.Fatalf("statement down: %q", got)
	}
	if got := v.Cursor(); got != (buffer.Pos{Line: 5, Col: 2}) {
		t.Fatalf("caret after the move: %+v", got)
	}
	d.Send(cmdKey('z'))
	d.Settle()
	if got := v.Text().String(); got != "package p\n\nfunc add(a, b int) int {\n\tx := a +\n\t\tb\n\treturn x\n}\n" || v.Cursor() != (buffer.Pos{Line: 4, Col: 2}) {
		t.Fatalf("undo: %q, caret %+v", got, v.Cursor())
	}
	// At the end of its block a statement stays; a blank line moves as a line.
	v.SetCursor(buffer.Pos{Line: 5, Col: 3}, false)
	d.Send(down)
	d.Settle()
	if got := v.Text().String(); got != "package p\n\nfunc add(a, b int) int {\n\tx := a +\n\t\tb\n\treturn x\n}\n" {
		t.Fatalf("the last statement moved: %q", got)
	}
	v.SetCursor(buffer.Pos{Line: 1}, false)
	d.Send(down)
	d.Settle()
	if got := v.Text().String(); got != "package p\nfunc add(a, b int) int {\n\n\tx := a +\n\t\tb\n\treturn x\n}\n" {
		t.Fatalf("a blank line down: %q", got)
	}
	// The whole function, over the one after it.
	v = blockCommentDoc(t, d, "package p\n\nfunc a() {}\n\nfunc b() {}\n")
	v.SetCursor(buffer.Pos{Line: 2, Col: 1}, false)
	d.Send(down)
	d.Settle()
	if got := v.Text().String(); got != "package p\n\nfunc b() {}\n\nfunc a() {}\n" || v.Cursor() != (buffer.Pos{Line: 4, Col: 1}) {
		t.Fatalf("a function down: %q, caret %+v", got, v.Cursor())
	}
	// Without a grammar, the lines move.
	v = blockCommentDoc(t, d, "one\ntwo\n")
	v.SetCursor(buffer.Pos{Line: 1}, false)
	d.Send(flatte.KeyEvent{Key: flatte.KeyUp, Mod: flatte.ModSuper | flatte.ModShift})
	d.Settle()
	if got := v.Text().String(); got != "two\none\n" {
		t.Fatalf("plain lines up: %q", got)
	}
}
