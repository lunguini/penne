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
// the document's LSP coordinates (UTF-16).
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
		Options: protocol.FormattingOptions{
			TabSize:      q.TabSize,
			InsertSpaces: q.InsertSpaces,
		},
	})
	if err != nil {
		return nil, err
	}
	return textEdits(result), nil
}

func formattingServed(value protocol.DocumentFormattingProvider) bool {
	switch provider := value.(type) {
	case protocol.Boolean:
		return bool(provider)
	case *protocol.DocumentFormattingOptions:
		return provider != nil
	}
	return false
}
