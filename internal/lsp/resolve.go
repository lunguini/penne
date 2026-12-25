package lsp

import (
	"context"

	"go.lsp.dev/protocol"
)

// ResolveCompletion fills in an item's detail and documentation through
// completionItem/resolve, when the server resolves items and the item came
// from it; any other item comes back as it is. Its edit stays the one the
// list was built with; its additional edits are filled in when the list left
// them out (TypeScript's: the import a name needs).
func (s *Service) ResolveCompletion(ctx context.Context, item CompletionItem) (CompletionItem, error) {
	if item.raw == nil {
		return item, nil
	}
	c, err := s.from(item.origin).running()
	if err != nil {
		return item, err
	}
	if !c.resolvesCompletion {
		return item, nil
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	resolved, err := c.server.CompletionResolve(ctx, item.raw)
	if err != nil || resolved == nil {
		return item, err
	}
	if detail, ok := resolved.Detail.Get(); ok && detail != "" {
		item.Detail = detail
	}
	if doc := diagnosticMessage(resolved.Documentation); doc != "" {
		item.Documentation, item.DocMarkdown = doc, markdownDoc(resolved.Documentation)
	}
	if len(item.Extra) == 0 {
		item.Extra = textEdits(resolved.AdditionalTextEdits)
	}
	return item, nil
}

// markdownDoc reports documentation sent as Markdown markup.
func markdownDoc(value protocol.InlayHintTooltip) bool {
	m, ok := value.(*protocol.MarkupContent)
	return ok && m != nil && m.Kind == protocol.MarkupKindMarkdown
}
