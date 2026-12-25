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

// ⇧⌘B goes to the type of the name at the caret and Go Back returns; on the
// type itself, off a name and with no type it says so. The menus have it
// where a server offers it, and Go to Declaration only where one tells it
// from the definition.
func TestGoToTypeDefinitionAndDeclaration(t *testing.T) {
	t.Parallel()
	root := languageFixture(t)
	here := uri.File(filepath.Join(root, "main.go"))
	fake := lsptest.New()
	fake.TypeDefinition = func(_ context.Context, params *protocol.TypeDefinitionParams) (protocol.DefinitionResult, error) {
		if params.Position.Line == 4 {
			return protocol.LocationSlice{}, nil
		}
		return protocol.LocationSlice{{URI: here, Range: appRange(3, 5, 3, 10)}}, nil
	}
	fake.Declaration = func(context.Context, *protocol.DeclarationParams) (protocol.DeclarationResult, error) {
		return protocol.LocationSlice{{URI: uri.File(filepath.Join(root, "notes.txt")), Range: appRange(0, 0, 0, 5)}}, nil
	}
	d := launch(t, root, withLanguageServer(fake))
	openMain(t, d)
	waitFor(t, d, "the server's offers", func(s *State) bool { return s.offersFor(s.currentFile().openFile).Declaration })
	s := d.State()
	s.settings.cfg.Keymap.Preset = "intellij"
	s.resolveKeys()
	for _, id := range []string{mGoToTypeDefinition, mGoToDeclaration} {
		if !hasMenuItem(ContextMenu(s, idEditorBody), id) {
			t.Errorf("the code's menu lacks %s", id)
		}
		if got := navigateMenuHas(s, id); !got {
			t.Errorf("the Navigate menu lacks %s", id)
		}
	}
	origin := buffer.Pos{Line: 1, Col: 8}
	s.currentFile().doc.SetCursor(origin, false)
	d.Send(cmdKey('b', flatte.ModShift))
	waitFor(t, d, "the type", func(s *State) bool { return s.currentFile().doc.Cursor() == (buffer.Pos{Line: 3, Col: 5}) })
	d.Send(cmdKey('b', flatte.ModShift))
	waitFor(t, d, "word of being there", func(s *State) bool { return s.notice == "Already at the type definition" })
	d.Send(cmdKey('['))
	if got := s.currentFile().doc.Cursor(); got != origin {
		t.Fatalf("Back is at %+v, not %+v", got, origin)
	}
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 4, Col: 10}, false)
	d.Send(cmdKey('b', flatte.ModShift))
	waitFor(t, d, "word of none", func(s *State) bool { return s.notice == "No type definition found" })
	d.Send(flatte.MenuEvent{ID: mGoToDeclaration})
	waitFor(t, d, "the declaration", func(s *State) bool { return s.currentFile().path == "notes.txt" })
}

func navigateMenuHas(s *State, id string) bool {
	for _, m := range Menus(s) {
		if m.Title == "Navigate" {
			return hasMenuItem(m.Items, id)
		}
	}
	return false
}

// A server without either: no declaration in the menus, whose command goes
// to the definition, and the type's says that the server has none to give.
func TestTypeDefinitionNotOffered(t *testing.T) {
	t.Parallel()
	root := languageFixture(t)
	fake := lsptest.New()
	fake.Definition = func(context.Context, *protocol.DefinitionParams) (protocol.DefinitionResult, error) {
		return protocol.LocationSlice{{URI: uri.File(filepath.Join(root, "main.go")), Range: appRange(3, 5, 3, 10)}}, nil
	}
	d := launch(t, root, withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the language server", func(s *State) bool { return f.lspVersion > 0 })
	fake.WaitFor(t, "initialized", 1)
	s := d.State()
	if navigateMenuHas(s, mGoToDeclaration) || hasMenuItem(ContextMenu(s, idEditorBody), mGoToTypeDefinition) {
		t.Error("a menu has what the server does not offer")
	}
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 1, Col: 8}, false)
	d.Send(flatte.MenuEvent{ID: mGoToTypeDefinition})
	waitFor(t, d, "a refusal", func(s *State) bool { return strings.Contains(s.notice, "does not offer Go to Type Definition") })
	d.Send(flatte.MenuEvent{ID: mGoToDeclaration})
	waitFor(t, d, "the definition", func(s *State) bool { return s.currentFile().doc.Cursor() == (buffer.Pos{Line: 3, Col: 5}) })
}

// With the real gopls: from a variable to its type in another file, and back.
func TestGoToTypeDefinitionGopls(t *testing.T) {
	t.Parallel()
	d, f := goplsMain(t, "package main\n\ntype item struct{ price int }\n\nfunc main() {\n\tit := item{}\n\tprintln(|it.price)\n}\n")
	origin := f.doc.Cursor()
	d.Send(cmdKey('b', flatte.ModShift))
	waitFor(t, d, "the type", func(s *State) bool { return s.currentFile().doc.Cursor() == (buffer.Pos{Line: 2, Col: 5}) })
	d.Send(cmdKey('['))
	if got := f.doc.Cursor(); got != origin {
		t.Fatalf("Back is at %+v, not %+v", got, origin)
	}
}
