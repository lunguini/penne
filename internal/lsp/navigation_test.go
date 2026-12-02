package lsp

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

func navigating(t *testing.T, fake *lsptest.Server) (*Service, string) {
	t.Helper()
	service, _, events := startService(t, fake)
	fileURI := string(uri.File(filepath.Join(service.root, "main.go")))
	service.Sync(fileURI, "go", buffer.New([]string{"package p", "var name = name"}), 2)
	waitEvent(t, events, EventReady)
	return service, fileURI
}

func TestDefinitionAndReferencesRequests(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	otherURI := uri.File(filepath.Join(t.TempDir(), "other.go"))
	definitionAt := protocol.Position{Line: 1, Character: 11}
	var gotDefinition *protocol.DefinitionParams
	fake.Definition = func(_ context.Context, params *protocol.DefinitionParams) (protocol.DefinitionResult, error) {
		gotDefinition = params
		return protocol.DefinitionLinkSlice{{
			TargetURI:            otherURI,
			TargetRange:          protoRange(3, 4, 3, 8),
			TargetSelectionRange: protoRange(3, 5, 3, 8),
		}}, nil
	}
	var gotReferences *protocol.ReferenceParams
	fake.References = func(_ context.Context, params *protocol.ReferenceParams) ([]protocol.Location, error) {
		gotReferences = params
		return []protocol.Location{{URI: otherURI, Range: protoRange(3, 5, 3, 8)}}, nil
	}
	service, fileURI := navigating(t, fake)

	var init protocol.InitializeParams
	decode(t, fake.WaitFor(t, "initialize", 1), &init)
	text := init.Capabilities.TextDocument
	if text.Definition == nil || text.Definition.DynamicRegistration == nil || *text.Definition.DynamicRegistration || text.Definition.LinkSupport == nil || !*text.Definition.LinkSupport {
		t.Fatalf("definition capabilities = %+v", text.Definition)
	}
	if text.References == nil || text.References.DynamicRegistration == nil || *text.References.DynamicRegistration {
		t.Fatalf("references capabilities = %+v", text.References)
	}

	got, err := service.Definition(context.Background(), PositionQuery{URI: fileURI, Version: 2, At: Position{Line: 1, Character: 11}})
	if err != nil {
		t.Fatal(err)
	}
	fake.WaitFor(t, "textDocument/definition", 1)
	want := []Location{{URI: otherURI.String(), Range: Range{Start: Position{Line: 3, Character: 5}, End: Position{Line: 3, Character: 8}}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Definition = %+v, want %+v", got, want)
	}
	if gotDefinition == nil || gotDefinition.Position != definitionAt || string(gotDefinition.TextDocument.URI) != fileURI {
		t.Fatalf("definition params = %+v", gotDefinition)
	}

	refs, err := service.References(context.Background(), ReferenceQuery{PositionQuery: PositionQuery{URI: fileURI, Version: 2, At: Position{Line: 1, Character: 11}}, IncludeDeclaration: true})
	if err != nil {
		t.Fatal(err)
	}
	fake.WaitFor(t, "textDocument/references", 1)
	if !reflect.DeepEqual(refs, want) {
		t.Fatalf("References = %+v, want %+v", refs, want)
	}
	if gotReferences == nil || gotReferences.Position != definitionAt || !gotReferences.Context.IncludeDeclaration {
		t.Fatalf("references params = %+v", gotReferences)
	}
}

func TestDefinitionAndReferencesUnsupported(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Defines, fake.ReferencesEnabled = false, false
	service, fileURI := navigating(t, fake)
	q := PositionQuery{URI: fileURI, Version: 2}
	if _, err := service.Definition(context.Background(), q); !errors.Is(err, ErrDefinitionUnsupported) {
		t.Fatalf("Definition error = %v", err)
	}
	if _, err := service.References(context.Background(), ReferenceQuery{PositionQuery: q}); !errors.Is(err, ErrReferencesUnsupported) {
		t.Fatalf("References error = %v", err)
	}
	if n := len(fake.Messages("textDocument/definition")) + len(fake.Messages("textDocument/references")); n != 0 {
		t.Fatalf("unsupported requests sent %d protocol messages", n)
	}
}
