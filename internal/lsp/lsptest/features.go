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

	TypeDefinition  func(ctx context.Context, params *protocol.TypeDefinitionParams) (protocol.DefinitionResult, error)
	Highlights      func(ctx context.Context, params *protocol.DocumentHighlightParams) ([]protocol.DocumentHighlight, error)
	RangeFormatting func(ctx context.Context, params *protocol.DocumentRangeFormattingParams) ([]protocol.TextEdit, error)
	Links           func(ctx context.Context, params *protocol.DocumentLinkParams) ([]protocol.DocumentLink, error)
	Colors          func(ctx context.Context, params *protocol.DocumentColorParams) ([]protocol.ColorInformation, error)
	ColorNotations  func(ctx context.Context, params *protocol.ColorPresentationParams) ([]protocol.ColorPresentation, error)
	Declaration     func(ctx context.Context, params *protocol.DeclarationParams) (protocol.DeclarationResult, error)

	// DocumentDiagnostics answers textDocument/diagnostic with a document's
	// problems; WorkspaceDiagnostics answers workspace/diagnostic with
	// every file's, by URI. Either set makes the server offer pulls (the
	// second, workspace pulls too).
	DocumentDiagnostics  func(ctx context.Context, params *protocol.DocumentDiagnosticParams) ([]protocol.Diagnostic, error)
	WorkspaceDiagnostics func(ctx context.Context) (map[string][]protocol.Diagnostic, error)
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
	caps.TypeDefinitionProvider = protocol.Boolean(f.TypeDefinition != nil)
	caps.DocumentHighlightProvider = protocol.Boolean(f.Highlights != nil)
	caps.DocumentRangeFormattingProvider = protocol.Boolean(f.RangeFormatting != nil)
	if f.Links != nil {
		caps.DocumentLinkProvider = &protocol.DocumentLinkOptions{}
	}
	caps.ColorProvider = protocol.Boolean(f.Colors != nil)
	caps.DeclarationProvider = protocol.Boolean(f.Declaration != nil)
	if f.DocumentDiagnostics != nil || f.WorkspaceDiagnostics != nil {
		caps.DiagnosticProvider = &protocol.DiagnosticOptions{InterFileDependencies: true, WorkspaceDiagnostics: f.WorkspaceDiagnostics != nil}
	}
}

func (h *handler) Diagnostic(ctx context.Context, params *protocol.DocumentDiagnosticParams) (protocol.DocumentDiagnosticReport, error) {
	h.s.record(protocol.MethodTextDocumentDiagnostic, mustMarshal(params))
	var items []protocol.Diagnostic
	if h.s.DocumentDiagnostics != nil {
		var err error
		if items, err = h.s.DocumentDiagnostics(ctx, params); err != nil {
			return nil, err
		}
	}
	return &protocol.RelatedFullDocumentDiagnosticReport{FullDocumentDiagnosticReport: protocol.FullDocumentDiagnosticReport{Kind: string(protocol.DocumentDiagnosticReportKindFull), Items: nonNil(items)}}, nil
}

func (h *handler) DiagnosticWorkspace(ctx context.Context, params *protocol.WorkspaceDiagnosticParams) (*protocol.WorkspaceDiagnosticReport, error) {
	h.s.record(protocol.MethodWorkspaceDiagnostic, mustMarshal(params))
	report := &protocol.WorkspaceDiagnosticReport{Items: []protocol.WorkspaceDocumentDiagnosticReport{}}
	if h.s.WorkspaceDiagnostics == nil {
		return report, nil
	}
	byURI, err := h.s.WorkspaceDiagnostics(ctx)
	if err != nil {
		return nil, err
	}
	for u, items := range byURI {
		report.Items = append(report.Items, &protocol.WorkspaceFullDocumentDiagnosticReport{
			FullDocumentDiagnosticReport: protocol.FullDocumentDiagnosticReport{Kind: string(protocol.DocumentDiagnosticReportKindFull), Items: nonNil(items)},
			URI:                          uri.URI(u),
		})
	}
	return report, nil
}

// nonNil is items, an empty list for none (the wire wants an array).
func nonNil(items []protocol.Diagnostic) []protocol.Diagnostic {
	if items == nil {
		return []protocol.Diagnostic{}
	}
	return items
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

func (h *handler) TypeDefinition(ctx context.Context, params *protocol.TypeDefinitionParams) (protocol.DefinitionResult, error) {
	h.s.record(protocol.MethodTextDocumentTypeDefinition, mustMarshal(params))
	if h.s.TypeDefinition == nil {
		return nil, jsonrpc2.ErrMethodNotFound
	}
	return h.s.TypeDefinition(ctx, params)
}

func (h *handler) Declaration(ctx context.Context, params *protocol.DeclarationParams) (protocol.DeclarationResult, error) {
	h.s.record(protocol.MethodTextDocumentDeclaration, mustMarshal(params))
	if h.s.Declaration == nil {
		return nil, jsonrpc2.ErrMethodNotFound
	}
	return h.s.Declaration(ctx, params)
}

func (h *handler) DocumentHighlight(ctx context.Context, params *protocol.DocumentHighlightParams) ([]protocol.DocumentHighlight, error) {
	h.s.record(protocol.MethodTextDocumentDocumentHighlight, mustMarshal(params))
	if h.s.Highlights == nil {
		return nil, jsonrpc2.ErrMethodNotFound
	}
	return h.s.Highlights(ctx, params)
}

func (h *handler) RangeFormatting(ctx context.Context, params *protocol.DocumentRangeFormattingParams) ([]protocol.TextEdit, error) {
	h.s.record(protocol.MethodTextDocumentRangeFormatting, mustMarshal(params))
	if h.s.RangeFormatting == nil {
		return nil, jsonrpc2.ErrMethodNotFound
	}
	return h.s.RangeFormatting(ctx, params)
}

func (h *handler) DocumentLink(ctx context.Context, params *protocol.DocumentLinkParams) ([]protocol.DocumentLink, error) {
	h.s.record(protocol.MethodTextDocumentDocumentLink, mustMarshal(params))
	if h.s.Links == nil {
		return nil, jsonrpc2.ErrMethodNotFound
	}
	return h.s.Links(ctx, params)
}

func (h *handler) DocumentColor(ctx context.Context, params *protocol.DocumentColorParams) ([]protocol.ColorInformation, error) {
	h.s.record(protocol.MethodTextDocumentDocumentColor, mustMarshal(params))
	if h.s.Colors == nil {
		return nil, jsonrpc2.ErrMethodNotFound
	}
	return h.s.Colors(ctx, params)
}

func (h *handler) ColorPresentation(ctx context.Context, params *protocol.ColorPresentationParams) ([]protocol.ColorPresentation, error) {
	h.s.record(protocol.MethodTextDocumentColorPresentation, mustMarshal(params))
	if h.s.ColorNotations == nil {
		return []protocol.ColorPresentation{}, nil
	}
	return h.s.ColorNotations(ctx, params)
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
