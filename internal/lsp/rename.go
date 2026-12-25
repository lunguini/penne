package lsp

import (
	"context"
	"errors"

	"go.lsp.dev/protocol"

	"github.com/lunguini/penne/internal/lang"
)

// ErrRenameUnsupported is what a rename request returns from a server
// that offers none.
var ErrRenameUnsupported = errors.New("language server does not offer rename")

// RenameQuery asks to rename the symbol at q.At to NewName, in a document
// version the server has already synced.
type RenameQuery struct {
	PositionQuery
	NewName string
}

// Rename asks the server for the edits that rename the symbol at q.At, and
// what refers to it in any file, to q.NewName, after q.Version of q.URI
// has synced.
func (s *Service) Rename(ctx context.Context, q RenameQuery) (WorkspaceEdit, error) {
	answers, refused, err := together(ctx, s, lang.Rename, whole(s, func(ctx context.Context, s *Service) (WorkspaceEdit, error) { return s.renameOne(ctx, q) }))
	if err != nil {
		return WorkspaceEdit{}, err
	}
	if len(answers) == 1 && refused == nil {
		return answers[0], nil
	}
	out := mergeEdits(answers)
	if len(out.Files) == 0 && refused != nil {
		return WorkspaceEdit{}, refused
	}
	return out, nil
}

func (s *Service) renameOne(ctx context.Context, q RenameQuery) (WorkspaceEdit, error) {
	c, err := s.whenSynced(ctx, q.URI, q.Version)
	if err != nil {
		return WorkspaceEdit{}, err
	}
	if !c.rename {
		return WorkspaceEdit{}, ErrRenameUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	result, err := c.server.Rename(ctx, &protocol.RenameParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: c.identifier(q.URI), Position: protocolPosition(q.At),
		},
		NewName: q.NewName,
	})
	if err != nil || result == nil {
		return WorkspaceEdit{}, err
	}
	return workspaceEdit(*result)
}
