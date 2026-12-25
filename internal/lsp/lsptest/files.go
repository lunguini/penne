package lsptest

import (
	"context"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"
)

// Files are the fake's answers about files the user moves, makes and
// removes, and about what can be renamed.
type Files struct {
	// Name is the server's own ("lsptest").
	Name string
	// Follows are the glob patterns of the files it wants to hear of when
	// they are made, moved or removed (FollowsFolders: folders). WillRename,
	// set, answers before a move.
	Follows        []string
	FollowsFolders []string
	WillRename     func(ctx context.Context, params *protocol.RenameFilesParams) (*protocol.WorkspaceEdit, error)
	// PrepareRename, set, makes the server say beforehand what can be
	// renamed (with Renames).
	PrepareRename func(ctx context.Context, params *protocol.PrepareRenameParams) (protocol.PrepareRenameResult, error)
}

func (f *Files) advertise(result *protocol.InitializeResult) {
	if f.Name != "" {
		result.ServerInfo.Name = f.Name
	}
	if f.PrepareRename != nil {
		result.Capabilities.RenameProvider = &protocol.RenameOptions{PrepareProvider: boolPointer(true)}
	}
	var filters []protocol.FileOperationFilter
	for kind, globs := range map[protocol.FileOperationPatternKind][]string{protocol.FileOperationPatternKindFile: f.Follows, protocol.FileOperationPatternKindFolder: f.FollowsFolders} {
		for _, glob := range globs {
			filters = append(filters, protocol.FileOperationFilter{Scheme: stringPointer("file"), Pattern: protocol.FileOperationPattern{Glob: glob, Matches: kind}})
		}
	}
	if len(filters) == 0 {
		return
	}
	options := protocol.FileOperationRegistrationOptions{Filters: filters}
	ops := &protocol.FileOperationOptions{DidCreate: options, DidRename: options, DidDelete: options}
	if f.WillRename != nil {
		ops.WillRename = options
	}
	result.Capabilities.Workspace = &protocol.WorkspaceOptions{FileOperations: ops}
}

func (h *handler) WillRenameFiles(ctx context.Context, params *protocol.RenameFilesParams) (*protocol.WorkspaceEdit, error) {
	h.s.record(protocol.MethodWorkspaceWillRenameFiles, mustMarshal(params))
	if h.s.WillRename == nil {
		return nil, jsonrpc2.ErrMethodNotFound
	}
	return h.s.WillRename(ctx, params)
}

func (h *handler) DidRenameFiles(_ context.Context, params *protocol.RenameFilesParams) error {
	h.s.record(protocol.MethodWorkspaceDidRenameFiles, mustMarshal(params))
	return nil
}

func (h *handler) DidCreateFiles(_ context.Context, params *protocol.CreateFilesParams) error {
	h.s.record(protocol.MethodWorkspaceDidCreateFiles, mustMarshal(params))
	return nil
}

func (h *handler) DidDeleteFiles(_ context.Context, params *protocol.DeleteFilesParams) error {
	h.s.record(protocol.MethodWorkspaceDidDeleteFiles, mustMarshal(params))
	return nil
}

func (h *handler) PrepareRename(ctx context.Context, params *protocol.PrepareRenameParams) (protocol.PrepareRenameResult, error) {
	h.s.record(protocol.MethodTextDocumentPrepareRename, mustMarshal(params))
	if h.s.PrepareRename == nil {
		return nil, jsonrpc2.ErrMethodNotFound
	}
	return h.s.PrepareRename(ctx, params)
}

// Client is the last session's client, for what a server says and asks by
// itself (messages, refreshes, documents to show); nil before one.
func (s *Server) Client() protocol.Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.sessions) == 0 {
		return nil
	}
	return s.sessions[len(s.sessions)-1].client
}

// Progress tells the client of work: kind is "begin", "report" or "end",
// percent -1 for none.
func (s *Server) Progress(ctx context.Context, token, kind, title, message string, percent int) error {
	value := map[string]any{"kind": kind}
	if title != "" {
		value["title"] = title
	}
	if message != "" {
		value["message"] = message
	}
	if percent >= 0 {
		value["percentage"] = percent
	}
	s.mu.Lock()
	conn := s.sessions[len(s.sessions)-1].conn
	s.mu.Unlock()
	return conn.Notify(ctx, protocol.MethodProgress, jsonrpc2.RawMessage(mustMarshal(map[string]any{"token": token, "value": value})))
}
