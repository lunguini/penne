package lsp

import (
	"cmp"
	"context"
	"errors"

	"go.lsp.dev/protocol"

	"github.com/lunguini/penne/internal/lang"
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
	Lines        uint32 // how many the document has, for a server that fixes instead of formatting
}

// Formatting asks the server to format the whole document; the edits are in
// the document's LSP coordinates (UTF-16). Of several servers one is asked
// (FormatWith), as two would undo each other's work. One that fixes all it
// can instead of formatting (ESLint) does that.
func (s *Service) Formatting(ctx context.Context, q DocumentQuery) ([]TextEdit, error) {
	s = s.formats()
	c, err := s.whenSynced(ctx, q.URI, q.Version)
	if err != nil {
		return nil, err
	}
	if !c.formatting {
		if s.fixAll == "" {
			return nil, ErrFormattingUnsupported
		}
		return s.fixAllOne(ctx, q)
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
	s = s.formats()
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

// FixAll is what the first of s's servers that fixes all it can in a document
// (Server.FixAll) and finds something to fix changes in it: another's edits
// would be of the text before these.
func (s *Service) FixAll(ctx context.Context, q DocumentQuery) ([]TextEdit, error) {
	var failed error
	for _, one := range s.each(lang.CodeActions) {
		if one.fixAll == "" {
			continue
		}
		edits, err := one.fixAllOne(ctx, q)
		if len(edits) > 0 {
			return edits, nil
		}
		failed = cmp.Or(failed, err)
	}
	return nil, failed
}

// fixAllOne is what s's server changes to fix all it can in the document.
func (s *Service) fixAllOne(ctx context.Context, q DocumentQuery) ([]TextEdit, error) {
	actions, err := s.codeActionsOne(ctx, CodeActionQuery{URI: q.URI, Version: q.Version, Range: Range{End: Position{Line: q.Lines}}, Only: []string{s.fixAll}})
	if err != nil {
		return nil, err
	}
	for _, a := range actions {
		if a.Disabled != "" || a.Kind != s.fixAll {
			continue
		}
		if a, err = s.ResolveCodeAction(ctx, a); err != nil {
			return nil, err
		}
		if a.Edit == nil {
			continue
		}
		for _, f := range a.Edit.Files {
			if f.URI == q.URI {
				return f.Edits, nil
			}
		}
	}
	return nil, nil
}

func (q DocumentQuery) options() protocol.FormattingOptions {
	return protocol.FormattingOptions{TabSize: q.TabSize, InsertSpaces: q.InsertSpaces}
}
