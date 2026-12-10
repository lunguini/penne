package app

import (
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
)

func joinKey() flatte.KeyEvent {
	return flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'j', Mod: flatte.ModCtrl | flatte.ModShift}
}

func TestJoinLinesChordJoinsCommentsAndStrings(t *testing.T) {
	t.Parallel()
	d := codeAt(t, "main.go", "package main\n\n// one\n// two\nvar s = \"a\" +\n\t\"b\"\nvar (\n\ta = 1\n\tb = 2\n)\n", 2, 2)
	s := d.State()
	d.Send(joinKey())
	if got := s.currentFile().doc.Line(2); got != "// one two" {
		t.Fatalf("comment lines: %q", got)
	}
	caretShould(t, d, 2, len("// one"))
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 3, Col: 4}, false)
	d.Send(joinKey())
	if got := s.currentFile().doc.Line(3); got != `var s = "ab"` {
		t.Fatalf("string literals: %q", got)
	}
	// A selected block of lines joins into one.
	s.currentFile().doc.Select(buffer.Pos{Line: 4, Col: 0}, buffer.Pos{Line: 7, Col: 1})
	d.Send(joinKey())
	if got := s.currentFile().doc.Line(4); got != "var (a = 1 b = 2)" {
		t.Fatalf("selected lines: %q", got)
	}
	// One undo takes one join.
	d.Send(cmdKey('z'))
	if got := s.currentFile().doc.Line(4); got != "var (" || s.currentFile().doc.Lines() != 8 {
		t.Fatalf("undo: %q in %d lines", got, s.currentFile().doc.Lines())
	}
}

func TestJoinLinesIsInTheEditMenuAndHasAChordInATerminal(t *testing.T) {
	t.Parallel()
	d := codeAt(t, "main.go", "package main\n\nvar a = 1\nvar b = 2\n", 2, 0)
	s := d.State()
	found := false
	for _, c := range commands {
		if c.id == mJoinLines {
			found = true
			if c.label != "Join Lines" {
				t.Fatalf("label %q", c.label)
			}
		}
	}
	if !found {
		t.Fatal("Join Lines is not a command")
	}
	if !s.canEditMenu(mJoinLines) {
		t.Fatal("Join Lines is off in an editor")
	}
	d.Send(flatte.MenuEvent{ID: mJoinLines})
	if got := s.currentFile().doc.Line(2); got != "var a = 1 var b = 2" {
		t.Fatalf("menu: %q", got)
	}
	// ⌥⇧J is the chord a terminal can send.
	term := codeAt(t, "main.go", "package main\n\nvar a = 1\nvar b = 2\n", 2, 0)
	term.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'j', Mod: flatte.ModAlt | flatte.ModShift})
	if got := term.State().currentFile().doc.Line(2); got != "var a = 1 var b = 2" {
		t.Fatalf("terminal chord: %q", got)
	}
}
