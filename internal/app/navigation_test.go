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
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

func navigationFixture(t *testing.T) string {
	t.Helper()
	return restoreRoot(t, map[string]string{
		"go.mod":     "module example.com/fixture\n\ngo 1.26.0\n",
		"main.go":    "package main\n\nconst Greeting = \"hello\"\n\nfunc greet() string {\n\treturn Greeting\n}\n",
		"other.go":   "package main\n\nfunc other() string { return Greeting }\n",
		"unicode.go": "package main\n\nfunc unicode() string { s := \"😀\"; return Greeting }\n",
	})
}

func TestGoToDefinitionFallsBackToProjectSymbolsAndBack(t *testing.T) {
	t.Parallel()
	root := navigationFixture(t)
	d := launch(t, root)
	openMain(t, d)
	waitFor(t, d, "project symbols to be ready", func(s *State) bool { return s.projectSymbols.ready })
	origin := buffer.Pos{Line: 5, Col: len("\treturn Greeting")}
	d.State().currentFile().doc.SetCursor(origin, false)
	d.Send(cmdKey('b'))
	d.Settle()
	if got := d.State().currentFile().doc.Cursor(); got != (buffer.Pos{Line: 2, Col: len("const ")}) {
		t.Fatalf("definition fallback cursor = %+v, want declaration start", got)
	}
	d.Send(cmdKey('['))
	d.Settle()
	if got := d.State().currentFile().doc.Cursor(); got != origin {
		t.Fatalf("back cursor = %+v, want original %+v", got, origin)
	}
}

func TestGoToDefinitionUsesServerAndContextMenu(t *testing.T) {
	t.Parallel()
	root := navigationFixture(t)
	fake := lsptest.New()
	targetURI := uri.File(filepath.Join(root, "unicode.go"))
	unicodeLine := `func unicode() string { s := "😀"; return Greeting }`
	targetCol := len(`func unicode() string { s := "😀"; return `)
	targetCharacter := lsp.UTF16Column(unicodeLine, targetCol)
	fake.Definition = func(_ context.Context, _ *protocol.DefinitionParams) (protocol.DefinitionResult, error) {
		return protocol.LocationSlice{
			{URI: targetURI, Range: appRange(2, targetCharacter, 2, targetCharacter+8)},
			{URI: uri.File(filepath.Join(root, "main.go")), Range: appRange(2, 6, 2, 14)},
		}, nil
	}
	d := launch(t, root, withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the language server", func(s *State) bool { return f.lspVersion > 0 })
	s := d.State()
	pressPos := buffer.Pos{Line: 5, Col: len("\treturn Greet")}
	x, y, ok := s.paneView(s.pane).cellOf(pressPos)
	if !ok {
		t.Fatal("context menu position is not visible")
	}
	body := s.editorBody
	s.currentFile().doc.SetCursor(buffer.Pos{}, false)
	items := ContextMenu(d.State(), idEditorBody)
	if !hasMenuItem(items, mGoToDefinition) {
		t.Fatal("editor context menu has no Go to Definition item")
	}
	d.Send(flatte.MenuEvent{ID: mGoToDefinition, Target: idEditorBody, Press: flatte.MouseEvent{X: body.X + x, Y: body.Y + y, Target: idEditorBody, TargetRect: body, Button: flatte.MouseRight, Action: flatte.MousePress}})
	d.Settle()
	fake.WaitFor(t, "textDocument/definition", 1)
	waitFor(t, d, "the definition picker", func(s *State) bool { return s.navigation != nil && len(s.navigation.targets) == 2 })

	d.Send(flatte.KeyEvent{Key: flatte.KeyDown})
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter})
	d.Settle()
	waitFor(t, d, "the chosen definition", func(s *State) bool {
		return s.currentFile().path == "unicode.go" && s.currentFile().doc.Cursor() == (buffer.Pos{Line: 2, Col: targetCol})
	})
	if got := d.State().navigationBack; len(got) != 1 {
		t.Fatalf("navigation history has %d positions, want 1", len(got))
	}
}

func TestFindUsagesGroupsResultsAndOpensAClickedRow(t *testing.T) {
	t.Parallel()
	root := navigationFixture(t)
	fake := lsptest.New()
	fake.References = func(_ context.Context, _ *protocol.ReferenceParams) ([]protocol.Location, error) {
		return []protocol.Location{
			{URI: uri.File(filepath.Join(root, "other.go")), Range: appRange(2, 29, 2, 37)},
			{URI: uri.File(filepath.Join(root, "main.go")), Range: appRange(2, 6, 2, 14)},
			{URI: uri.File(filepath.Join(root, "main.go")), Range: appRange(5, 8, 5, 16)},
		}, nil
	}
	d := launch(t, root, withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the language server", func(s *State) bool { return f.lspVersion > 0 })
	d.State().currentFile().doc.SetCursor(buffer.Pos{Line: 5, Col: len("\treturn Greeting")}, false)
	if !hasMenuItem(ContextMenu(d.State(), idEditorBody), mFindUsages) {
		t.Fatal("editor context menu has no Find Usages item")
	}
	d.Send(flatte.MenuEvent{ID: mFindUsages})
	d.Settle()
	fake.WaitFor(t, "textDocument/references", 1)
	waitFor(t, d, "the references picker", func(s *State) bool { return s.navigation != nil && len(s.navigation.targets) == 3 })
	if !strings.Contains(frameText(d.Frame()), "other.go") || !strings.Contains(frameText(d.Frame()), "return Greeting") {
		t.Fatalf("references are not grouped with line text:\n%s", frameText(d.Frame()))
	}

	pressID(t, d, navigationRowID(1)) // main.go's use, after its declaration
	d.Settle()
	waitFor(t, d, "the clicked reference", func(s *State) bool {
		return s.currentFile().path == "main.go" && s.currentFile().doc.Cursor() == (buffer.Pos{Line: 5, Col: len("\treturn ")})
	})

	d.Send(flatte.MenuEvent{ID: mFindUsages})
	d.Settle()
	fake.WaitFor(t, "textDocument/references", 2)
	waitFor(t, d, "the second references picker", func(s *State) bool { return s.navigation != nil && len(s.navigation.targets) == 3 })
	d.Send(flatte.KeyEvent{Key: flatte.KeyDown})
	d.Send(flatte.KeyEvent{Key: flatte.KeyDown})
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter})
	d.Settle()
	waitFor(t, d, "the keyboard-selected usage", func(s *State) bool {
		return s.currentFile().path == "other.go" && s.currentFile().doc.Cursor() == (buffer.Pos{Line: 2, Col: 29})
	})
}

func TestCommandClickGoesToDefinition(t *testing.T) {
	t.Parallel()
	root := navigationFixture(t)
	fake := lsptest.New()
	fake.Definition = func(_ context.Context, _ *protocol.DefinitionParams) (protocol.DefinitionResult, error) {
		return protocol.LocationSlice{{URI: uri.File(filepath.Join(root, "main.go")), Range: appRange(2, 6, 2, 14)}}, nil
	}
	d := launch(t, root, withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the language server", func(s *State) bool { return f.lspVersion > 0 })
	s := d.State()
	body := s.editorBody
	x, y, ok := s.paneView(s.pane).cellOf(buffer.Pos{Line: 5, Col: 10})
	if !ok {
		t.Fatal("definition link is not visible")
	}
	d.Send(flatte.MouseEvent{X: body.X + x, Y: body.Y + y, Target: idEditorBody, TargetRect: body, Button: flatte.MouseLeft, Action: flatte.MousePress, Mod: flatte.ModSuper})
	d.Settle()
	fake.WaitFor(t, "textDocument/definition", 1)
	waitFor(t, d, "the clicked definition", func(s *State) bool {
		return s.currentFile().doc.Cursor() == (buffer.Pos{Line: 2, Col: len("const ")})
	})
}

func hasMenuItem(items []flatte.MenuItem, id string) bool {
	for _, item := range items {
		if item.ID == id {
			return true
		}
	}
	return false
}

func TestWordRangeAcceptsCaretAtIdentifierEnd(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		line string
		col  int
		want string
	}{
		{"Greeting", len("Greeting"), "Greeting"},
		{"Greeting;", len("Greeting"), "Greeting"},
		{"call(Greeting);", len("call(Greeting"), "Greeting"},
		{"left + right", len("left + "), "right"},
	} {
		start, end, ok := wordRange(tc.line, tc.col)
		if !ok || tc.line[start:end] != tc.want {
			t.Errorf("wordRange(%q, %d) = %q, %v; want %q", tc.line, tc.col, tc.line[start:end], ok, tc.want)
		}
	}
	if wordAt("Greeting;", len("Greeting")) {
		t.Fatal("semicolon counted as an identifier character for Command-click")
	}
}

func appRange(sl, sc, el, ec uint32) protocol.Range {
	return protocol.Range{Start: protocol.Position{Line: sl, Character: sc}, End: protocol.Position{Line: el, Character: ec}}
}
