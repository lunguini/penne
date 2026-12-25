package lsp

import (
	"context"
	"errors"

	"go.lsp.dev/protocol"
)

// ErrFormattingUnsupported is what a formatting request returns from a
// server that offers none.
var ErrFormattingUnsupported = errors.New("language server does not offer formatting")

// DocumentQuery names a document version the server must have synced first,
// and how it formats: the tab size and whether a tab is spaces (the
// editor's settings).
type DocumentQuery struct {
	URI          string
	Version      int32
	TabSize      uint32
	InsertSpaces bool
}

// Formatting asks the server to format the whole document; the edits are in
// the document's LSP coordinates (UTF-16). Of two servers it is s's own: the
// other knows only a part of the document.
func (s *Service) Formatting(ctx context.Context, q DocumentQuery) ([]TextEdit, error) {
	c, err := s.whenSynced(ctx, q.URI, q.Version)
	if err != nil {
		return nil, err
	}
	if !c.formatting {
		return nil, ErrFormattingUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	result, err := c.server.Formatting(ctx, &protocol.DocumentFormattingParams{
		TextDocument: c.identifier(q.URI),
		Options:      q.options(),
	})
	if err != nil {
		return nil, err
	}
	return textEdits(result), nil
}

// RangeFormatting is Formatting for r alone, from a server that offers it
// (Offers.RangeFormatting).
func (s *Service) RangeFormatting(ctx context.Context, q DocumentQuery, r Range) ([]TextEdit, error) {
	c, err := s.whenSynced(ctx, q.URI, q.Version)
	if err != nil {
		return nil, err
	}
	if !c.offers.RangeFormatting {
		return nil, ErrNotOffered
	}
	ctx, cancel := patiently(ctx)
	defer cancel()
	result, err := c.server.RangeFormatting(ctx, &protocol.DocumentRangeFormattingParams{TextDocument: c.identifier(q.URI), Range: protocolRange(r), Options: q.options()})
	if err != nil {
		return nil, err
	}
	return textEdits(result), nil
}

func (q DocumentQuery) options() protocol.FormattingOptions {
	return protocol.FormattingOptions{TabSize: q.TabSize, InsertSpaces: q.InsertSpaces}
}
