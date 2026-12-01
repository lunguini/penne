package app

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
)

func TestAddNextAndTypingEverywhere(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt") // "line 1" … "line 60"
	s := d.State()
	d.Send(altKey('j')) // selects the word "line"
	d.Send(altKey('j'))
	d.Send(altKey('j'))
	if sels, _ := s.currentFile().doc.Sels(); len(sels) != 3 {
		t.Fatalf("⌥J ×3: %d selections", len(sels))
	}
	typeText(d, "row")
	for i, want := range []string{"row 1", "row 2", "row 3", "line 4"} {
		if got := s.currentFile().doc.Line(i); got != want {
			t.Fatalf("line %d = %q, want %q", i, got, want)
		}
	}
	// Copy joins the selections (none now: only cursors) — with a fresh ⌘D
	// set it joins their texts.
	d.Send(cmdKey('z'))
	if got := s.selectionOrLine(); got != "line\nline\nline" {
		t.Fatalf("multi copy = %q", got)
	}
	// Esc steps back: extra cursors first, then the selection, then focus.
	d.Send(key(flatte.KeyEscape))
	if s.currentFile().doc.Multi() {
		t.Fatal("esc kept extra cursors")
	}
	if _, _, ok := s.currentFile().doc.Selection(); !ok || s.focused() != PaneEditor {
		t.Fatal("esc dropped the selection along with the cursors")
	}
	d.Send(key(flatte.KeyEscape))
	if _, _, ok := s.currentFile().doc.Selection(); ok || s.focused() != PaneEditor {
		t.Fatal("second esc did not just collapse the selection")
	}
	d.Send(key(flatte.KeyEscape))
	if s.focused() != PaneTree {
		t.Fatal("third esc did not hand focus to the files")
	}
}

func TestAltClickAndVerticalAdd(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	g := gutterWidth(s.currentFile().doc.Lines())
	s.clickCode(g+2, 3, 1, flatte.ModAlt, flatte.Effects[State]{}) // ⌥-click line 4 col 2
	sels, primary := s.currentFile().doc.Sels()
	if len(sels) != 2 || sels[primary].Cursor != (buffer.Pos{Line: 3, Col: 2}) {
		t.Fatalf("⌥-click: %v primary %d", sels, primary)
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModSuper | flatte.ModAlt})
	if sels, _ := s.currentFile().doc.Sels(); len(sels) != 3 || sels[2].Cursor != (buffer.Pos{Line: 4, Col: 2}) {
		t.Fatalf("⌥⌘↓: %v", sels)
	}
	// The window draws the non-primary cursors as extra carets.
	carets := s.extraCarets()
	if len(carets) != 2 || carets[0].X != g || carets[0].Y != 0 {
		t.Fatalf("extra carets = %v", carets)
	}
	typeText(d, ">")
	for i, want := range map[int]string{0: ">line 1", 3: "li>ne 4", 4: "li>ne 5"} {
		if got := s.currentFile().doc.Line(i); got != want {
			t.Fatalf("line %d = %q, want %q", i, got, want)
		}
	}
}

func TestTerminalDrawsExtraCursorsAsCells(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	s.currentFile().doc.AddCursor(buffer.Pos{Line: 1, Col: 0})
	term := s.codeLines(darkPalette(), true)
	window := s.codeLines(darkPalette(), false)
	rev := lipgloss.NewStyle().Reverse(true).Render("l")
	if !strings.Contains(term, rev) {
		t.Fatalf("terminal frame lacks the extra cursor cell: %q", term)
	}
	if strings.Contains(window, rev) {
		t.Fatal("window frame drew a cell for a cursor it draws as a bar")
	}
}
