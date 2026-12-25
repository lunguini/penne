package lsp

import (
	"context"
	"errors"
	"image/color"
	"math"

	"go.lsp.dev/protocol"

	"github.com/lunguini/penne/internal/lang"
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
	Links          bool
	Colors         bool
	// RangeFormatting is of the one server that formats.
	RangeFormatting bool
}

// Or is what one server of a document (o) or another beside it offers. Which
// formats is not said by both: it stays o's.
func (o Offers) Or(other Offers) Offers {
	return Offers{
		RangeFormatting: o.RangeFormatting,
		TypeDefinition:  o.TypeDefinition || other.TypeDefinition,
		Declaration:     o.Declaration || other.Declaration,
		Highlights:      o.Highlights || other.Highlights,
		Links:           o.Links || other.Links,
		Colors:          o.Colors || other.Colors,
	}
}

// offerCapabilities tells a server Penne takes these requests' answers.
func offerCapabilities(cs *protocol.ClientCapabilities) {
	no, yes := boolPointer(false), boolPointer(true)
	cs.TextDocument.TypeDefinition = &protocol.TypeDefinitionClientCapabilities{DynamicRegistration: no, LinkSupport: yes}
	cs.TextDocument.Declaration = &protocol.DeclarationClientCapabilities{DynamicRegistration: no, LinkSupport: yes}
	cs.TextDocument.RangeFormatting = &protocol.DocumentRangeFormattingClientCapabilities{DynamicRegistration: no}
	cs.TextDocument.DocumentLink = &protocol.DocumentLinkClientCapabilities{DynamicRegistration: no}
	cs.TextDocument.ColorProvider = &protocol.DocumentColorClientCapabilities{DynamicRegistration: no}
	cs.TextDocument.DocumentHighlight = &protocol.DocumentHighlightClientCapabilities{DynamicRegistration: no}
}

// offersOf reads them from a server's capabilities.
func offersOf(cs protocol.ServerCapabilities) Offers {
	return Offers{
		TypeDefinition:  served(cs.TypeDefinitionProvider),
		Declaration:     served(cs.DeclarationProvider),
		RangeFormatting: served(cs.DocumentRangeFormattingProvider),
		Highlights:      served(cs.DocumentHighlightProvider),
		Links:           cs.DocumentLinkProvider != nil,
		Colors:          served(cs.ColorProvider),
	}
}

// offered asks every server of s's documents that offers a request, once it
// has version of the document at u: their answers' items, each once by key.
func offered[T any, K comparable](ctx context.Context, s *Service, f lang.Feature, u string, version int32, offers func(Offers) bool, key func(T) K, ask func(context.Context, *client) ([]T, error)) ([]T, error) {
	return joined(ctx, s, f, key, func(ctx context.Context, s *Service) ([]T, error) {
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
	return offered(ctx, s, lang.Highlights, q.URI, q.Version, func(o Offers) bool { return o.Highlights }, func(h Highlight) Range { return h.Range }, func(ctx context.Context, c *client) ([]Highlight, error) {
		if c.typescript {
			if out, err := c.tsHighlights(ctx, q); err == nil {
				return out, nil
			}
		}
		found, err := callCopied[[]protocol.DocumentHighlight](ctx, c, protocol.MethodTextDocumentDocumentHighlight, &protocol.DocumentHighlightParams{TextDocumentPositionParams: c.position(q)})
		out := make([]Highlight, len(found))
		for i, h := range found {
			out[i] = Highlight{Range: rangeFrom(h.Range), Write: h.Kind == protocol.DocumentHighlightKindWrite}
		}
		return out, err
	})
}

// Link is a part of a document that leads somewhere: a web address, or a
// file, whose fragment may name a place in it.
type Link struct {
	Range  Range
	Target string
}

// Links asks for the links in version of the document at u. One whose target
// the server would have to be asked for again is left out: no server Penne
// runs has them.
func (s *Service) Links(ctx context.Context, u string, version int32) ([]Link, error) {
	return offered(ctx, s, lang.Links, u, version, func(o Offers) bool { return o.Links }, func(l Link) Range { return l.Range }, func(ctx context.Context, c *client) ([]Link, error) {
		found, err := callCopied[[]protocol.DocumentLink](ctx, c, protocol.MethodTextDocumentDocumentLink, &protocol.DocumentLinkParams{TextDocument: c.identifier(u)})
		var out []Link
		for _, l := range found {
			if l.Target != nil && *l.Target != "" {
				out = append(out, Link{Range: rangeFrom(l.Range), Target: string(*l.Target)})
			}
		}
		return out, err
	})
}

// Color is a color written in a document.
type Color struct {
	Range Range
	Color color.NRGBA
	value protocol.Color // as the server has it, finer than a byte a part
}

// Colors asks for the colors in version of the document at u.
func (s *Service) Colors(ctx context.Context, u string, version int32) ([]Color, error) {
	return offered(ctx, s, lang.Colors, u, version, offersColors, func(c Color) Range { return c.Range }, func(ctx context.Context, c *client) ([]Color, error) {
		found, err := callCopied[[]protocol.ColorInformation](ctx, c, protocol.MethodTextDocumentDocumentColor, &protocol.DocumentColorParams{TextDocument: c.identifier(u)})
		out := make([]Color, len(found))
		for i, f := range found {
			part := func(v float64) uint8 { return uint8(math.Round(255 * min(max(v, 0), 1))) }
			out[i] = Color{Range: rangeFrom(f.Range), value: f.Color, Color: color.NRGBA{R: part(f.Color.Red), G: part(f.Color.Green), B: part(f.Color.Blue), A: part(f.Color.Alpha)}}
		}
		return out, err
	})
}

func offersColors(o Offers) bool { return o.Colors }

// ColorNotation is another way to write a color, and the edits that do.
type ColorNotation struct {
	Label string
	Edits []TextEdit
}

// ColorNotations asks how else color c, of version of the document at u, can
// be written.
func (s *Service) ColorNotations(ctx context.Context, u string, version int32, at Color) ([]ColorNotation, error) {
	return offered(ctx, s, lang.Colors, u, version, offersColors, func(n ColorNotation) string { return n.Label }, func(ctx context.Context, c *client) ([]ColorNotation, error) {
		found, err := callCopied[[]protocol.ColorPresentation](ctx, c, protocol.MethodTextDocumentColorPresentation, &protocol.ColorPresentationParams{
			TextDocument: c.identifier(u), Color: at.value, Range: protocolRange(at.Range),
		})
		out := make([]ColorNotation, len(found))
		for i, f := range found {
			edit := TextEdit{Range: at.Range, NewText: f.Label}
			if f.TextEdit.NewText != "" {
				edit = textEdits([]protocol.TextEdit{f.TextEdit})[0]
			}
			out[i] = ColorNotation{Label: f.Label, Edits: append([]TextEdit{edit}, textEdits(f.AdditionalTextEdits)...)}
		}
		return out, err
	})
}
