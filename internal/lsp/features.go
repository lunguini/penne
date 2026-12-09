package lsp

import (
	"errors"

	"go.lsp.dev/protocol"
)

// The requests about the code around a position that are not about one
// document's text: workspace symbols, call and type hierarchies, and inlay
// hints (with the server's refresh request). Each is offered when the
// server says so (served).

var (
	ErrWorkspaceSymbolsUnsupported = errors.New("language server does not offer workspace symbols")
	ErrCallHierarchyUnsupported    = errors.New("language server does not offer a call hierarchy")
	ErrTypeHierarchyUnsupported    = errors.New("language server does not offer a type hierarchy")
	ErrInlayHintsUnsupported       = errors.New("language server does not offer inlay hints")
)

// features is what a server offers of these requests, and where its
// inlay-hint refresh goes.
type features struct {
	workspaceSymbols bool
	callHierarchy    bool
	typeHierarchy    bool
	inlayHints       bool
	onInlayRefresh   func() // the server asks for its hints again
}

// featureCapabilities tells a server Penne takes these requests' answers
// and the inlay-hint refresh.
func featureCapabilities(cs *protocol.ClientCapabilities) {
	cs.Workspace.Symbol = &protocol.WorkspaceSymbolClientCapabilities{DynamicRegistration: boolPointer(false)}
	cs.Workspace.InlayHint = &protocol.InlayHintWorkspaceClientCapabilities{RefreshSupport: boolPointer(true)}
	cs.TextDocument.CallHierarchy = &protocol.CallHierarchyClientCapabilities{DynamicRegistration: boolPointer(false)}
	cs.TextDocument.TypeHierarchy = &protocol.TypeHierarchyClientCapabilities{DynamicRegistration: boolPointer(false)}
	cs.TextDocument.InlayHint = &protocol.InlayHintClientCapabilities{DynamicRegistration: boolPointer(false)}
}

// readFeatures keeps which of these requests the server offers.
func (f *features) readFeatures(cs protocol.ServerCapabilities) {
	f.workspaceSymbols = served(cs.WorkspaceSymbolProvider)
	f.callHierarchy = served(cs.CallHierarchyProvider)
	f.typeHierarchy = served(cs.TypeHierarchyProvider)
	f.inlayHints = served(cs.InlayHintProvider)
}

// SymbolKind is an LSP symbol kind (protocol.SymbolKindFunction, …).
type SymbolKind = protocol.SymbolKind

// optional is the text of an optional string ("" when absent).
func optional(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
