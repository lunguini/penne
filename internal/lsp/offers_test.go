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

// A server is told which of these answers Penne takes, and is not asked for
// what it does not offer.
func TestOffers(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	service, fileURI := navigating(t, fake)
	var init protocol.InitializeParams
	decode(t, fake.WaitFor(t, "initialize", 1), &init)
	if text := init.Capabilities.TextDocument; text.TypeDefinition == nil || text.Declaration == nil {
		t.Fatalf("capabilities miss a request: %+v", text)
	}
	q := PositionQuery{URI: fileURI, Version: 2}
	if _, err := service.TypeDefinition(within(t), q); !errors.Is(err, ErrTypeDefinitionUnsupported) {
		t.Errorf("type definition = %v", err)
	}
	if _, err := service.Declaration(within(t), q); !errors.Is(err, ErrDeclarationUnsupported) {
		t.Errorf("declaration = %v", err)
	}
	for _, m := range []string{protocol.MethodTextDocumentTypeDefinition, protocol.MethodTextDocumentDeclaration} {
		if n := len(fake.Messages(m)); n != 0 {
			t.Errorf("%s sent %d times", m, n)
		}
	}
}

// A type's place comes as a location or a link, a declaration's likewise,
// and a server that is ready says that it offers both.
func TestTypeDefinitionAndDeclaration(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	header := uri.File(filepath.Join(t.TempDir(), "name.h"))
	fake.TypeDefinition = func(_ context.Context, params *protocol.TypeDefinitionParams) (protocol.DefinitionResult, error) {
		if params.Position != (protocol.Position{Line: 1, Character: 4}) {
			t.Errorf("asked at %+v", params.Position)
		}
		return &protocol.Location{URI: header, Range: protoRange(3, 5, 3, 8)}, nil
	}
	fake.Declaration = func(context.Context, *protocol.DeclarationParams) (protocol.DeclarationResult, error) {
		return protocol.DeclarationLinkSlice{{TargetURI: header, TargetRange: protoRange(3, 0, 4, 0), TargetSelectionRange: protoRange(3, 5, 3, 8)}}, nil
	}
	service, _, events := startService(t, fake)
	service.Sync(string(header), "c", testText("a", "b"), 1)
	if got := waitEvent(t, events, EventReady).Offers; !got.TypeDefinition || !got.Declaration {
		t.Fatalf("offers = %+v", got)
	}
	want := []Location{{URI: string(header), Range: Range{Start: Position{3, 5}, End: Position{3, 8}}}}
	q := PositionQuery{URI: string(header), Version: 1, At: Position{Line: 1, Character: 4}}
	for name, ask := range map[string]func(context.Context, PositionQuery) ([]Location, error){"type definition": service.TypeDefinition, "declaration": service.Declaration} {
		if got, err := ask(within(t), q); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %+v, %v", name, got, err)
		}
	}
}

// Of a document's two servers the one that offers a request answers it.
func TestTypeDefinitionOfTwoServers(t *testing.T) {
	t.Parallel()
	vue, ts := lsptest.New(), lsptest.New()
	ts.TypeDefinition = func(context.Context, *protocol.TypeDefinitionParams) (protocol.DefinitionResult, error) {
		return protocol.LocationSlice{at("file:///shop/item.ts", 2, 10)}, nil
	}
	s, _ := pair(t, vue, ts)
	got, err := s.TypeDefinition(within(t), PositionQuery{URI: vueURI, Version: 1})
	if err != nil || len(got) != 1 || got[0].URI != "file:///shop/item.ts" {
		t.Fatalf("type definition = %+v, %v", got, err)
	}
	if n := len(vue.Messages(protocol.MethodTextDocumentTypeDefinition)); n != 0 {
		t.Fatalf("Vue's server was asked %d times", n)
	}
}

func testText(lines ...string) buffer.Text { return buffer.New(lines) }
