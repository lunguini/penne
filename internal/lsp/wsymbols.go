package lsp

import (
	"context"

	"go.lsp.dev/protocol"
)

// WorkspaceSymbol is a definition a server found anywhere it knows of,
// files no editor has open included. Range is its name's (or the whole
// definition's, as the server sent it); zero when the server gave only the
// file.
type WorkspaceSymbol struct {
	Name      string
	Kind      SymbolKind
	Container string
	URI       string
	Range     Range
}

// WorkspaceSymbols asks a running server for the symbols matching query
// (the server matches as it likes, usually fuzzily). It waits for a server
// that is starting, until ctx is done.
func (s *Service) WorkspaceSymbols(ctx context.Context, query string) ([]WorkspaceSymbol, error) {
	c, err := s.whenRunning(ctx)
	if err != nil {
		return nil, err
	}
	if !c.workspaceSymbols {
		return nil, ErrWorkspaceSymbolsUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	result, err := callCopied[protocol.WorkspaceSymbolResult](ctx, c, protocol.MethodWorkspaceSymbol, &protocol.WorkspaceSymbolParams{Query: query})
	if err != nil {
		return nil, err
	}
	var out []WorkspaceSymbol
	switch list := result.(type) {
	case protocol.SymbolInformationSlice:
		for _, si := range list {
			out = append(out, WorkspaceSymbol{Name: si.Name, Kind: si.Kind, Container: optional(si.ContainerName), URI: string(si.Location.URI), Range: rangeFrom(si.Location.Range)})
		}
	case protocol.WorkspaceSymbolSlice:
		for _, ws := range list {
			sym := WorkspaceSymbol{Name: ws.Name, Kind: ws.Kind, Container: optional(ws.ContainerName)}
			switch loc := ws.Location.(type) {
			case *protocol.Location:
				sym.URI, sym.Range = string(loc.URI), rangeFrom(loc.Range)
			case *protocol.LocationUriOnly:
				sym.URI = string(loc.URI)
			}
			if sym.URI != "" {
				out = append(out, sym)
			}
		}
	}
	return out, nil
}

// whenRunning is the running server's client, waiting for one that is
// starting until ctx is done (whenSynced for no document).
func (s *Service) whenRunning(ctx context.Context) (*client, error) {
	return s.whenSynced(ctx, "", 0)
}
