package app

import (
	"context"
	"fmt"
	"testing"

	"go.lsp.dev/protocol"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// wheelOver turns the wheel with the pointer in the middle of id's rect.
func wheelOver(t *testing.T, d *flatest.Driver[State], id string, b flatte.MouseButton) {
	t.Helper()
	d.Frame()
	d.Settle() // the layout's rects
	r, ok := d.State().rects[id]
	if !ok {
		t.Fatalf("no %s on screen:\n%s", id, frameText(d.Frame()))
	}
	d.Send(flatte.MouseEvent{X: r.X + r.W/2, Y: r.Y + r.H/2, Button: b, Action: flatte.MousePress})
}

// The wheel over a long completion list scrolls the list, not the editor;
// the selection stays, and moving it brings it back into view.
func TestCompletionWheelScrollsTheList(t *testing.T) {
	t.Parallel()
	words := ""
	for i := range completionRows + 2*wheelLines {
		words += fmt.Sprintf("word%02d ", i)
	}
	d := suggesting(t, words, nil)
	s := d.State()
	d.Send(ctrlSpace)
	d.Settle()
	if len(s.completion.hits) <= completionRows+wheelLines {
		t.Fatalf("too few suggestions to scroll: %v", suggested(s))
	}
	scroll := s.currentFile().scroll
	wheelOver(t, d, idCompletion, flatte.MouseWheelDown)
	if s.completion.top != wheelLines || s.completion.cursor != 0 || s.currentFile().scroll != scroll || !s.completion.open {
		t.Fatalf("after the wheel: top %d, cursor %d, editor scroll %d (was %d), open %v", s.completion.top, s.completion.cursor, s.currentFile().scroll, scroll, s.completion.open)
	}
	d.Send(key(flatte.KeyDown))
	if s.completion.cursor != 1 || s.completion.top != 1 {
		t.Fatalf("↓ after the wheel: cursor %d, top %d", s.completion.cursor, s.completion.top)
	}
	wheelOver(t, d, idCompletion, flatte.MouseWheelUp)
	if s.completion.top != 0 {
		t.Fatalf("wheel up: top %d", s.completion.top)
	}
}

// The same for the quick fixes.
func TestQuickFixWheelScrollsTheList(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.CodeActions = func(context.Context, *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
		var out []protocol.CommandOrCodeAction
		for i := range quickFixRows + 2*wheelLines {
			out = append(out, &protocol.Command{Title: fmt.Sprintf("Action %d", i), Command: "lsptest.none"})
		}
		return out, nil
	}
	d, f := quickFixes(t, fake)
	s := d.State()
	askFixes(t, d)
	scroll := s.currentFile().scroll
	wheelOver(t, d, idQuickFix, flatte.MouseWheelDown)
	wheelOver(t, d, idQuickFix, flatte.MouseWheelDown)
	wheelOver(t, d, idQuickFix, flatte.MouseWheelDown) // no further than the last row
	if s.quickFix.top != 2*wheelLines || s.quickFix.cursor != 0 || s.currentFile().scroll != scroll || !s.quickFix.open {
		t.Fatalf("after the wheel: top %d, cursor %d, editor scroll %d (was %d), open %v", s.quickFix.top, s.quickFix.cursor, s.currentFile().scroll, scroll, s.quickFix.open)
	}
	d.Send(key(flatte.KeyDown))
	if s.quickFix.cursor != 1 || s.quickFix.top != 1 || f.doc.Line(0) != "package main" {
		t.Fatalf("↓ after the wheel: cursor %d, top %d", s.quickFix.cursor, s.quickFix.top)
	}
}

// The definition picker's wheel scrolls its rows no further than the
// last; moving the selection scrolls back to it.
func TestNavigationWheelScrollsTheList(t *testing.T) {
	t.Parallel()
	d := launch(t, languageFixture(t))
	f := openMain(t, d)
	s := d.State()
	var targets []navigationTarget
	s.frameH = 24
	const rows = 24/2 - 4 // half the frame, less the head, the borders and how many more there are
	for i := range rows + 2 {
		targets = append(targets, navigationTarget{path: f.path, line: 1, text: fmt.Sprintf("target %d", i)})
	}
	s.openNavigationPopup(navigationDefinitions, buffer.Pos{Line: 1}, targets, len(targets), false)
	scroll := s.currentFile().scroll
	wheelOver(t, d, idNavigationPanel, flatte.MouseWheelDown)
	if n := s.navigation; n == nil || n.top != 2 || n.cursor != 0 || s.currentFile().scroll != scroll {
		t.Fatalf("after the wheel: %+v, editor scroll %d (was %d)", n, s.currentFile().scroll, scroll)
	}
	d.Send(key(flatte.KeyDown))
	if n := s.navigation; n.cursor != 1 || n.top != 1 {
		t.Fatalf("↓ after the wheel: cursor %d, top %d", n.cursor, n.top)
	}
}

// listStep's keys move a row or a page; others, Home and End included,
// are the query field's.
func TestListStep(t *testing.T) {
	t.Parallel()
	ctrl := func(r rune) flatte.KeyEvent {
		return flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: r, Mod: flatte.ModCtrl}
	}
	for _, c := range []struct {
		k  flatte.KeyEvent
		n  int
		ok bool
	}{
		{key(flatte.KeyUp), -1, true}, {ctrl('k'), -1, true},
		{key(flatte.KeyDown), 1, true}, {ctrl('j'), 1, true},
		{key(flatte.KeyPageUp), -7, true}, {key(flatte.KeyPageDown), 7, true},
		{key(flatte.KeyHome), 0, false}, {key(flatte.KeyEnd), 0, false},
		{flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'k'}, 0, false},
		{flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'k', Mod: flatte.ModCtrl | flatte.ModShift}, 0, false},
	} {
		if n, ok := listStep(c.k, 7); n != c.n || ok != c.ok {
			t.Errorf("listStep(%+v) = %d, %v; want %d, %v", c.k, n, ok, c.n, c.ok)
		}
	}
}
