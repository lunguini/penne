package lsptest

import (
	"context"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"
)

// Features are the fake's answers to workspace symbols, call and type
// hierarchies and inlay hints: each set field makes the server offer that
// request and answers it.
type Features struct {
	WorkspaceSymbols func(ctx context.Context, params *protocol.WorkspaceSymbolParams) ([]protocol.SymbolInformation, error)

	PrepareCallHierarchy func(ctx context.Context, params *protocol.CallHierarchyPrepareParams) ([]protocol.CallHierarchyItem, error)
	IncomingCalls        func(ctx context.Context, params *protocol.CallHierarchyIncomingCallsParams) ([]protocol.CallHierarchyIncomingCall, error)
	OutgoingCalls        func(ctx context.Context, params *protocol.CallHierarchyOutgoingCallsParams) ([]protocol.CallHierarchyOutgoingCall, error)

	PrepareTypeHierarchy func(ctx context.Context, params *protocol.TypeHierarchyPrepareParams) ([]protocol.TypeHierarchyItem, error)
	Supertypes           func(ctx context.Context, params *protocol.TypeHierarchySupertypesParams) ([]protocol.TypeHierarchyItem, error)
	Subtypes             func(ctx context.Context, params *protocol.TypeHierarchySubtypesParams) ([]protocol.TypeHierarchyItem, error)

	InlayHints func(ctx context.Context, params *protocol.InlayHintParams) ([]protocol.InlayHint, error)
}

// advertise puts what f offers in caps.
func (f *Features) advertise(caps *protocol.ServerCapabilities) {
	if f.WorkspaceSymbols != nil {
		caps.WorkspaceSymbolProvider = protocol.Boolean(true)
	}
	if f.PrepareCallHierarchy != nil {
		caps.CallHierarchyProvider = protocol.Boolean(true)
	}
	if f.PrepareTypeHierarchy != nil {
		caps.TypeHierarchyProvider = protocol.Boolean(true)
	}
	if f.InlayHints != nil {
		caps.InlayHintProvider = protocol.Boolean(true)
	}
}

// RefreshInlayHints asks every session's client to ask for its inlay hints
// again, as a server does once they changed.
func (s *Server) RefreshInlayHints(ctx context.Context) error {
	s.mu.Lock()
	sessions := append([]*session(nil), s.sessions...)
	s.mu.Unlock()
	for _, sess := range sessions {
		if err := sess.client.InlayHintRefresh(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (h *handler) Symbols(ctx context.Context, params *protocol.WorkspaceSymbolParams) (protocol.WorkspaceSymbolResult, error) {
	h.s.record(protocol.MethodWorkspaceSymbol, mustMarshal(params))
	if h.s.WorkspaceSymbols == nil {
		return nil, jsonrpc2.ErrMethodNotFound
	}
	list, err := h.s.WorkspaceSymbols(ctx, params)
	return protocol.SymbolInformationSlice(list), err
}

func (h *handler) PrepareCallHierarchy(ctx context.Context, params *protocol.CallHierarchyPrepareParams) ([]protocol.CallHierarchyItem, error) {
	h.s.record(protocol.MethodTextDocumentPrepareCallHierarchy, mustMarshal(params))
	if h.s.PrepareCallHierarchy == nil {
		return nil, jsonrpc2.ErrMethodNotFound
	}
	return h.s.PrepareCallHierarchy(ctx, params)
}

func (h *handler) IncomingCalls(ctx context.Context, params *protocol.CallHierarchyIncomingCallsParams) ([]protocol.CallHierarchyIncomingCall, error) {
	h.s.record(protocol.MethodCallHierarchyIncomingCalls, mustMarshal(params))
	if h.s.IncomingCalls == nil {
		return []protocol.CallHierarchyIncomingCall{}, nil
	}
	return h.s.IncomingCalls(ctx, params)
}

func (h *handler) OutgoingCalls(ctx context.Context, params *protocol.CallHierarchyOutgoingCallsParams) ([]protocol.CallHierarchyOutgoingCall, error) {
	h.s.record(protocol.MethodCallHierarchyOutgoingCalls, mustMarshal(params))
	if h.s.OutgoingCalls == nil {
		return []protocol.CallHierarchyOutgoingCall{}, nil
	}
	return h.s.OutgoingCalls(ctx, params)
}

func (h *handler) PrepareTypeHierarchy(ctx context.Context, params *protocol.TypeHierarchyPrepareParams) ([]protocol.TypeHierarchyItem, error) {
	h.s.record(protocol.MethodTextDocumentPrepareTypeHierarchy, mustMarshal(params))
	if h.s.PrepareTypeHierarchy == nil {
		return nil, jsonrpc2.ErrMethodNotFound
	}
	return h.s.PrepareTypeHierarchy(ctx, params)
}

func (h *handler) Supertypes(ctx context.Context, params *protocol.TypeHierarchySupertypesParams) ([]protocol.TypeHierarchyItem, error) {
	h.s.record(protocol.MethodTypeHierarchySupertypes, mustMarshal(params))
	if h.s.Supertypes == nil {
		return []protocol.TypeHierarchyItem{}, nil
	}
	return h.s.Supertypes(ctx, params)
}

func (h *handler) Subtypes(ctx context.Context, params *protocol.TypeHierarchySubtypesParams) ([]protocol.TypeHierarchyItem, error) {
	h.s.record(protocol.MethodTypeHierarchySubtypes, mustMarshal(params))
	if h.s.Subtypes == nil {
		return []protocol.TypeHierarchyItem{}, nil
	}
	return h.s.Subtypes(ctx, params)
}

func (h *handler) InlayHint(ctx context.Context, params *protocol.InlayHintParams) ([]protocol.InlayHint, error) {
	h.s.record(protocol.MethodTextDocumentInlayHint, mustMarshal(params))
	if h.s.InlayHints == nil {
		return nil, jsonrpc2.ErrMethodNotFound
	}
	return h.s.InlayHints(ctx, params)
}

// Publish publishes diagnostics for document u to every session's client,
// as a server does for a file the client never opened.
func (s *Server) Publish(ctx context.Context, u string, items []protocol.Diagnostic) error {
	s.mu.Lock()
	sessions := append([]*session(nil), s.sessions...)
	s.mu.Unlock()
	for _, sess := range sessions {
		if err := sess.client.PublishDiagnostics(ctx, &protocol.PublishDiagnosticsParams{URI: uri.URI(u), Diagnostics: items}); err != nil {
			return err
		}
	}
	return nil
}
