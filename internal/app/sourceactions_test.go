package app

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// ⌥⌘B asks the server for the implementations of the name at the caret:
// one opens, more are listed, a server without them (or none) says so.
func TestGoToImplementation(t *testing.T) {
	t.Parallel()
	root := languageFixture(t)
	mainURI := uri.File(filepath.Join(root, "main.go"))
	fake := lsptest.New()
	fake.Implements = true
	fake.Implementation = func(_ context.Context, params *protocol.ImplementationParams) (protocol.DefinitionResult, error) {
		if params.Position.Line == 1 {
			return protocol.LocationSlice{{URI: mainURI, Range: appRange(3, 0, 5, 1)}}, nil
		}
		return protocol.LocationSlice{
			{URI: mainURI, Range: appRange(3, 0, 5, 1)},
			{URI: uri.File(filepath.Join(root, "notes.txt")), Range: appRange(0, 0, 0, 4)},
		}, nil
	}
	d := launch(t, root, withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the language server", func(s *State) bool { return f.lspVersion > 0 })
	s := d.State()
	s.settings.cfg.Keymap.Preset = "intellij"
	s.resolveKeys()
	if !s.canEditMenu(mGoToImplementation) {
		t.Fatal("Go to Implementation is off with a server")
	}
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 1, Col: 8}, false) // Greeting, its declaration
	d.Send(cmdKey('b', flatte.ModAlt))
	d.Settle()
	fake.WaitFor(t, "textDocument/implementation", 1)
	if s.currentFile().doc.Cursor() != (buffer.Pos{Line: 3}) {
		t.Fatalf("the one implementation did not open: %+v", s.currentFile().doc.Cursor())
	}
	d.Send(cmdKey('['))
	d.Settle()
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 4, Col: len("\treturn Greet")}, false)
	d.Send(cmdKey('b', flatte.ModAlt))
	d.Settle()
	waitFor(t, d, "the implementations picker", func(s *State) bool { return s.navigation != nil && len(s.navigation.targets) == 2 })
	if s.navigation.kind != navigationImplementations || !strings.Contains(frameText(d.Frame()), "IMPLEMENTATIONS · 2") {
		t.Fatalf("picker kind %v:\n%s", s.navigation.kind, frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.currentFile().path != "notes.txt" && s.currentFile().path != "main.go" || s.navigation != nil {
		t.Fatalf("Enter opened %q", s.currentFile().path)
	}
	// Without a server that offers them, the chord says so.
	d.Send(cmdKey('['))
	d.Settle()
	plain := launch(t, root)
	openMain(t, plain)
	plain.Send(flatte.MenuEvent{ID: mGoToImplementation})
	plain.Settle()
	if got := plain.State().notice; got != "" {
		t.Fatalf("the menu's item, disabled, said %q", got)
	}
	plain.State().goToImplementation(flatte.Effects[State]{})
	if got := plain.State().notice; got != "Go to Implementation needs an active language server" {
		t.Fatalf("notice without a server: %q", got)
	}
	if plain.State().canEditMenu(mGoToImplementation) {
		t.Fatal("Go to Implementation is on without a server")
	}
}

// ⌥⌘L asks the server to format the file with the editor's tab size and
// spaces and applies the edits as one undo step.
func TestReformatAsksTheServer(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Formats = true
	var asked *protocol.DocumentFormattingParams
	fake.Formatting = func(_ context.Context, params *protocol.DocumentFormattingParams) ([]protocol.TextEdit, error) {
		asked = params
		return []protocol.TextEdit{protoEdit(4, 0, 4, 1, "    ")}, nil
	}
	d := launch(t, languageFixture(t), withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the language server", func(s *State) bool { return f.lspVersion > 0 })
	s := d.State()
	s.settings.cfg.Editor.SpacesForTab = true
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 4, Col: 10}, false)
	d.Send(flatte.MenuEvent{ID: mReformat})
	waitFor(t, d, "the formatted text", func(s *State) bool { return strings.HasPrefix(f.doc.Line(4), "    return") })
	if asked == nil || asked.Options.TabSize != 4 || !asked.Options.InsertSpaces {
		t.Fatalf("formatting params = %+v", asked)
	}
	if got := s.currentFile().doc.Cursor(); got != (buffer.Pos{Line: 4, Col: 13}) {
		t.Fatalf("the caret did not stay on its text: %+v", got)
	}
	d.Send(cmdKey('z'))
	d.Settle()
	if got := f.doc.Line(4); got != "\treturn Greeting + \", \" + name" {
		t.Fatalf("undo: %q", got)
	}
	// A server with nothing to change says so.
	fake.Formatting = func(context.Context, *protocol.DocumentFormattingParams) ([]protocol.TextEdit, error) {
		return nil, nil
	}
	d.Send(flatte.MenuEvent{ID: mReformat})
	waitFor(t, d, "the notice", func(s *State) bool { return s.notice == "Already formatted" })
}

// ⌃⌥O asks for the file's organize-imports action only, and applies it.
func TestOptimizeImportsAsksForThatKindOnly(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	var asked *protocol.CodeActionParams
	fake.CodeActions = func(_ context.Context, params *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
		asked = params
		u := params.TextDocument.URI
		return []protocol.CommandOrCodeAction{
			&protocol.CodeAction{Title: "Organize Imports", Kind: protoKind(protocol.CodeActionKindSourceOrganizeImports),
				Edit: &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{u: {protoEdit(1, 0, 1, 5, "var")}}}},
			&protocol.CodeAction{Title: "A fix", Kind: protoKind(protocol.CodeActionKindQuickFix)},
		}, nil
	}
	d := launch(t, languageFixture(t), withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the language server", func(s *State) bool { return f.lspVersion > 0 })
	s := d.State()
	s.settings.cfg.Keymap.Preset = "intellij" // ⌃⌥O there
	s.resolveKeys()
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 4, Col: 2}, false)
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'o', Mod: flatte.ModCtrl | flatte.ModAlt})
	waitFor(t, d, "the organized imports", func(s *State) bool { return strings.HasPrefix(f.doc.Line(1), "var Greeting") })
	if asked == nil || len(asked.Context.Only) != 1 || string(asked.Context.Only[0]) != organizeImports {
		t.Fatalf("asked with %+v", asked)
	}
	if got := f.doc.Line(1); got != `var Greeting = "hello"` || s.currentFile().doc.Cursor() != (buffer.Pos{Line: 4, Col: 2}) {
		t.Fatalf("after: %q, caret %+v", got, s.currentFile().doc.Cursor())
	}
	d.Send(cmdKey('z'))
	d.Settle()
	if got := f.doc.Line(1); got != `const Greeting = "hello"` {
		t.Fatalf("undo: %q", got)
	}
	// With no such action, nothing changes.
	fake.CodeActions = func(_ context.Context, params *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
		return []protocol.CommandOrCodeAction{&protocol.CodeAction{Title: "A fix", Kind: protoKind(protocol.CodeActionKindQuickFix)}}, nil
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'o', Mod: flatte.ModCtrl | flatte.ModAlt})
	waitFor(t, d, "the notice", func(s *State) bool { return s.notice == "Nothing to organize" })
}
