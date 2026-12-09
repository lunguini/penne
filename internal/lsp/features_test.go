package lsp

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// Penne tells a server it takes workspace symbols, both hierarchies and
// inlay hints with their refresh.
func TestFeatureCapabilities(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	navigating(t, fake)
	var init protocol.InitializeParams
	decode(t, fake.WaitFor(t, "initialize", 1), &init)
	cs := init.Capabilities
	if cs.Workspace.Symbol == nil || cs.TextDocument.CallHierarchy == nil || cs.TextDocument.TypeHierarchy == nil || cs.TextDocument.InlayHint == nil {
		t.Fatalf("capabilities miss a feature: %+v %+v", cs.Workspace, cs.TextDocument)
	}
	if r := cs.Workspace.InlayHint; r == nil || r.RefreshSupport == nil || !*r.RefreshSupport {
		t.Fatalf("inlay hint refresh = %+v", r)
	}
}

// A server that offers none of them is not asked.
func TestFeaturesUnsupported(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	service, fileURI := navigating(t, fake)
	ctx := context.Background()
	q := PositionQuery{URI: fileURI, Version: 2}
	if _, err := service.WorkspaceSymbols(ctx, "x"); !errors.Is(err, ErrWorkspaceSymbolsUnsupported) {
		t.Errorf("workspace symbols = %v", err)
	}
	if _, err := service.PrepareCallHierarchy(ctx, q); !errors.Is(err, ErrCallHierarchyUnsupported) {
		t.Errorf("call hierarchy = %v", err)
	}
	if _, err := service.PrepareTypeHierarchy(ctx, q); !errors.Is(err, ErrTypeHierarchyUnsupported) {
		t.Errorf("type hierarchy = %v", err)
	}
	if _, err := service.InlayHints(ctx, RangeQuery{URI: fileURI, Version: 2}); !errors.Is(err, ErrInlayHintsUnsupported) {
		t.Errorf("inlay hints = %v", err)
	}
	if _, err := service.IncomingCalls(ctx, HierarchyItem{}); !errors.Is(err, ErrCallHierarchyUnsupported) {
		t.Errorf("incoming calls of a foreign item = %v", err)
	}
	for _, m := range []string{protocol.MethodWorkspaceSymbol, protocol.MethodTextDocumentPrepareCallHierarchy, protocol.MethodTextDocumentPrepareTypeHierarchy, protocol.MethodTextDocumentInlayHint} {
		if n := len(fake.Messages(m)); n != 0 {
			t.Errorf("%s sent %d times", m, n)
		}
	}
}

func TestWorkspaceSymbols(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	other := uri.File(filepath.Join(t.TempDir(), "lib.py"))
	container := "lib"
	fake.WorkspaceSymbols = func(_ context.Context, params *protocol.WorkspaceSymbolParams) ([]protocol.SymbolInformation, error) {
		if params.Query != "Greet" {
			t.Errorf("query = %q", params.Query)
		}
		return []protocol.SymbolInformation{{
			BaseSymbolInformation: protocol.BaseSymbolInformation{Name: "Greeter", Kind: protocol.SymbolKindClass, ContainerName: &container},
			Location:              protocol.Location{URI: other, Range: protoRange(3, 6, 3, 13)},
		}}, nil
	}
	service, _ := navigating(t, fake)
	got, err := service.WorkspaceSymbols(context.Background(), "Greet")
	if err != nil {
		t.Fatal(err)
	}
	want := WorkspaceSymbol{Name: "Greeter", Kind: protocol.SymbolKindClass, Container: "lib", URI: string(other), Range: Range{Start: Position{3, 6}, End: Position{3, 13}}}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("symbols = %+v, want %+v", got, want)
	}
}

// Prepare gives items; asking for an item's callers and callees sends the
// item back as the server gave it (its data included).
func TestCallHierarchy(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	detail := "func()"
	item := protocol.CallHierarchyItem{Name: "run", Kind: protocol.SymbolKindFunction, Detail: &detail, Range: protoRange(4, 0, 8, 1), SelectionRange: protoRange(4, 5, 4, 8), Data: protocol.LSPAny(`{"id":7}`)}
	caller := protocol.CallHierarchyItem{Name: "main", Kind: protocol.SymbolKindFunction, Range: protoRange(10, 0, 12, 1), SelectionRange: protoRange(10, 5, 10, 9)}
	fake.PrepareCallHierarchy = func(_ context.Context, params *protocol.CallHierarchyPrepareParams) ([]protocol.CallHierarchyItem, error) {
		it := item
		it.URI = params.TextDocument.URI
		return []protocol.CallHierarchyItem{it}, nil
	}
	fake.IncomingCalls = func(_ context.Context, params *protocol.CallHierarchyIncomingCallsParams) ([]protocol.CallHierarchyIncomingCall, error) {
		if params.Item.Name == "run" && string(params.Item.Data) != `{"id":7}` {
			t.Errorf("incoming item = %+v", params.Item)
		}
		from := caller
		from.URI = params.Item.URI
		return []protocol.CallHierarchyIncomingCall{{From: from, FromRanges: []protocol.Range{protoRange(11, 1, 11, 4)}}}, nil
	}
	fake.OutgoingCalls = func(_ context.Context, params *protocol.CallHierarchyOutgoingCallsParams) ([]protocol.CallHierarchyOutgoingCall, error) {
		return []protocol.CallHierarchyOutgoingCall{{To: caller, FromRanges: []protocol.Range{protoRange(5, 1, 5, 5)}}}, nil
	}
	service, fileURI := navigating(t, fake)
	ctx := context.Background()
	items, err := service.PrepareCallHierarchy(ctx, PositionQuery{URI: fileURI, Version: 2, At: Position{Line: 4, Character: 6}})
	if err != nil || len(items) != 1 {
		t.Fatalf("prepare = %+v, %v", items, err)
	}
	if it := items[0]; it.Name != "run" || it.Detail != "func()" || it.URI != fileURI || it.Selection != (Range{Start: Position{4, 5}, End: Position{4, 8}}) {
		t.Fatalf("item = %+v", it)
	}
	in, err := service.IncomingCalls(ctx, items[0])
	if err != nil || len(in) != 1 || in[0].Item.Name != "main" || len(in[0].Ranges) != 1 || in[0].Ranges[0].Start != (Position{11, 1}) {
		t.Fatalf("incoming = %+v, %v", in, err)
	}
	out, err := service.OutgoingCalls(ctx, items[0])
	if err != nil || len(out) != 1 || out[0].Ranges[0].Start != (Position{5, 1}) {
		t.Fatalf("outgoing = %+v, %v", out, err)
	}
	// A caller's own callers are asked with it.
	if _, err := service.IncomingCalls(ctx, in[0].Item); err != nil {
		t.Fatal(err)
	}
	if n := len(fake.Messages(protocol.MethodCallHierarchyIncomingCalls)); n != 2 {
		t.Fatalf("incoming requests = %d", n)
	}
}

func TestTypeHierarchy(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	reader := protocol.TypeHierarchyItem{Name: "Reader", Kind: protocol.SymbolKindInterface, Range: protoRange(2, 0, 4, 1), SelectionRange: protoRange(2, 5, 2, 11)}
	file := protocol.TypeHierarchyItem{Name: "File", Kind: protocol.SymbolKindStruct, Range: protoRange(6, 0, 8, 1), SelectionRange: protoRange(6, 5, 6, 9)}
	fake.PrepareTypeHierarchy = func(_ context.Context, params *protocol.TypeHierarchyPrepareParams) ([]protocol.TypeHierarchyItem, error) {
		return []protocol.TypeHierarchyItem{file}, nil
	}
	fake.Supertypes = func(_ context.Context, params *protocol.TypeHierarchySupertypesParams) ([]protocol.TypeHierarchyItem, error) {
		if params.Item.Name != "File" {
			t.Errorf("supertypes of %q", params.Item.Name)
		}
		return []protocol.TypeHierarchyItem{reader}, nil
	}
	fake.Subtypes = func(_ context.Context, params *protocol.TypeHierarchySubtypesParams) ([]protocol.TypeHierarchyItem, error) {
		return nil, nil
	}
	service, fileURI := navigating(t, fake)
	ctx := context.Background()
	items, err := service.PrepareTypeHierarchy(ctx, PositionQuery{URI: fileURI, Version: 2})
	if err != nil || len(items) != 1 || items[0].Name != "File" {
		t.Fatalf("prepare = %+v, %v", items, err)
	}
	supers, err := service.Supertypes(ctx, items[0])
	if err != nil || len(supers) != 1 || supers[0].Name != "Reader" || supers[0].Kind != protocol.SymbolKindInterface {
		t.Fatalf("supertypes = %+v, %v", supers, err)
	}
	subs, err := service.Subtypes(ctx, supers[0])
	if err != nil || len(subs) != 0 {
		t.Fatalf("subtypes = %+v, %v", subs, err)
	}
	fake.WaitFor(t, protocol.MethodTypeHierarchySubtypes, 1)
}

// Hints come with their position, label (parts joined), kind and padding;
// an empty label is dropped. The server's refresh arrives as an event.
func TestInlayHintsAndRefresh(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	yes := true
	fake.InlayHints = func(_ context.Context, params *protocol.InlayHintParams) ([]protocol.InlayHint, error) {
		if params.Range != protoRange(0, 0, 5, 0) {
			t.Errorf("range = %+v", params.Range)
		}
		return []protocol.InlayHint{
			{Position: protocol.Position{Line: 1, Character: 8}, Label: protocol.String("int"), Kind: protocol.InlayHintKindType, PaddingLeft: &yes},
			{Position: protocol.Position{Line: 2, Character: 4}, Label: protocol.InlayHintLabelPartSlice{{Value: "na"}, {Value: "me:"}}, Kind: protocol.InlayHintKindParameter},
			{Position: protocol.Position{Line: 3}, Label: protocol.String(" ")},
		}, nil
	}
	service, _, events := startService(t, fake)
	fileURI := string(uri.File(filepath.Join(service.root, "main.go")))
	service.Sync(fileURI, "go", buffer.New([]string{"package p"}), 1)
	waitEvent(t, events, EventReady)
	got, err := service.InlayHints(context.Background(), RangeQuery{URI: fileURI, Version: 1, Range: Range{End: Position{Line: 5}}})
	if err != nil {
		t.Fatal(err)
	}
	want := []InlayHint{
		{At: Position{1, 8}, Label: "int", Kind: InlayType, PaddingLeft: true},
		{At: Position{2, 4}, Label: "name:", Kind: InlayParameter},
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("hints = %+v, want %+v", got, want)
	}
	if err := fake.RefreshInlayHints(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitEvent(t, events, EventInlayHintsRefresh)
}
