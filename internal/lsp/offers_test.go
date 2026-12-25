package lsp

import (
	"context"
	"errors"
	"image/color"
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
	if _, err := service.TypeDefinition(within(t), q); !errors.Is(err, ErrNotOffered) {
		t.Errorf("type definition = %v", err)
	}
	if _, err := service.Declaration(within(t), q); !errors.Is(err, ErrNotOffered) {
		t.Errorf("declaration = %v", err)
	}
	for name, ask := range map[string]func() error{
		"highlights": func() error { _, err := service.Highlights(within(t), q); return err },
		"links":      func() error { _, err := service.Links(within(t), fileURI, 2); return err },
		"colors":     func() error { _, err := service.Colors(within(t), fileURI, 2); return err },
		"notations":  func() error { _, err := service.ColorNotations(within(t), fileURI, 2, Color{}); return err },
		"a range format": func() error {
			_, err := service.RangeFormatting(within(t), DocumentQuery{URI: fileURI, Version: 2}, Range{})
			return err
		},
	} {
		if err := ask(); !errors.Is(err, ErrNotOffered) {
			t.Errorf("%s = %v", name, err)
		}
	}
	for _, m := range []string{protocol.MethodTextDocumentTypeDefinition, protocol.MethodTextDocumentDeclaration, protocol.MethodTextDocumentDocumentHighlight,
		protocol.MethodTextDocumentDocumentLink, protocol.MethodTextDocumentDocumentColor, protocol.MethodTextDocumentRangeFormatting} {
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

// Two servers' highlights, links and colors are joined, each place once; a
// range is formatted by the document's own server alone.
func TestReadingOfTwoServers(t *testing.T) {
	t.Parallel()
	vue, ts := lsptest.New(), lsptest.New()
	marks := func(places ...protocol.Range) func(context.Context, *protocol.DocumentHighlightParams) ([]protocol.DocumentHighlight, error) {
		return func(context.Context, *protocol.DocumentHighlightParams) ([]protocol.DocumentHighlight, error) {
			var out []protocol.DocumentHighlight
			for _, r := range places {
				out = append(out, protocol.DocumentHighlight{Range: r, Kind: protocol.DocumentHighlightKindWrite})
			}
			return out, nil
		}
	}
	vue.Highlights, ts.Highlights = marks(protoRange(1, 2, 1, 4)), marks(protoRange(1, 2, 1, 4), protoRange(2, 0, 2, 2))
	vue.Colors = func(context.Context, *protocol.DocumentColorParams) ([]protocol.ColorInformation, error) {
		return []protocol.ColorInformation{{Range: protoRange(1, 0, 1, 3), Color: protocol.Color{Red: 1, Green: 0.5, Alpha: 2}}}, nil
	}
	edits := func(text string) func(context.Context, *protocol.DocumentRangeFormattingParams) ([]protocol.TextEdit, error) {
		return func(context.Context, *protocol.DocumentRangeFormattingParams) ([]protocol.TextEdit, error) {
			return []protocol.TextEdit{{Range: protoRange(1, 0, 1, 2), NewText: text}}, nil
		}
	}
	vue.RangeFormatting, ts.RangeFormatting = edits("vue"), edits("ts")
	s, events := pair(t, vue, ts)
	if got := waitEvent(t, events, EventReady).Offers; !got.RangeFormatting || !got.Colors || got.Links {
		t.Fatalf("offers = %+v", got)
	}
	if got, err := s.Highlights(within(t), PositionQuery{URI: vueURI, Version: 1}); err != nil || len(got) != 2 || !got[0].Write {
		t.Errorf("highlights = %+v, %v", got, err)
	}
	if got, err := s.Colors(within(t), vueURI, 1); err != nil || len(got) != 1 || got[0].Color != (color.NRGBA{0xff, 0x80, 0, 0xff}) {
		t.Errorf("colors = %+v, %v", got, err)
	}
	if got, err := s.RangeFormatting(within(t), DocumentQuery{URI: vueURI, Version: 1}, Range{}); err != nil || len(got) != 1 || got[0].NewText != "vue" {
		t.Errorf("format = %+v, %v", got, err)
	}
	if n := len(ts.Messages(protocol.MethodTextDocumentRangeFormatting)); n != 0 {
		t.Error("TypeScript's server was asked to format a component")
	}
}

// TypeScript's language server calls every use a read; the tsserver behind it
// tells, and where that does not answer the server's word stands.
func TestTypeScriptWrites(t *testing.T) {
	t.Parallel()
	for _, answers := range []bool{true, false} {
		fake := lsptest.New()
		fake.Commands = []string{commandTSServerRequest}
		fake.Highlights = func(context.Context, *protocol.DocumentHighlightParams) ([]protocol.DocumentHighlight, error) {
			return []protocol.DocumentHighlight{{Range: protoRange(1, 4, 1, 8), Kind: protocol.DocumentHighlightKindRead}}, nil
		}
		fake.ExecuteCommand = func(_ context.Context, params *protocol.ExecuteCommandParams, _ protocol.Client) (protocol.LSPAny, error) {
			if len(params.Arguments) != 2 || string(params.Arguments[0]) != `"documentHighlights"` || !answers {
				return nil, errors.New("no")
			}
			return protocol.LSPAny(`{"body":[{"file":"main.go","highlightSpans":[{"start":{"line":2,"offset":5},"end":{"line":2,"offset":9},"kind":"writtenReference"}]}]}`), nil
		}
		service, fileURI := navigating(t, fake)
		got, err := service.Highlights(within(t), PositionQuery{URI: fileURI, Version: 2, At: Position{Line: 1, Character: 4}})
		if want := []Highlight{{Range: Range{Start: Position{1, 4}, End: Position{1, 8}}, Write: answers}}; err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("tsserver answers %v: %+v, %v", answers, got, err)
		}
	}
}

func testText(lines ...string) buffer.Text { return buffer.New(lines) }
