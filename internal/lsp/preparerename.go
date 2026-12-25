package lsp

import (
	"context"
	"errors"

	"go.lsp.dev/protocol"

	"github.com/lunguini/penne/internal/lang"
)

// ErrPrepareRenameUnsupported is PrepareRename of a server that does not say
// beforehand what can be renamed; ErrNotRenamed what one says that has
// nothing to rename there.
var (
	ErrPrepareRenameUnsupported = errors.New("language server does not say what can be renamed")
	ErrNotRenamed               = errors.New("there is nothing to rename here")
)

// RenameSpot is what a rename at a position would rename.
type RenameSpot struct {
	Range Range
	Text  string // what the new name starts as ("": the text at Range)
	Word  bool   // the word at the position, by the editor's own rules: Range is not set
}

// preparedRename is each of the shapes the answer comes in: a range, one
// with a text for the field, or the editor's own word.
type preparedRename struct {
	Start           *protocol.Position `json:"start"`
	End             *protocol.Position `json:"end"`
	Range           *protocol.Range    `json:"range"`
	Placeholder     string             `json:"placeholder"`
	DefaultBehavior bool               `json:"defaultBehavior"`
}

// PrepareRename asks what a rename at q.At would rename. An error a server
// gives in words says why nothing can be.
func (s *Service) PrepareRename(ctx context.Context, q PositionQuery) (RenameSpot, error) {
	answers, _, err := together(ctx, s, lang.Rename, whole(s, func(ctx context.Context, s *Service) (RenameSpot, error) { return s.prepareRenameOne(ctx, q) }))
	if err != nil {
		return RenameSpot{}, err
	}
	return answers[0], nil
}

func (s *Service) prepareRenameOne(ctx context.Context, q PositionQuery) (RenameSpot, error) {
	c, err := s.whenSynced(ctx, q.URI, q.Version)
	if err != nil {
		return RenameSpot{}, err
	}
	if !c.preparesRename {
		return RenameSpot{}, ErrPrepareRenameUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	p, err := callCopied[preparedRename](ctx, c, protocol.MethodTextDocumentPrepareRename, &protocol.PrepareRenameParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{TextDocument: c.identifier(q.URI), Position: protocolPosition(q.At)},
	})
	switch {
	case err != nil:
		return RenameSpot{}, err
	case p.Range != nil:
		return RenameSpot{Range: rangeFrom(*p.Range), Text: p.Placeholder}, nil
	case p.Start != nil && p.End != nil:
		return RenameSpot{Range: rangeFrom(protocol.Range{Start: *p.Start, End: *p.End})}, nil
	case p.DefaultBehavior:
		return RenameSpot{Word: true}, nil
	}
	return RenameSpot{}, ErrNotRenamed
}
