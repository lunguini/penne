package app

import (
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
)

// Start New Line opens an indented line below and leaves this one whole,
// Start New Line Before one above; each is one undo step, at every caret,
// by each keymap's own chords.
func TestStartNewLine(t *testing.T) {
	t.Parallel()
	const text = "package p\n\nfunc f() {\n\tsum := 0\n\tprint(sum)\n}\n"
	enter := func(m flatte.Mod) flatte.KeyEvent { return flatte.KeyEvent{Key: flatte.KeyEnter, Mod: m} }
	const cmd, alt, shiftMod, ctrl = flatte.ModSuper, flatte.ModAlt, flatte.ModShift, flatte.ModCtrl
	below, above := "\tsum := 0\n\t\n\tprint(sum)", "\t\n\tsum := 0\n\tprint(sum)"
	for _, c := range []struct {
		preset string
		key    flatte.KeyEvent
		at     buffer.Pos
		want   string // lines 3 on
		caret  buffer.Pos
	}{
		{"", enter(cmd), buffer.Pos{Line: 3, Col: 4}, below, buffer.Pos{Line: 4, Col: 1}},
		{"", enter(shiftMod), buffer.Pos{Line: 3, Col: 4}, below, buffer.Pos{Line: 4, Col: 1}},
		{"", enter(cmd | shiftMod), buffer.Pos{Line: 3, Col: 4}, above, buffer.Pos{Line: 3, Col: 1}},
		{"intellij", enter(shiftMod), buffer.Pos{Line: 3, Col: 4}, below, buffer.Pos{Line: 4, Col: 1}},
		{"intellij", enter(cmd | shiftMod), buffer.Pos{Line: 3, Col: 4}, below, buffer.Pos{Line: 4, Col: 1}},
		{"intellij", enter(cmd | alt), buffer.Pos{Line: 3, Col: 4}, above, buffer.Pos{Line: 3, Col: 1}},
		{"vscode", enter(cmd), buffer.Pos{Line: 3, Col: 4}, below, buffer.Pos{Line: 4, Col: 1}},
		{"vscode", enter(cmd | shiftMod), buffer.Pos{Line: 3, Col: 4}, above, buffer.Pos{Line: 3, Col: 1}},
		{"winlinux", enter(ctrl), buffer.Pos{Line: 3, Col: 4}, below, buffer.Pos{Line: 4, Col: 1}},
		// After a block's opener one level more, before its closer as well.
		{"intellij", enter(shiftMod), buffer.Pos{Line: 2, Col: 3}, "\t\n\tsum := 0", buffer.Pos{Line: 3, Col: 1}},
		{"intellij", enter(cmd | alt), buffer.Pos{Line: 5, Col: 0}, "\tsum := 0\n\tprint(sum)\n\t\n}", buffer.Pos{Line: 5, Col: 1}},
	} {
		d := launch(t, restoreRoot(t, map[string]string{"p.go": "package p\n"}))
		openAll(t, d, "p.go")
		s := d.State()
		s.settings.cfg.Keymap.Preset = c.preset
		s.resolveKeys()
		f := s.currentFile()
		f.doc.SelectAll()
		f.doc.Insert(text)
		f.doc.SetCursor(c.at, false)
		d.Send(c.key)
		got := f.doc.Text().Slice(buffer.Pos{Line: 3}, buffer.Pos{Line: f.doc.Lines()})
		if len(got) < len(c.want) || got[:len(c.want)] != c.want || f.doc.Cursor() != c.caret {
			t.Errorf("%s %s: %q, caret %v", c.preset, keyLabel(c.key), got, f.doc.Cursor())
		}
		d.Send(cmdKey('z'))
		if s.settings.cfg.Keymap.Preset != "winlinux" && f.doc.Text().String() != text {
			t.Errorf("%s: undo leaves %q", keyLabel(c.key), f.doc.Text().String())
		}
	}
}

func TestStartNewLineAtEveryCaret(t *testing.T) {
	t.Parallel()
	d := launch(t, restoreRoot(t, map[string]string{"p.txt": "x\nx\n"}))
	openAll(t, d, "p.txt")
	s := d.State()
	f := s.currentFile()
	f.doc.SelectAll()
	f.doc.Insert("one\n  two\nthree")
	at := func(l, c int) editor.Sel {
		return editor.Sel{Anchor: buffer.Pos{Line: l, Col: c}, Cursor: buffer.Pos{Line: l, Col: c}}
	}
	f.doc.SetSels([]editor.Sel{at(0, 1), at(1, 3), at(1, 4)}, 0)
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModShift})
	if got := f.doc.Text().String(); got != "one\n\n  two\n  \nthree" {
		t.Fatalf("%q", got)
	}
	if sels, _ := f.doc.Sels(); len(sels) != 2 {
		t.Fatalf("carets %+v", sels)
	}
}

// In the find bar ⇧Enter still goes to the match before.
func TestStartNewLineLeavesTheFindBarItsKeys(t *testing.T) {
	t.Parallel()
	d := launch(t, restoreRoot(t, map[string]string{"p.txt": "x\nx\n"}))
	openAll(t, d, "p.txt")
	s := d.State()
	f := s.currentFile()
	d.Send(cmdKey('f'))
	typeText(d, "x")
	version := f.doc.Version()
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModShift})
	if f.doc.Version() != version {
		t.Fatal("⇧Enter in the find bar edited the text")
	}
	for _, m := range Menus(s) {
		for _, it := range m.Items {
			if it.ID == mStartLine && len(it.Keys) > 0 {
				t.Fatal("the menu bar takes ⌘Enter from the find bar")
			}
		}
	}
}

// Chords IntelliJ has for what Penne has not leave the text alone.
func TestIntelliJChordsWithNoCommandLeaveTheText(t *testing.T) {
	t.Parallel()
	d := launch(t, restoreRoot(t, map[string]string{"p.txt": "one two\n"}))
	openAll(t, d, "p.txt")
	s := d.State()
	s.settings.cfg.Keymap.Preset = "intellij"
	s.resolveKeys()
	f := s.currentFile()
	f.doc.SetCursor(buffer.Pos{Col: 5}, false)
	for _, k := range []flatte.KeyEvent{
		{Key: flatte.KeyBackspace, Mod: flatte.ModSuper | flatte.ModShift},
		altKey(' '), altKey('\u00a0'),
	} {
		d.Send(k)
		if got := f.doc.Line(0); got != "one two" {
			t.Fatalf("%s left %q", keyLabel(k), got)
		}
	}
}

// ⌘F12 in IntelliJ's keymap lists the file's own symbols.
func TestFileStructureChord(t *testing.T) {
	t.Parallel()
	d := launch(t, restoreRoot(t, map[string]string{"p.go": "package p\n\nfunc alpha() {}\n\nfunc beta() {}\n", "q.go": "package p\n\nfunc gamma() {}\n"}))
	openAll(t, d, "p.go")
	s := d.State()
	s.settings.cfg.Keymap.Preset = "intellij"
	s.resolveKeys()
	d.Send(flatte.KeyEvent{Key: flatte.KeyF12, Mod: flatte.ModSuper})
	d.Settle()
	var names []string
	for _, e := range s.quick.entries {
		names = append(names, e.symbol.Name)
	}
	if s.activeOverlay() != overlayQuick || len(names) != 2 || names[0] != "alpha" || names[1] != "beta" {
		t.Fatalf("overlay %v lists %q", s.activeOverlay(), names)
	}
}
