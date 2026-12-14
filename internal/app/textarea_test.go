package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
)

func mods(k flatte.Key, mod flatte.Mod) flatte.KeyEvent { return flatte.KeyEvent{Key: k, Mod: mod} }

// The commit message is a native text area: rows, words, undo, the
// pointer and its menu, all through what is shown.
func TestCommitMessageEditsNatively(t *testing.T) {
	t.Parallel()
	root := commitRepo(t, map[string]string{"a.txt": "one\n"}, map[string]string{"a.txt": "two\n"})
	d := launch(t, root)
	openCommitPane(t, d)
	s := d.State()
	c := &s.commit
	if !s.commitTyping() {
		t.Fatal("the message does not have the keyboard")
	}
	typeText(d, "fix the parser")
	d.Send(key(flatte.KeyEnter))
	typeText(d, "body")
	if got := c.msg.Value(); got != "fix the parser\nbody" {
		t.Fatalf("typed %q", got)
	}
	d.Send(mods(flatte.KeyLeft, flatte.ModAlt|flatte.ModShift))
	if got := c.msg.SelectedText(); got != "body" {
		t.Fatalf("⌥⇧← selected %q", got)
	}
	d.Send(mods(flatte.KeyUp, flatte.ModSuper))
	if c.msg.Row() != 0 || c.msg.Col() != 0 {
		t.Fatalf("⌘↑ left the caret at %d:%d", c.msg.Row(), c.msg.Col())
	}
	d.Send(mods(flatte.KeyDown, flatte.ModShift))
	if got := c.msg.SelectedText(); got != "fix the parser\n" {
		t.Fatalf("⇧↓ selected %q", got)
	}
	d.Send(mods(flatte.KeyDown, flatte.ModSuper))
	typeText(d, "!")
	d.Send(cmdChord('z'))
	if got := c.msg.Value(); !strings.HasPrefix(got, "fix the parser\n") || strings.HasSuffix(got, "!") {
		t.Fatalf("⌘Z after typing left %q", got)
	}
	d.Send(cmdChord('z', flatte.ModShift))
	if got := c.msg.Value(); got != "fix the parser\nbody!" {
		t.Fatalf("⇧⌘Z left %q", got)
	}

	// A double click selects the word under it.
	clickText(t, d, "parser", 0, 0, flatte.MouseLeft, 2)
	if got := c.msg.SelectedText(); got != "parser" {
		t.Fatalf("double click selected %q", got)
	}
	// A drag that leaves the message keeps selecting, to its release.
	x, y := textPos(t, d, "fix", 0, 0, 0)
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: 1})
	d.Send(flatte.MouseEvent{X: x + 4, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	if got := c.msg.SelectedText(); got != "fix " {
		t.Fatalf("drag selected %q", got)
	}
	d.Send(flatte.MouseEvent{X: x + 4, Y: s.frameH - 1, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Send(flatte.MouseEvent{X: x + 4, Y: s.frameH - 1, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	if got := c.msg.SelectedText(); !strings.HasPrefix(got, "fix the parser\n") {
		t.Fatalf("a drag out of the message selected %q", got)
	}
	selected := c.msg.SelectedText()
	d.Send(flatte.MouseEvent{X: x, Y: y, Action: flatte.MouseMotion})
	d.Send(flatte.MouseEvent{X: x + 1, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	if got := c.msg.SelectedText(); got != selected {
		t.Fatalf("motion after the release selected %q", got)
	}

	// Its menu is a text area's; a choice gives it the keyboard.
	d.Send(key(flatte.KeyEscape))
	if s.commitTyping() {
		t.Fatal("Esc kept the message")
	}
	if got := labels(s, idCommitMessage); !slices.Contains(got, "Undo") || !slices.Contains(got, "Select All") {
		t.Fatalf("menu %v", got)
	}
	d.Send(flatte.MenuEvent{ID: flatui.EditSelectAll, Target: idCommitMessage})
	if !s.commitTyping() || c.msg.SelectedText() != c.msg.Value() {
		t.Fatalf("Select All: typing %v, selected %q", s.commitTyping(), c.msg.SelectedText())
	}
	// Edit ▸ Undo undoes in it.
	typeText(d, "x")
	d.Send(flatte.MenuEvent{ID: mUndo})
	if got := c.msg.Value(); got != "fix the parser\nbody!" {
		t.Fatalf("Edit ▸ Undo left %q", got)
	}
	// A paste lands in it, undoably.
	d.Send(cmdChord('v'))
	d.Send(flatte.ClipboardEvent{Text: "pasted"})
	d.Send(cmdChord('z'))
	if got := c.msg.Value(); got != "fix the parser\nbody!" {
		t.Fatalf("undo of a paste left %q", got)
	}
}

// A merge's hand-written result edits as a text area: ↩ breaks the line,
// Tab is a tab, ⌘Z undoes, ⌘↩ applies.
func TestMergeEditTextEditsNatively(t *testing.T) {
	t.Parallel()
	d := launch(t, conflictRepo(t, "merge"))
	d.Resize(170, 50)
	mv := openConflict(t, d)
	clickTarget(t, d, idMergeEdit)
	if mv.edit.Value() == "" {
		t.Fatal("the edit box did not open")
	}
	before := mv.edit.Value()
	d.Send(mods(flatte.KeyDown, flatte.ModSuper))
	d.Send(key(flatte.KeyEnter))
	d.Send(key(flatte.KeyTab))
	typeText(d, "x")
	if got := mv.edit.Value(); got != before+"\n\tx" {
		t.Fatalf("typed %q", got)
	}
	d.Send(mods(flatte.KeyLeft, flatte.ModAlt|flatte.ModShift))
	if got := mv.edit.SelectedText(); got != "x" {
		t.Fatalf("⌥⇧← selected %q", got)
	}
	d.Send(cmdChord('z'))
	if got := mv.edit.Value(); got == before+"\n\tx" {
		t.Fatal("⌘Z did nothing")
	}
	d.Send(cmdChord('z', flatte.ModShift))
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModSuper})
	if mv.editing || mv.choices[mv.sel] != choiceEdited || strings.Join(mv.edited[mv.sel], "\n") != before+"\n\tx" {
		t.Fatalf("⌘↩: editing %v, %v %q", mv.editing, mv.choices, mv.edited[mv.sel])
	}
}

// A drag in a field that leaves it keeps selecting, and ends on a release
// anywhere (the host keeps the drag on the field).
func TestFieldDragLeavesTheField(t *testing.T) {
	t.Parallel()
	d := launch(t, restoreRoot(t, map[string]string{"a.txt": "one\n"}))
	d.Send(cmdChord('p'))
	typeText(d, "abcd")
	d.Settle()
	s := d.State()
	x, y := textPos(t, d, "abcd", 0, 0, 0)
	d.Send(flatte.MouseEvent{X: x + 1, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: 1})
	d.Send(flatte.MouseEvent{X: s.frameW - 1, Y: s.frameH - 1, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	if got := s.quick.query.SelectedText(); got != "bcd" {
		t.Fatalf("a drag out of the field selected %q", got)
	}
	d.Send(flatte.MouseEvent{X: s.frameW - 1, Y: s.frameH - 1, Action: flatte.MouseRelease})
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	if got := s.quick.query.SelectedText(); got != "bcd" {
		t.Fatalf("motion after the release selected %q", got)
	}
	if s.activeOverlay() != overlayQuick {
		t.Fatal("the drag closed Quick Open")
	}
}
