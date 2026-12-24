package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp"
)

// press sends chord as a Mac window would: as its menu item's event when
// an item has it (nothing, when that item is off), else as a key.
func pressChord(t *testing.T, d *flatest.Driver[State], chord string) {
	t.Helper()
	k, err := parseChord(chord)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range Menus(d.State()) {
		for _, it := range m.Items {
			if slices.ContainsFunc(it.Keys, func(own flatte.KeyEvent) bool { return chordEq(own, k) }) {
				if !it.Disabled {
					d.Send(flatte.MenuEvent{ID: it.ID})
					d.Settle()
				}
				return
			}
		}
	}
	d.Send(k)
	d.Settle()
}

// A refactoring or navigation chord that cannot run says why, whether the
// menu bar or the dispatcher has it.
func TestChordsThatCannotRunSayWhy(t *testing.T) {
	t.Parallel()
	missing := func(d *deps) {
		d.lspServer = func(lang string) (lsp.Server, bool) { return lsp.Server{Command: "gopls"}, lang == "go" }
	}
	d := launch(t, languageFixture(t), missing)
	s := d.State()
	s.settings.cfg.Keymap.Preset = "intellij"
	s.resolveKeys()
	s.line = 16
	chords := []string{"shift+f6", "alt+cmd+l", "ctrl+alt+o", "f1", "alt+cmd+v", "alt+cmd+m", "alt+cmd+n", "f6", "cmd+f6", "ctrl+t", "alt+cmd+b", "ctrl+h"}
	for _, c := range []struct{ file, want string }{
		{"main.go", " needs gopls, which is not installed: ⌥↩ offers it"},
		{"notes.txt", " needs a language server, and there is none for this kind of file"},
	} {
		openAll(t, d, c.file)
		s.currentFile().doc.SetCursor(buffer.Pos{Col: 2}, false)
		before := s.currentFile().doc.Version()
		for _, chord := range chords {
			s.notice = ""
			pressChord(t, d, chord)
			if !strings.HasSuffix(s.notice, c.want) {
				t.Errorf("%s in %s: %q", chord, c.file, s.notice)
			}
		}
		if s.currentFile().doc.Version() != before {
			t.Errorf("a chord edited %s", c.file)
		}
	}
	pressChord(t, d, "f7")
	if s.notice != "Next Change steps through a diff: ⌥D shows this file's" {
		t.Errorf("F7 in a file: %q", s.notice)
	}
	s.navigationForward = nil
	pressChord(t, d, "cmd+]")
	if s.notice != "No location to go forward to" {
		t.Errorf("⌘]: %q", s.notice)
	}
}

// Change Signature says what the server offers instead, and does that
// where it can.
func TestChangeSignature(t *testing.T) {
	t.Parallel()
	d, f := goplsMain(t, "package main\n\nfunc add(a |int, b string) {\n\tprintln(a, b)\n}\n\nfunc main() {\n\tadd(1, \"x\")\n}\n")
	s := d.State()
	d.Send(flatte.KeyEvent{Key: flatte.KeyF6, Mod: flatte.ModSuper})
	waitFor(t, d, "the parameter to move", func(*State) bool { return strings.HasPrefix(f.doc.Line(2), "func add(b string, a int)") })
	if got := f.doc.Line(7); got != "\tadd(\"x\", 1)" {
		t.Fatalf("the call is %q", got)
	}
	f.doc.SetCursor(buffer.Pos{Line: 6, Col: 6}, false)
	d.Send(flatte.KeyEvent{Key: flatte.KeyF6, Mod: flatte.ModSuper})
	waitFor(t, d, "a word", func(s *State) bool { return s.notice != "" })
	if !strings.HasPrefix(s.notice, "The language server cannot change this signature") {
		t.Fatalf("notice %q", s.notice)
	}
}
