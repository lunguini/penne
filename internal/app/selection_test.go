package app

import (
	"reflect"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/syntax"
)

func shift(k flatte.Key) flatte.KeyEvent { return flatte.KeyEvent{Key: k, Mod: flatte.ModShift} }

// clipboard records what the app puts on the clipboard. The flatest
// harness has no clipboard, so tests read the copy through the app's own
// selection logic plus the SetClipboard effect seam.
func TestShiftSelectCopyCutPaste(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	s := d.State()
	for range 6 {
		d.Send(shift(flatte.KeyRight))
	}
	if got := s.currentFile().doc.SelectedText(); got != "# Demo" {
		t.Fatalf("shift-right selection = %q", got)
	}
	if got := s.selectionOrLine(); got != "# Demo" {
		t.Fatalf("copy text = %q", got)
	}
	d.Send(cmdKey('x'))
	if got := s.currentFile().doc.Line(0); got != "" {
		t.Fatalf("after cut, line 0 = %q", got)
	}
	d.Send(flatte.PasteEvent{Text: "# Title"})
	if got := s.currentFile().doc.Line(0); got != "# Title" {
		t.Fatalf("after paste, line 0 = %q", got)
	}
	// Typing over a selection replaces it.
	d.Send(shift(flatte.KeyHome))
	d.Send(shift(flatte.KeyHome)) // toggles to the line start
	typeText(d, "X")
	if got := s.currentFile().doc.Line(0); got != "X" {
		t.Fatalf("typing over selection: %q", got)
	}
	// ⌘A selects everything; with no selection, copy takes the whole line.
	d.Send(cmdKey('a'))
	if from, to, ok := s.currentFile().doc.Selection(); !ok || from != (buffer.Pos{}) || to.Line != s.currentFile().doc.Lines()-1 {
		t.Fatalf("select all: %v %v %v", from, to, ok)
	}
	d.Send(key(flatte.KeyLeft)) // collapses to the start
	if got := s.selectionOrLine(); got != "X\n" {
		t.Fatalf("copy with no selection = %q, want the line", got)
	}
	// Cut with no selection cuts the whole line.
	d.Send(cmdKey('x'))
	if got := s.currentFile().doc.Line(0); got != "" { // line 1 of README was blank
		t.Fatalf("cut line: line 0 = %q", got)
	}
}

func TestMouseSelection(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	g := gutterWidth(s.currentFile().doc.Lines())
	body := s.editorBody
	at := func(col, row int, action flatte.MouseAction, clicks int, mod flatte.Mod) flatte.MouseEvent {
		return flatte.MouseEvent{X: body.X + col, Y: body.Y + row, Button: flatte.MouseLeft, Action: action, Clicks: clicks, Mod: mod}
	}
	// Drag from "package" start to "main" end on line 0.
	d.Send(at(g, 0, flatte.MousePress, 1, 0))
	d.Send(flatte.MouseEvent{X: body.X + g + 12, Y: body.Y, Action: flatte.MouseMotion, Button: flatte.MouseLeft})
	d.Send(at(g+12, 0, flatte.MouseRelease, 1, 0))
	if got := s.currentFile().doc.SelectedText(); got != "package main" {
		t.Fatalf("drag selection = %q", got)
	}
	// Motion after release does not extend.
	d.Send(flatte.MouseEvent{X: body.X + g, Y: body.Y + 2, Action: flatte.MouseMotion})
	if got := s.currentFile().doc.SelectedText(); got != "package main" {
		t.Fatalf("motion after release changed the selection: %q", got)
	}
	// Shift-click extends; double-click selects a word; triple-click a line.
	d.Send(at(g+6, 2, flatte.MousePress, 1, flatte.ModShift))
	if got := s.currentFile().doc.SelectedText(); got != "package main\n\nimport" {
		t.Fatalf("shift-click = %q", got)
	}
	d.Send(at(g+1, 0, flatte.MousePress, 2, 0))
	if got := s.currentFile().doc.SelectedText(); got != "package" {
		t.Fatalf("double-click = %q", got)
	}
	d.Send(at(g+1, 2, flatte.MousePress, 3, 0))
	if got := s.currentFile().doc.SelectedText(); got != "import \"fmt\"\n" {
		t.Fatalf("triple-click = %q", got)
	}
	// Dragging above the view clamps to the text start.
	d.Send(at(g, 1, flatte.MousePress, 1, 0))
	d.Send(flatte.MouseEvent{X: body.X + g, Y: body.Y - 3, Action: flatte.MouseMotion, Button: flatte.MouseLeft})
	if c := s.currentFile().doc.Cursor(); c != (buffer.Pos{}) {
		t.Fatalf("drag above view → %v", c)
	}
}

func TestMouseSelectionStartsOnOneCell(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	g := gutterWidth(s.currentFile().doc.Lines())
	x, y := s.editorBody.X+g, s.editorBody.Y
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Send(flatte.MouseEvent{X: x + 1, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Send(flatte.MouseEvent{X: x + 1, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	if got := s.currentFile().doc.SelectedText(); got != "p" {
		t.Fatalf("one-cell drag selected %q, want %q", got, "p")
	}
}

func TestRenderLineSelection(t *testing.T) {
	t.Parallel()
	sel := lipgloss.NewStyle().Background(lipgloss.Color("#123456"))
	kw := map[syntax.Kind]lipgloss.Style{syntax.KindKeyword: lipgloss.NewStyle().Bold(true)}
	line := "\tfunc x"
	got := renderLine(line, []syntax.Span{{Start: 1, End: 5, Kind: syntax.KindKeyword}}, lineSel{ranges: [][2]int{{3, 7}}, eol: true}, codeStyle{kinds: kw, selection: sel})
	if clean := flatest.CleanFrame(got); clean != "    func x " {
		t.Fatalf("text = %q", clean)
	}
	// "nc" is keyword + selected; " x" selected only; "fu" keyword only.
	if !strings.Contains(got, kw[syntax.KindKeyword].Background(sel.GetBackground()).Render("nc")) {
		t.Errorf("keyword+selection segment missing: %q", got)
	}
	if !strings.Contains(got, sel.Render(" x")) || !strings.HasSuffix(got, sel.Render(" ")) {
		t.Errorf("selection or end-of-line cell missing: %q", got)
	}
	if !strings.Contains(got, kw[syntax.KindKeyword].Render("fu")) {
		t.Errorf("unselected keyword part missing: %q", got)
	}
	// An empty line whose break is selected shows one selected cell.
	if got := renderLine("", nil, lineSel{eol: true}, codeStyle{selection: sel}); got != sel.Render(" ") {
		t.Errorf("empty selected line = %q", got)
	}
}

func TestLineSelectionSlices(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	s.currentFile().doc.Select(buffer.Pos{Line: 0, Col: 3}, buffer.Pos{Line: 2, Col: 2})
	got := s.lineSelections(0, 4, false)
	cases := map[int]lineSel{
		0: {ranges: [][2]int{{3, len(s.currentFile().doc.Line(0))}}, eol: true},
		1: {ranges: [][2]int{{0, 0}}, eol: true},
		2: {ranges: [][2]int{{0, 2}}},
	}
	if _, ok := got[3]; ok {
		t.Errorf("line 3 has a selection: %+v", got[3])
	}
	for i, want := range cases {
		if got := got[i]; !reflect.DeepEqual(got, want) {
			t.Errorf("line %d: %+v, want %+v", i, got, want)
		}
	}
}

func TestEmojiCaretMatchesRendering(t *testing.T) {
	t.Parallel()
	// A ZWJ sequence is one grapheme two cells wide: the caret after it must
	// sit where the renderer put the next character.
	line := "👨‍👩‍👧x"
	rendered := renderLine(line, nil, lineSel{}, codeStyle{})
	before := strings.Index(rendered, "x")
	if before < 0 || lipgloss.Width(rendered[:before]) != 2 {
		t.Fatalf("emoji renders %d cells wide", lipgloss.Width(rendered[:before]))
	}
}

func TestOptionWordKeys(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	k := func(key flatte.Key, mods flatte.Mod) flatte.KeyEvent { return flatte.KeyEvent{Key: key, Mod: mods} }
	// ⌥⇧→ twice on "package main" selects word by word.
	d.Send(k(flatte.KeyRight, flatte.ModAlt|flatte.ModShift))
	if got := s.currentFile().doc.SelectedText(); got != "package" {
		t.Fatalf("⌥⇧→ selected %q", got)
	}
	d.Send(k(flatte.KeyRight, flatte.ModAlt|flatte.ModShift))
	if got := s.currentFile().doc.SelectedText(); got != "package main" {
		t.Fatalf("⌥⇧→ ×2 selected %q", got)
	}
	d.Send(k(flatte.KeyLeft, flatte.ModAlt|flatte.ModShift))
	if got := s.currentFile().doc.SelectedText(); got != "package " {
		t.Fatalf("⌥⇧← shrank to %q", got)
	}
	// ⌥← without shift moves and collapses.
	d.Send(k(flatte.KeyEnd, 0))
	d.Send(k(flatte.KeyLeft, flatte.ModAlt))
	if c := s.currentFile().doc.Cursor(); c != (buffer.Pos{Col: 8}) {
		t.Fatalf("⌥← → %v", c)
	}
	// Terminal spellings: Ctrl+→ and readline Alt+b.
	d.Send(k(flatte.KeyRight, flatte.ModCtrl))
	if c := s.currentFile().doc.Cursor(); c != (buffer.Pos{Col: 12}) {
		t.Fatalf("ctrl+→ → %v", c)
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'b', Mod: flatte.ModAlt})
	if c := s.currentFile().doc.Cursor(); c != (buffer.Pos{Col: 8}) || s.currentFile().doc.Line(0) != "package main" {
		t.Fatalf("alt+b → %v, line %q", c, s.currentFile().doc.Line(0))
	}
	// A window's ⌥b types its character instead.
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: '∫', Mod: flatte.ModAlt})
	if got := s.currentFile().doc.Line(0); got != "package ∫main" {
		t.Fatalf("⌥b in a window: %q", got)
	}
	// ⌥⌫ deletes the word before; ⌘⌫ deletes to the line start.
	d.Send(k(flatte.KeyEnd, 0))
	d.Send(k(flatte.KeyBackspace, flatte.ModAlt))
	if got := s.currentFile().doc.Line(0); got != "package ∫" { // ∫ is a symbol, not part of the word
		t.Fatalf("⌥⌫ → %q", got)
	}
	d.Send(k(flatte.KeyBackspace, flatte.ModSuper))
	if got := s.currentFile().doc.Line(0); got != "" {
		t.Fatalf("⌘⌫ → %q", got)
	}
}
