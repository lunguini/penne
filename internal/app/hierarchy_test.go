package app

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// hierarchyFixture's main.go: greet is called by main (twice) and calls
// strings.ToUpper; a line before the calls has a multi-byte character.
func hierarchyFixture(t *testing.T) string {
	t.Helper()
	return restoreRoot(t, map[string]string{
		"go.mod": "module example.com/fixture\n\ngo 1.26.0\n",
		"main.go": "package main\n\nfunc greet() string { return strings.ToUpper(\"hi\") }\n\n" +
			"func main() {\n\t_ = \"ü\"; greet()\n\tgreet()\n}\n",
	})
}

func callServer(root string) *lsptest.Server {
	fake := lsptest.New()
	mainURI := uri.File(filepath.Join(root, "main.go"))
	sig := "func() string"
	greet := protocol.CallHierarchyItem{Name: "greet", Kind: protocol.SymbolKindFunction, Detail: &sig, URI: mainURI, Range: appRange(2, 0, 2, 50), SelectionRange: appRange(2, 5, 2, 10)}
	in := "example.com/fixture • main.go" // as gopls says it
	mainFn := protocol.CallHierarchyItem{Name: "main", Kind: protocol.SymbolKindFunction, Detail: &in, URI: mainURI, Range: appRange(4, 0, 7, 1), SelectionRange: appRange(4, 5, 4, 9)}
	upper := protocol.CallHierarchyItem{Name: "ToUpper", Kind: protocol.SymbolKindFunction, URI: mainURI, Range: appRange(2, 29, 2, 44), SelectionRange: appRange(2, 37, 2, 44)}
	fake.PrepareCallHierarchy = func(context.Context, *protocol.CallHierarchyPrepareParams) ([]protocol.CallHierarchyItem, error) {
		return []protocol.CallHierarchyItem{greet}, nil
	}
	fake.IncomingCalls = func(_ context.Context, params *protocol.CallHierarchyIncomingCallsParams) ([]protocol.CallHierarchyIncomingCall, error) {
		if params.Item.Name != "greet" {
			return nil, nil
		}
		// "\t_ = \"ü\"; " is 10 UTF-16 units (ü is one) and 11 bytes.
		return []protocol.CallHierarchyIncomingCall{{From: mainFn, FromRanges: []protocol.Range{appRange(5, 10, 5, 15), appRange(6, 1, 6, 6)}}}, nil
	}
	fake.OutgoingCalls = func(context.Context, *protocol.CallHierarchyOutgoingCallsParams) ([]protocol.CallHierarchyOutgoingCall, error) {
		return []protocol.CallHierarchyOutgoingCall{{To: upper, FromRanges: []protocol.Range{appRange(2, 37, 2, 44)}}}, nil
	}
	return fake
}

// ⌃⌥H at a function lists its callers as a tree at the caret; → opens a
// node (its callers asked then), Tab turns to the callees, and Enter on a
// caller goes to its call.
func TestCallHierarchyTree(t *testing.T) {
	t.Parallel()
	root := hierarchyFixture(t)
	fake := callServer(root)
	d := launch(t, root, withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the language server", func(s *State) bool { return f.lspVersion > 0 })
	s := d.State()
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 2, Col: 6}, false)
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'h', Mod: flatte.ModCtrl | flatte.ModAlt})
	waitFor(t, d, "the callers", func(s *State) bool {
		return s.hierarchy != nil && len(s.hierarchy.rows()) == 2 && s.hierarchy.rows()[0].loaded
	})
	frame := frameText(d.Frame())
	for _, want := range []string{"Callers", "Callees", "greet", "func() string", "main", "main.go:5"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("the hierarchy does not show %q:\n%s", want, frame)
		}
	}
	if strings.Contains(frame, "• main.go") || !strings.Contains(frame, "example.com/fixture") {
		t.Errorf("a row names its file twice:\n%s", frame)
	}
	if rows := s.hierarchy.rows(); rows[1].item.Name != "main" || rows[1].depth != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyRight))
	waitFor(t, d, "main's callers", func(s *State) bool { return s.hierarchy.rows()[1].loaded })
	if got := len(fake.Messages(protocol.MethodCallHierarchyIncomingCalls)); got != 2 {
		t.Fatalf("incoming calls asked %d times", got)
	}

	d.Send(key(flatte.KeyTab))
	waitFor(t, d, "the callees", func(s *State) bool { return s.hierarchy.down && len(s.hierarchy.rows()) == 2 })
	if got := s.hierarchy.rows()[1].item.Name; got != "ToUpper" {
		t.Fatalf("callee = %q", got)
	}
	// The header's other direction, by mouse, turns it back.
	mode := frameLayout(d).Rects[kit.OptionID(idHierarchyMode, 0)]
	clickXY(d, mode.X+1, mode.Y)
	waitFor(t, d, "the callers again", func(s *State) bool { return !s.hierarchy.down && len(s.hierarchy.rows()) == 2 })

	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the call", func(s *State) bool { return s.hierarchy == nil && s.currentFile().doc.Cursor().Line == 5 })
	if got := s.currentFile().doc.Cursor(); got.Col != len("\t_ = \"ü\"; ") {
		t.Fatalf("went to %+v, want the call's byte column", got)
	}
}

// A press on a row opens or closes it; Esc closes the popup; a server
// without the request says so.
func TestCallHierarchyMouseAndUnsupported(t *testing.T) {
	t.Parallel()
	root := hierarchyFixture(t)
	fake := callServer(root)
	d := launch(t, root, withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the language server", func(s *State) bool { return f.lspVersion > 0 })
	s := d.State()
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 2, Col: 6}, false)
	d.Send(flatte.MenuEvent{ID: mCallHierarchy})
	waitFor(t, d, "the callers", func(s *State) bool { return s.hierarchy != nil && len(s.hierarchy.rows()) == 2 })
	row := frameLayout(d).Rects[kit.DetailID(idHierarchyRow+"0")] // a press on its signature is the row's
	clickXY(d, row.X+1, row.Y)
	if n := len(s.hierarchy.rows()); n != 1 {
		t.Fatalf("a press on the open root left %d rows", n)
	}
	row = frameLayout(d).Rects[idHierarchyRow+"0"]
	clickXY(d, row.X+1, row.Y)
	if n := len(s.hierarchy.rows()); n != 2 {
		t.Fatalf("a second press left %d rows", n)
	}
	d.Send(key(flatte.KeyEscape))
	if s.hierarchy != nil {
		t.Fatal("Esc left the hierarchy open")
	}
	d.Send(flatte.MenuEvent{ID: mTypeHierarchy})
	waitFor(t, d, "the answer", func(s *State) bool { return s.notice != "" })
	if s.notice != "The language server has no type hierarchy" || s.hierarchy != nil {
		t.Fatalf("notice %q", s.notice)
	}
}

// ⌃H lists a type's supertypes; Tab its subtypes.
func TestTypeHierarchy(t *testing.T) {
	t.Parallel()
	root := hierarchyFixture(t)
	fake := lsptest.New()
	mainURI := uri.File(filepath.Join(root, "main.go"))
	item := func(name string, kind protocol.SymbolKind) protocol.TypeHierarchyItem {
		return protocol.TypeHierarchyItem{Name: name, Kind: kind, URI: mainURI, Range: appRange(2, 0, 2, 4), SelectionRange: appRange(2, 5, 2, 10)}
	}
	fake.PrepareTypeHierarchy = func(context.Context, *protocol.TypeHierarchyPrepareParams) ([]protocol.TypeHierarchyItem, error) {
		return []protocol.TypeHierarchyItem{item("File", protocol.SymbolKindStruct)}, nil
	}
	fake.Supertypes = func(context.Context, *protocol.TypeHierarchySupertypesParams) ([]protocol.TypeHierarchyItem, error) {
		return []protocol.TypeHierarchyItem{item("Reader", protocol.SymbolKindInterface), item("Closer", protocol.SymbolKindInterface)}, nil
	}
	fake.Subtypes = func(context.Context, *protocol.TypeHierarchySubtypesParams) ([]protocol.TypeHierarchyItem, error) {
		return nil, nil
	}
	d := launch(t, root, withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the language server", func(s *State) bool { return f.lspVersion > 0 })
	s := d.State()
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'h', Mod: flatte.ModCtrl})
	waitFor(t, d, "the supertypes", func(s *State) bool { return s.hierarchy != nil && len(s.hierarchy.rows()) == 3 })
	if frame := frameText(d.Frame()); !strings.Contains(frame, "Supertypes") || !strings.Contains(frame, "Reader") || !strings.Contains(frame, "Closer") {
		t.Fatalf("the type hierarchy:\n%s", frame)
	}
	d.Send(key(flatte.KeyTab))
	waitFor(t, d, "the subtypes", func(s *State) bool { return s.hierarchy.down && s.hierarchy.rows()[0].loaded })
	if rows := s.hierarchy.rows(); len(rows) != 1 || s.hierarchyRow(rows[0], 0, true).Disclosure != kit.DisclosureLeaf {
		t.Fatalf("a type with no subtypes: %+v", rows)
	}
}
