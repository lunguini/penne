package app

import (
	"context"
	"strings"
	"testing"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// ⇧F6 asks for a new name for the name at the caret, selected in the
// prompt; the server's edits, here and where it is used, apply as one
// undo step.
func TestRenameAsksTheServer(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Renames = true
	var asked *protocol.RenameParams
	fake.Rename = func(_ context.Context, params *protocol.RenameParams) (*protocol.WorkspaceEdit, error) {
		asked = params
		u := params.TextDocument.URI
		return &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{
			u: {protoEdit(1, 6, 1, 14, params.NewName), protoEdit(4, 8, 4, 16, params.NewName)},
		}}, nil
	}
	d := launch(t, languageFixture(t), withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the language server", func(s *State) bool { return f.lspVersion > 0 })
	s := d.State()
	s.settings.cfg.Keymap.Preset = "intellij" // ⇧F6 there
	s.resolveKeys()
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 4, Col: 10}, false)
	d.Send(shift(flatte.KeyF6))
	d.Settle()
	if !s.prompt.open || s.prompt.query.Value != "Greeting" || s.prompt.query.SelectedText() != "Greeting" {
		t.Fatalf("the prompt: %+v, query %q", s.prompt, s.prompt.query.Value)
	}
	if hint := s.promptHint(); !strings.HasPrefix(hint, "Renames Greeting everywhere") {
		t.Fatalf("hint %q", hint)
	}
	typeText(d, "Welcome")
	d.Settle()
	if got := s.prompt.query.Value; got != "Welcome" {
		t.Fatalf("typing replaced the selected name: %q", got)
	}
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the rename", func(s *State) bool { return strings.HasPrefix(f.doc.Line(1), "const Welcome") })
	if asked == nil || asked.NewName != "Welcome" || asked.Position != (protocol.Position{Line: 4, Character: 8}) {
		t.Fatalf("rename params = %+v", asked)
	}
	if got := f.doc.Line(4); got != "\treturn Welcome + \", \" + name" || s.prompt.open {
		t.Fatalf("after the rename: %q, prompt %v", got, s.prompt.open)
	}
	if got := kept(t, s, f.path); len(got) == 0 || got[0] != "Before Rename Greeting → Welcome" {
		t.Fatalf("the local history before the rename: %v", got)
	}
	d.Send(cmdKey('z'))
	d.Settle()
	if got := f.doc.Line(1); got != `const Greeting = "hello"` || f.doc.Line(4) != "\treturn Greeting + \", \" + name" {
		t.Fatalf("undo: %q / %q", got, f.doc.Line(4))
	}
	// A name that is none is refused before the server is asked.
	d.Send(shift(flatte.KeyF6))
	d.Settle()
	s.prompt.query.SelectAll()
	typeText(d, "two words")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.notice != `Not a name: "two words"` || s.prompt.open {
		t.Fatalf("notice %q, prompt %v", s.notice, s.prompt.open)
	}
}
