package lsp

import (
	"context"
	"errors"

	"go.lsp.dev/protocol"
)

// ErrNotOffered is a request a server does not offer (Offers).
var ErrNotOffered = errors.New("language server does not offer this")

// Offers is what a server says it answers, of the requests the app makes by
// itself or shows a command for only where there is an answer: it comes with
// EventReady, so that nothing is asked to find out.
type Offers struct {
	TypeDefinition bool
	Declaration    bool // told from the definition (C, C++, Rust)
	Highlights     bool
	// RangeFormatting is of the service's own server alone, as formatting is.
	RangeFormatting bool
}

// Or is what a document's own server (o) or the one beside it offers.
func (o Offers) Or(other Offers) Offers {
	return Offers{
		RangeFormatting: o.RangeFormatting,
		TypeDefinition:  o.TypeDefinition || other.TypeDefinition,
		Declaration:     o.Declaration || other.Declaration,
		Highlights:      o.Highlights || other.Highlights,
	}
}

// offerCapabilities tells a server Penne takes these requests' answers.
func offerCapabilities(cs *protocol.ClientCapabilities) {
	no, yes := boolPointer(false), boolPointer(true)
	cs.TextDocument.TypeDefinition = &protocol.TypeDefinitionClientCapabilities{DynamicRegistration: no, LinkSupport: yes}
	cs.TextDocument.Declaration = &protocol.DeclarationClientCapabilities{DynamicRegistration: no, LinkSupport: yes}
	cs.TextDocument.RangeFormatting = &protocol.DocumentRangeFormattingClientCapabilities{DynamicRegistration: no}
	cs.TextDocument.DocumentHighlight = &protocol.DocumentHighlightClientCapabilities{DynamicRegistration: no}
}

// offersOf reads them from a server's capabilities.
func offersOf(cs protocol.ServerCapabilities) Offers {
	return Offers{
		TypeDefinition:  served(cs.TypeDefinitionProvider),
		Declaration:     served(cs.DeclarationProvider),
		RangeFormatting: served(cs.DocumentRangeFormattingProvider),
		Highlights:      served(cs.DocumentHighlightProvider),
	}
}

// offered asks every server of s's documents that offers a request, once it
// has version of the document at u: their answers' items, each once by key.
func offered[T any, K comparable](ctx context.Context, s *Service, u string, version int32, offers func(Offers) bool, key func(T) K, ask func(context.Context, *client) ([]T, error)) ([]T, error) {
	return joined(ctx, s, key, func(ctx context.Context, s *Service) ([]T, error) {
		c, err := s.whenSynced(ctx, u, version)
		if err != nil {
			return nil, err
		}
		if !offers(c.offers) {
			return nil, ErrNotOffered
		}
		ctx, cancel := patiently(ctx)
		defer cancel()
		return ask(ctx, c)
	})
}

func (c *client) position(q PositionQuery) protocol.TextDocumentPositionParams {
	return protocol.TextDocumentPositionParams{TextDocument: c.identifier(q.URI), Position: protocolPosition(q.At)}
}

// Highlight is a place in a document of the name at a position, Write where
// it is given a value.
type Highlight struct {
	Range Range
	Write bool
}

// Highlights asks where in its document the name at q.At is used.
func (s *Service) Highlights(ctx context.Context, q PositionQuery) ([]Highlight, error) {
	return offered(ctx, s, q.URI, q.Version, func(o Offers) bool { return o.Highlights }, func(h Highlight) Range { return h.Range }, func(ctx context.Context, c *client) ([]Highlight, error) {
		found, err := callCopied[[]protocol.DocumentHighlight](ctx, c, protocol.MethodTextDocumentDocumentHighlight, &protocol.DocumentHighlightParams{TextDocumentPositionParams: c.position(q)})
		out := make([]Highlight, len(found))
		for i, h := range found {
			out[i] = Highlight{Range: rangeFrom(h.Range), Write: h.Kind == protocol.DocumentHighlightKindWrite}
		}
		return out, err
	})
}
