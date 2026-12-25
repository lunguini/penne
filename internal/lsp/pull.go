package lsp

import (
	"context"
	"errors"

	"go.lsp.dev/protocol"
)

// Pull diagnostics (LSP 3.17): a server that offers textDocument/diagnostic
// is asked for a document's problems after each change it is sent, and
// they arrive as a publish does (onDiagnostics, for the version asked
// about); one that offers workspace diagnostics is asked for every file's
// on demand (WorkspaceDiagnostics), files no editor has open included.

// ErrWorkspaceDiagnosticsUnsupported is WorkspaceDiagnostics of a server
// that does not offer them.
var ErrWorkspaceDiagnosticsUnsupported = errors.New("language server does not offer workspace diagnostics")

// pulls is which diagnostics a server gives when asked.
type pulls struct {
	documentPull  bool // textDocument/diagnostic
	workspacePull bool // workspace/diagnostic
	// pulling ends the last request about each document, by URI: only the
	// service's own goroutine has it.
	pulling map[string]context.CancelFunc
}

// pullCapabilities tells a server Penne asks for diagnostics as well as
// taking those it publishes.
func pullCapabilities(cs *protocol.ClientCapabilities) {
	cs.TextDocument.Diagnostic = &protocol.DiagnosticClientCapabilities{
		DynamicRegistration:     boolPointer(false),
		RelatedDocumentSupport:  boolPointer(false),
		DiagnosticsCapabilities: protocol.DiagnosticsCapabilities{DataSupport: boolPointer(true)},
	}
}

// readPulls keeps which diagnostics the server gives when asked.
func (p *pulls) readPulls(cs protocol.ServerCapabilities) {
	switch o := cs.DiagnosticProvider.(type) {
	case *protocol.DiagnosticOptions:
		p.documentPull, p.workspacePull = true, o.WorkspaceDiagnostics
	case *protocol.DiagnosticRegistrationOptions:
		p.documentPull, p.workspacePull = true, o.WorkspaceDiagnostics
	}
}

// pulledReport is a document's report as the wire has it: "full" with its
// items, or "unchanged" (only after a result id, which Penne never sends).
type pulledReport struct {
	Kind    string                `json:"kind"`
	URI     string                `json:"uri"`     // a workspace report's document
	Version *int32                `json:"version"` // and the version it was for (nil: not open)
	Items   []protocol.Diagnostic `json:"items"`
}

// pullAsk is a document synced at a version, to ask its diagnostics of.
type pullAsk struct {
	uri     string
	version int32
}

// pullDocument asks for a document's diagnostics at the version just
// synced and hands them on as a publish for that version (Pulled: a
// server may publish other diagnostics of its own beside them).
func (c *client) pullDocument(ctx context.Context, ask pullAsk) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	r, err := callCopied[pulledReport](ctx, c, protocol.MethodTextDocumentDiagnostic, &protocol.DocumentDiagnosticParams{TextDocument: c.identifier(ask.uri)})
	if err != nil || r.Kind != string(protocol.DocumentDiagnosticReportKindFull) || c.onDiagnostics == nil {
		return
	}
	version := ask.version
	c.onDiagnostics(Diagnostics{URI: ask.uri, Version: &version, Items: diagnosticsFrom(r.Items), Pulled: true})
}

// askDiagnosticsAgain has every open document's diagnostics asked for once
// more.
func (s *Service) askDiagnosticsAgain() {
	s.mu.Lock()
	s.repull = true
	s.mu.Unlock()
	s.wakeWorker()
}

func (s *Service) takeRepull() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	again := s.repull
	s.repull = false
	return again
}

// WorkspaceDiagnostics asks a running server for every file's diagnostics
// it has, as one publish each. It waits for a server that is starting,
// until ctx is done.
func (s *Service) WorkspaceDiagnostics(ctx context.Context) ([]Diagnostics, error) {
	c, err := s.whenRunning(ctx)
	if err != nil {
		return nil, err
	}
	if !c.workspacePull {
		return nil, ErrWorkspaceDiagnosticsUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	result, err := callCopied[struct {
		Items []pulledReport `json:"items"`
	}](ctx, c, protocol.MethodWorkspaceDiagnostic, &protocol.WorkspaceDiagnosticParams{PreviousResultIds: []protocol.PreviousResultId{}})
	if err != nil {
		return nil, err
	}
	var out []Diagnostics
	for _, r := range result.Items {
		if r.Kind == string(protocol.DocumentDiagnosticReportKindFull) && r.URI != "" {
			out = append(out, Diagnostics{URI: r.URI, Version: r.Version, Items: diagnosticsFrom(r.Items), Pulled: true})
		}
	}
	return out, nil
}

// WorkspaceDiagnosticsServed reports whether the running server gives
// every file's diagnostics when asked (false while none runs).
func (s *Service) WorkspaceDiagnosticsServed() bool {
	c, err := s.running()
	return err == nil && c.workspacePull
}
