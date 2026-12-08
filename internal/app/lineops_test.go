package app

import (
	"slices"
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
)

// IntelliJ's chords run the line operations in its keymap: ⌘D duplicates,
// ⌘⌫ deletes the line, ⌥⇧↓ and ⌥⇧↑ move it, ⌃⌘G selects every occurrence.
func TestIntelliJLineOperations(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	s.settings.cfg.Keymap.Preset = "intellij"
	s.resolveKeys()
	v := blockCommentDoc(t, d, "one\n  two\n\tthree\nlast\n")

	v.SetCursor(buffer.Pos{Line: 1, Col: 4}, false)
	d.Send(cmdKey('d'))
	d.Settle()
	if got := v.Text().String(); got != "one\n  two\n  two\n\tthree\nlast\n" || v.Cursor() != (buffer.Pos{Line: 1, Col: 4}) {
		t.Fatalf("⌘D: %q, caret %+v", got, v.Cursor())
	}
	d.Send(cmdKey('d'))
	d.Settle()
	if got := v.Text().String(); got != "one\n  two\n  two\n  two\n\tthree\nlast\n" {
		t.Fatalf("⌘D again: %q", got)
	}
	d.Send(cmdKey('z'))
	d.Send(cmdKey('z'))
	d.Settle()
	if got := v.Text().String(); got != "one\n  two\n\tthree\nlast\n" {
		t.Fatalf("undo: %q", got)
	}
	// A selection's text is copied after it, the selection on the original.
	v.Select(buffer.Pos{Line: 2, Col: 1}, buffer.Pos{Line: 2, Col: 4})
	d.Send(cmdKey('d'))
	d.Settle()
	if got := v.Text().String(); got != "one\n  two\n\tthrthree\nlast\n" || v.SelectedText() != "thr" || v.Cursor() != (buffer.Pos{Line: 2, Col: 4}) {
		t.Fatalf("⌘D on a selection: %q, selection %q, caret %+v", got, v.SelectedText(), v.Cursor())
	}
	d.Send(cmdKey('z'))
	d.Settle()
	// ⌘⌫: the line goes, the caret at the next line's first character.
	v.SetCursor(buffer.Pos{Line: 2, Col: 3}, false)
	d.Send(flatte.KeyEvent{Key: flatte.KeyBackspace, Mod: flatte.ModSuper})
	d.Settle()
	if got := v.Text().String(); got != "one\n  two\nlast\n" || v.Cursor() != (buffer.Pos{Line: 2}) {
		t.Fatalf("⌘⌫: %q, caret %+v", got, v.Cursor())
	}
	d.Send(cmdKey('z'))
	d.Settle()
	if got := v.Text().String(); got != "one\n  two\n\tthree\nlast\n" {
		t.Fatalf("undo ⌘⌫: %q", got)
	}
	// ⌥⇧↓ moves the line (its indentation with it) below the next one; ⌥⇧↑ back.
	v.SetCursor(buffer.Pos{Line: 1, Col: 3}, false)
	d.Send(flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModAlt | flatte.ModShift})
	d.Settle()
	if got := v.Text().String(); got != "one\n\tthree\n  two\nlast\n" || v.Cursor() != (buffer.Pos{Line: 2, Col: 3}) {
		t.Fatalf("⌥⇧↓: %q, caret %+v", got, v.Cursor())
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyUp, Mod: flatte.ModAlt | flatte.ModShift})
	d.Settle()
	if got := v.Text().String(); got != "one\n  two\n\tthree\nlast\n" || v.Cursor() != (buffer.Pos{Line: 1, Col: 3}) {
		t.Fatalf("⌥⇧↑: %q, caret %+v", got, v.Cursor())
	}
	// ⌃⌘G selects every occurrence of the word at the caret, the caret's own
	// selection the primary.
	v = blockCommentDoc(t, d, "one two\n  two\n\tthree\n")
	v.SetCursor(buffer.Pos{Line: 1, Col: 3}, false)
	d.Send(cmdKey('g', flatte.ModCtrl))
	d.Settle()
	sels, primary := v.Sels()
	if want := [][2]buffer.Pos{{{Col: 4}, {Col: 7}}, {{Line: 1, Col: 2}, {Line: 1, Col: 5}}}; !slices.Equal(rangesOf(sels), want) || primary != 1 {
		t.Fatalf("⌃⌘G: %+v (primary %d)", sels, primary)
	}
	typeText(d, "X")
	d.Settle()
	if got := v.Text().String(); got != "one X\n  X\n\tthree\n" {
		t.Fatalf("typing in every selection: %q", got)
	}
}

// Penne's own keymap has the operations on VS Code's chords: ⌥⇧↓ duplicates,
// ⇧⌘K deletes the line, ⌥↓ moves it down.
func TestPenneLineOperations(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	v := blockCommentDoc(t, d, "one\ntwo\n")
	v.SetCursor(buffer.Pos{Line: 1}, false)
	d.Send(flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModAlt | flatte.ModShift})
	d.Settle()
	if got := v.Text().String(); got != "one\ntwo\ntwo\n" {
		t.Fatalf("⌥⇧↓: %q", got)
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'k', Mod: flatte.ModSuper | flatte.ModShift})
	d.Settle()
	if got := v.Text().String(); got != "one\ntwo\n" {
		t.Fatalf("⇧⌘K: %q", got)
	}
	v.SetCursor(buffer.Pos{}, false)
	d.Send(flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModAlt})
	d.Settle()
	if got := v.Text().String(); got != "two\none\n" {
		t.Fatalf("⌥↓: %q", got)
	}
	if s.lookup(flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModAlt}, inEditor) != mMoveLineDown {
		t.Fatal("⌥↓ is not Move Line Down in Penne's keymap")
	}
}

// An ⌥-drag over the code selects a column: a caret on every line between,
// each between the two columns; an ⌥-click still adds one caret.
func TestOptionDragSelectsAColumn(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	v := blockCommentDoc(t, d, "alpha\nbeta\ngamma\ndelta\n")
	body := s.editorBody
	g := gutterWidth(v.Lines())
	at := func(x, y int, action flatte.MouseAction) flatte.MouseEvent {
		return flatte.MouseEvent{X: body.X + g + x, Y: body.Y + y, Button: flatte.MouseLeft, Action: action, Mod: flatte.ModAlt}
	}
	d.Send(at(1, 0, flatte.MousePress))
	d.Send(at(3, 2, flatte.MouseMotion))
	d.Send(at(3, 2, flatte.MouseRelease))
	d.Settle()
	want := [][2]buffer.Pos{{{Col: 1}, {Col: 3}}, {{Line: 1, Col: 1}, {Line: 1, Col: 3}}, {{Line: 2, Col: 1}, {Line: 2, Col: 3}}}
	if sels, primary := v.Sels(); !slices.Equal(rangesOf(sels), want) || primary != 2 {
		t.Fatalf("column drag: %+v (primary %d)", sels, primary)
	}
	typeText(d, "X")
	d.Settle()
	if got := v.Text().String(); got != "aXha\nbXa\ngXma\ndelta\n" {
		t.Fatalf("typing in the column: %q", got)
	}
	// Backwards too: up and to the left of where it began.
	v = blockCommentDoc(t, d, "alpha\nbeta\ngamma\ndelta\n")
	d.Send(at(4, 2, flatte.MousePress))
	d.Send(at(1, 0, flatte.MouseMotion))
	d.Settle()
	// The row the drag ends on is the primary, its cursor where the pointer is.
	if sels, primary := v.Sels(); len(sels) != 3 || primary != 0 || sels[0].Cursor != (buffer.Pos{Col: 1}) || sels[0].Anchor != (buffer.Pos{Col: 4}) || sels[2].Cursor != (buffer.Pos{Line: 2, Col: 4}) {
		t.Fatalf("column drag backwards: %+v (primary %d)", sels, primary)
	}
	d.Send(at(1, 0, flatte.MouseRelease))
	// A press with ⌥ that does not move adds a caret, as before.
	d.Send(at(2, 3, flatte.MousePress))
	d.Send(at(2, 3, flatte.MouseRelease))
	d.Settle()
	if sels, _ := v.Sels(); len(sels) != 4 || sels[3].Anchor != (buffer.Pos{Line: 3, Col: 2}) || sels[3].Cursor != (buffer.Pos{Line: 3, Col: 2}) {
		t.Fatalf("⌥-click after the drag: %+v", sels)
	}
}

// rangesOf is the selections' ordered ranges.
func rangesOf(sels []editor.Sel) [][2]buffer.Pos {
	out := make([][2]buffer.Pos, len(sels))
	for i, sel := range sels {
		out[i][0], out[i][1] = sel.Range()
	}
	return out
}
