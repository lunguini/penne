package lsp

import (
	"context"
	"errors"

	"go.lsp.dev/protocol"
)

var (
	ErrDefinitionUnsupported     = errors.New("language server does not offer definition")
	ErrImplementationUnsupported = errors.New("language server does not offer implementation")
	ErrReferencesUnsupported     = errors.New("language server does not offer references")
)

// PositionQuery asks about a symbol in a document version the server has
// already synced.
type PositionQuery struct {
	URI     string
	Version int32
	At      Position
}

// ReferenceQuery asks for references, optionally including the declaration.
type ReferenceQuery struct {
	PositionQuery
	IncludeDeclaration bool
}

// Location is a file and range returned by a definition or references
// request. URI is kept as the server sent it; Range uses UTF-16 columns.
type Location struct {
	URI   string
	Range Range
}

// Definition asks the server for the definition at q.At after q.Version of
// q.URI has synced. It accepts both Locations and DefinitionLinks.
func (s *Service) Definition(ctx context.Context, q PositionQuery) ([]Location, error) {
	return joined(ctx, s, func(l Location) Location { return l }, func(ctx context.Context, s *Service) ([]Location, error) { return s.definitionOne(ctx, q) })
}

func (s *Service) definitionOne(ctx context.Context, q PositionQuery) ([]Location, error) {
	c, err := s.whenSynced(ctx, q.URI, q.Version)
	if err != nil {
		return nil, err
	}
	return c.definitionRequest(ctx, q)
}

// Implementation asks the server for the implementations of the symbol at
// q.At after q.Version of q.URI has synced. It accepts both Locations and
// DefinitionLinks, like Definition.
func (s *Service) Implementation(ctx context.Context, q PositionQuery) ([]Location, error) {
	return joined(ctx, s, func(l Location) Location { return l }, func(ctx context.Context, s *Service) ([]Location, error) { return s.implementationOne(ctx, q) })
}

func (s *Service) implementationOne(ctx context.Context, q PositionQuery) ([]Location, error) {
	c, err := s.whenSynced(ctx, q.URI, q.Version)
	if err != nil {
		return nil, err
	}
	return c.implementationRequest(ctx, q)
}

// TypeDefinition asks the server for the definition of the type of what is at
// q.At, as Definition does for the name.
func (s *Service) TypeDefinition(ctx context.Context, q PositionQuery) ([]Location, error) {
	return s.places(ctx, q, func(ctx context.Context, c *client, at protocol.TextDocumentPositionParams) ([]Location, error) {
		if !c.offers.TypeDefinition {
			return nil, ErrTypeDefinitionUnsupported
		}
		result, err := c.server.TypeDefinition(ctx, &protocol.TypeDefinitionParams{TextDocumentPositionParams: at})
		return definitionLocations(result), err
	})
}

// Declaration asks the server for the declaration of the name at q.At, where
// it tells that from the definition: a C function's in its header.
func (s *Service) Declaration(ctx context.Context, q PositionQuery) ([]Location, error) {
	return s.places(ctx, q, func(ctx context.Context, c *client, at protocol.TextDocumentPositionParams) ([]Location, error) {
		if !c.offers.Declaration {
			return nil, ErrDeclarationUnsupported
		}
		result, err := c.server.Declaration(ctx, &protocol.DeclarationParams{TextDocumentPositionParams: at})
		if links, ok := result.(protocol.DeclarationLinkSlice); ok {
			out := make([]Location, len(links))
			for i, link := range links {
				out[i] = Location{URI: string(link.TargetURI), Range: rangeFrom(link.TargetSelectionRange)}
			}
			return out, err
		}
		places, _ := result.(protocol.DefinitionResult)
		return definitionLocations(places), err
	})
}

// places asks every server of s's documents for a name's places, each once.
func (s *Service) places(ctx context.Context, q PositionQuery, ask func(context.Context, *client, protocol.TextDocumentPositionParams) ([]Location, error)) ([]Location, error) {
	return joined(ctx, s, func(l Location) Location { return l }, func(ctx context.Context, s *Service) ([]Location, error) {
		c, err := s.whenSynced(ctx, q.URI, q.Version)
		if err != nil {
			return nil, err
		}
		ctx, cancel := patiently(ctx)
		defer cancel()
		return ask(ctx, c, protocol.TextDocumentPositionParams{TextDocument: c.identifier(q.URI), Position: protocolPosition(q.At)})
	})
}

// References asks the server for the references at q.At after q.Version of
// q.URI has synced.
func (s *Service) References(ctx context.Context, q ReferenceQuery) ([]Location, error) {
	return joined(ctx, s, func(l Location) Location { return l }, whole(s, func(ctx context.Context, s *Service) ([]Location, error) { return s.referencesOne(ctx, q) }))
}

func (s *Service) referencesOne(ctx context.Context, q ReferenceQuery) ([]Location, error) {
	c, err := s.whenSynced(ctx, q.URI, q.Version)
	if err != nil {
		return nil, err
	}
	return c.referencesRequest(ctx, q)
}

func (c *client) definitionRequest(ctx context.Context, q PositionQuery) ([]Location, error) {
	if !c.definition {
		return nil, ErrDefinitionUnsupported
	}
	ctx, cancel := patiently(ctx)
	defer cancel()
	result, err := c.server.Definition(ctx, &protocol.DefinitionParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: c.identifier(q.URI), Position: protocolPosition(q.At),
		},
	})
	if err != nil {
		return nil, err
	}
	return definitionLocations(result), nil
}

func (c *client) implementationRequest(ctx context.Context, q PositionQuery) ([]Location, error) {
	if !c.implementation {
		return nil, ErrImplementationUnsupported
	}
	ctx, cancel := patiently(ctx)
	defer cancel()
	result, err := c.server.Implementation(ctx, &protocol.ImplementationParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: c.identifier(q.URI), Position: protocolPosition(q.At),
		},
	})
	if err != nil {
		return nil, err
	}
	return definitionLocations(result), nil
}

func (c *client) referencesRequest(ctx context.Context, q ReferenceQuery) ([]Location, error) {
	if !c.references {
		return nil, ErrReferencesUnsupported
	}
	ctx, cancel := patiently(ctx)
	defer cancel()
	result, err := c.server.References(ctx, &protocol.ReferenceParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: c.identifier(q.URI), Position: protocolPosition(q.At),
		},
		Context: protocol.ReferenceContext{IncludeDeclaration: q.IncludeDeclaration},
	})
	if err != nil {
		return nil, err
	}
	return referenceLocations(result), nil
}

func definitionLocations(result protocol.DefinitionResult) []Location {
	var out []Location
	switch locations := result.(type) {
	case *protocol.Location:
		if locations != nil {
			out = append(out, location(*locations))
		}
	case protocol.LocationSlice:
		for _, loc := range locations {
			out = append(out, location(loc))
		}
	case protocol.DefinitionLinkSlice:
		for _, link := range locations {
			out = append(out, Location{URI: string(link.TargetURI), Range: rangeFrom(link.TargetSelectionRange)})
		}
	}
	return out
}

func referenceLocations(locations []protocol.Location) []Location {
	if len(locations) == 0 {
		return nil
	}
	out := make([]Location, 0, len(locations))
	for _, loc := range locations {
		out = append(out, location(loc))
	}
	return out
}

func location(loc protocol.Location) Location {
	return Location{URI: string(loc.URI), Range: rangeFrom(loc.Range)}
}

// patiently is ctx for a request whose caller says how long it waits, else
// at most requestTimeout: a server's first answer in a project may take
// longer than any after it.
func patiently(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, bound := ctx.Deadline(); bound {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, requestTimeout)
}
