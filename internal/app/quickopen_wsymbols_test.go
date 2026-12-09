package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// '#' asks the running servers too: a symbol only a server knows (here in
// a file of a language the index does not read, past a multi-byte
// character) joins the index's, one the index has is not listed twice,
// and choosing it opens its file at the name's byte column.
func TestQuickOpenProjectSymbolsAskServers(t *testing.T) {
	t.Parallel()
	root := navigationFixture(t)
	if err := os.WriteFile(filepath.Join(root, "schema.graphql"), []byte("# notes\ntype Ü GreetingCount\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := lsptest.New()
	fake.WorkspaceSymbols = func(context.Context, *protocol.WorkspaceSymbolParams) ([]protocol.SymbolInformation, error) {
		return []protocol.SymbolInformation{
			{ // the index has it
				BaseSymbolInformation: protocol.BaseSymbolInformation{Name: "Greeting", Kind: protocol.SymbolKindConstant},
				Location:              protocol.Location{URI: uri.File(filepath.Join(root, "main.go")), Range: appRange(2, 6, 2, 14)},
			},
			{
				BaseSymbolInformation: protocol.BaseSymbolInformation{Name: "GreetingCount", Kind: protocol.SymbolKindStruct},
				Location:              protocol.Location{URI: uri.File(filepath.Join(root, "schema.graphql")), Range: appRange(1, 7, 1, 20)},
			},
		}, nil
	}
	d := launch(t, root, withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the language server", func(s *State) bool { return f.lspVersion > 0 })
	waitFor(t, d, "project symbols to be ready", func(s *State) bool { return s.projectSymbols.ready })
	s := d.State()
	d.Send(cmdKey('p'))
	typeText(d, "#greeting")
	waitFor(t, d, "the server's symbols", func(s *State) bool { return s.quick.server.query == "greeting" })
	var names []string
	for _, e := range s.quick.entries {
		names = append(names, e.symbol.Name+"@"+e.symbolPath)
	}
	if strings.Count(strings.Join(names, " "), "Greeting@main.go") != 1 || !strings.Contains(strings.Join(names, " "), "GreetingCount@schema.graphql") {
		t.Fatalf("#greeting = %v", names)
	}
	if text := frameText(d.Frame()); !strings.Contains(text, "GreetingCount") || !strings.Contains(text, "schema.graphql:2") {
		t.Fatalf("the server's symbol is not shown with its file and line:\n%s", text)
	}
	if n := len(fake.Messages(protocol.MethodWorkspaceSymbol)); n != 1 {
		t.Fatalf("asked the server %d times for one query", n)
	}
	for i, e := range s.quick.entries {
		if e.symbol.Name == "GreetingCount" {
			s.quick.cursor = i
		}
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if got := s.currentFile(); got.path != "schema.graphql" || got.doc.Cursor() != (buffer.Pos{Line: 1, Col: len("type Ü ")}) {
		t.Fatalf("opened %q at %+v", got.path, got.doc.Cursor())
	}
}

// Without a word nothing is asked; a server that does not offer workspace
// symbols leaves the index's results as they are.
func TestQuickOpenProjectSymbolsWithoutServerSymbols(t *testing.T) {
	t.Parallel()
	root := navigationFixture(t)
	fake := lsptest.New()
	d := launch(t, root, withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the language server", func(s *State) bool { return f.lspVersion > 0 })
	waitFor(t, d, "project symbols to be ready", func(s *State) bool { return s.projectSymbols.ready })
	s := d.State()
	d.Send(cmdKey('p'))
	typeText(d, "#")
	d.Settle()
	if s.quick.server.asked != "" {
		t.Fatalf("asked for %q with no word", s.quick.server.asked)
	}
	typeText(d, "greet")
	waitFor(t, d, "the servers' answer", func(s *State) bool { return s.quick.server.query == "greet" })
	if len(s.quick.entries) == 0 || s.quick.entries[0].symbol.Name != "greet" {
		t.Fatalf("#greet = %+v", s.quick.entries)
	}
}
