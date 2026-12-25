package lsp

import (
	"context"

	"go.lsp.dev/protocol"

	"github.com/lunguini/penne/internal/lang"
)

// HierarchyItem is a node of a call or type hierarchy: a definition (its
// name, kind, detail such as a signature or package, file and ranges).
// Its children are asked for with the item itself, which keeps what the
// server sent (raw) to send back.
type HierarchyItem struct {
	Name      string
	Kind      SymbolKind
	Detail    string
	URI       string
	Range     Range // the whole definition
	Selection Range // its name

	call *protocol.CallHierarchyItem // as the server sent it, for a call item
	typ  *protocol.TypeHierarchyItem // for a type item

	origin *Service // whose item it is
}

// HierarchyCall is a caller of an item (incoming) or a callee (outgoing):
// the other end, and the ranges of the calls, in the caller's file.
type HierarchyCall struct {
	Item   HierarchyItem
	Ranges []Range
}

// PrepareCallHierarchy asks for the call-hierarchy items at q.At (usually
// one: the function there) after q.Version of q.URI has synced.
func (s *Service) PrepareCallHierarchy(ctx context.Context, q PositionQuery) ([]HierarchyItem, error) {
	return joined(ctx, s, lang.References, func(i HierarchyItem) Location { return Location{i.URI, i.Selection} }, func(ctx context.Context, s *Service) ([]HierarchyItem, error) {
		return s.prepareCallHierarchyOne(ctx, q)
	})
}

func (s *Service) prepareCallHierarchyOne(ctx context.Context, q PositionQuery) ([]HierarchyItem, error) {
	c, err := s.whenSynced(ctx, q.URI, q.Version)
	if err != nil {
		return nil, err
	}
	if !c.callHierarchy {
		return nil, ErrCallHierarchyUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	items, err := callCopied[[]protocol.CallHierarchyItem](ctx, c, protocol.MethodTextDocumentPrepareCallHierarchy, &protocol.CallHierarchyPrepareParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{TextDocument: c.identifier(q.URI), Position: protocolPosition(q.At)},
	})
	if err != nil {
		return nil, err
	}
	out := make([]HierarchyItem, 0, len(items))
	for i := range items {
		out = append(out, s.owned(callItem(&items[i])))
	}
	return out, nil
}

// IncomingCalls asks who calls item (one from PrepareCallHierarchy or an
// earlier answer).
func (s *Service) IncomingCalls(ctx context.Context, item HierarchyItem) ([]HierarchyCall, error) {
	c, err := s.callClient(ctx, item)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	calls, err := callCopied[[]protocol.CallHierarchyIncomingCall](ctx, c, protocol.MethodCallHierarchyIncomingCalls, &protocol.CallHierarchyIncomingCallsParams{Item: *item.call})
	if err != nil {
		return nil, err
	}
	out := make([]HierarchyCall, 0, len(calls))
	for i := range calls {
		out = append(out, HierarchyCall{Item: s.from(item.origin).owned(callItem(&calls[i].From)), Ranges: ranges(calls[i].FromRanges)})
	}
	return out, nil
}

// OutgoingCalls asks what item calls; the ranges are in item's file.
func (s *Service) OutgoingCalls(ctx context.Context, item HierarchyItem) ([]HierarchyCall, error) {
	c, err := s.callClient(ctx, item)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	calls, err := callCopied[[]protocol.CallHierarchyOutgoingCall](ctx, c, protocol.MethodCallHierarchyOutgoingCalls, &protocol.CallHierarchyOutgoingCallsParams{Item: *item.call})
	if err != nil {
		return nil, err
	}
	out := make([]HierarchyCall, 0, len(calls))
	for i := range calls {
		out = append(out, HierarchyCall{Item: s.from(item.origin).owned(callItem(&calls[i].To)), Ranges: ranges(calls[i].FromRanges)})
	}
	return out, nil
}

// PrepareTypeHierarchy asks for the type-hierarchy items at q.At after
// q.Version of q.URI has synced.
func (s *Service) PrepareTypeHierarchy(ctx context.Context, q PositionQuery) ([]HierarchyItem, error) {
	return joined(ctx, s, lang.References, func(i HierarchyItem) Location { return Location{i.URI, i.Selection} }, func(ctx context.Context, s *Service) ([]HierarchyItem, error) {
		return s.prepareTypeHierarchyOne(ctx, q)
	})
}

func (s *Service) prepareTypeHierarchyOne(ctx context.Context, q PositionQuery) ([]HierarchyItem, error) {
	c, err := s.whenSynced(ctx, q.URI, q.Version)
	if err != nil {
		return nil, err
	}
	if !c.typeHierarchy {
		return nil, ErrTypeHierarchyUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	items, err := callCopied[[]protocol.TypeHierarchyItem](ctx, c, protocol.MethodTextDocumentPrepareTypeHierarchy, &protocol.TypeHierarchyPrepareParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{TextDocument: c.identifier(q.URI), Position: protocolPosition(q.At)},
	})
	if err != nil {
		return nil, err
	}
	return typeItems(items, s), nil
}

// Supertypes asks for the types item extends or implements.
func (s *Service) Supertypes(ctx context.Context, item HierarchyItem) ([]HierarchyItem, error) {
	return s.typeRelatives(ctx, item, protocol.MethodTypeHierarchySupertypes)
}

// Subtypes asks for the types that extend or implement item.
func (s *Service) Subtypes(ctx context.Context, item HierarchyItem) ([]HierarchyItem, error) {
	return s.typeRelatives(ctx, item, protocol.MethodTypeHierarchySubtypes)
}

func (s *Service) typeRelatives(ctx context.Context, item HierarchyItem, method string) ([]HierarchyItem, error) {
	if item.typ == nil {
		return nil, ErrTypeHierarchyUnsupported
	}
	c, err := s.from(item.origin).whenRunning(ctx)
	if err != nil {
		return nil, err
	}
	if !c.typeHierarchy {
		return nil, ErrTypeHierarchyUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	// Both requests take the same params: an item.
	items, err := callCopied[[]protocol.TypeHierarchyItem](ctx, c, method, &protocol.TypeHierarchySupertypesParams{Item: *item.typ})
	if err != nil {
		return nil, err
	}
	return typeItems(items, s.from(item.origin)), nil
}

// callClient is the running client for a call item's children.
func (s *Service) callClient(ctx context.Context, item HierarchyItem) (*client, error) {
	if item.call == nil {
		return nil, ErrCallHierarchyUnsupported
	}
	c, err := s.from(item.origin).whenRunning(ctx)
	if err != nil {
		return nil, err
	}
	if !c.callHierarchy {
		return nil, ErrCallHierarchyUnsupported
	}
	return c, nil
}

// owned is item as s's own: its children are asked of s.
func (s *Service) owned(item HierarchyItem) HierarchyItem {
	item.origin = s
	return item
}

func callItem(it *protocol.CallHierarchyItem) HierarchyItem {
	return HierarchyItem{
		Name: it.Name, Kind: it.Kind, Detail: optional(it.Detail), URI: string(it.URI),
		Range: rangeFrom(it.Range), Selection: rangeFrom(it.SelectionRange), call: it,
	}
}

func typeItems(items []protocol.TypeHierarchyItem, s *Service) []HierarchyItem {
	out := make([]HierarchyItem, 0, len(items))
	for i := range items {
		it := &items[i]
		out = append(out, HierarchyItem{
			Name: it.Name, Kind: it.Kind, Detail: optional(it.Detail), URI: string(it.URI),
			Range: rangeFrom(it.Range), Selection: rangeFrom(it.SelectionRange), typ: it, origin: s,
		})
	}
	return out
}

func ranges(rs []protocol.Range) []Range {
	out := make([]Range, len(rs))
	for i, r := range rs {
		out[i] = rangeFrom(r)
	}
	return out
}
