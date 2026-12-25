// Package lsptest is a fake language server for client tests: it speaks
// LSP over in-memory pipes (no process), records what it is told, answers
// initialize like a Go server, publishes diagnostics for every document it
// is opened or changed to, serves semantic tokens for ranges, and answers
// completion, code-action, definition, implementation, references, hover,
// signature-help and formatting requests (and runs commands). A test
// configures it before the client starts and reads its record after.
package lsptest

import (
	"context"
	"encoding/json"
	"io"
	"sync"
	"testing"
	"time"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/penne/internal/testwait"
)

// Message is one request or notification the server received.
type Message struct {
	Method string
	Params jsonrpc2.RawMessage
}

// Server is the fake. Its fields below configure it before the client
// connects; none may be changed afterwards.
type Server struct {
	// Diagnostics returns what to publish for a document after it was
	// opened or changed to version (nil: one error on line 1, as gopls
	// reports an unknown name).
	Diagnostics func(u string, version int32) []protocol.Diagnostic
	// Tokens returns the encoded semantic tokens for a range request
	// (nil: the default, two tokens on line 1).
	Tokens func(u string) []uint32
	// Incremental is whether the server takes incremental changes (default).
	Incremental bool
	// RangeTokens is whether it serves tokens for ranges (default); false
	// advertises full-document tokens only.
	RangeTokens bool
	// Legend is the semantic-token legend it advertises.
	Legend protocol.SemanticTokensLegend
	// Completes is whether it offers completion (default), starting one on
	// CompletionTriggers (default ".").
	Completes          bool
	CompletionTriggers []string
	// Completion answers a completion request (nil: a list of one item,
	// "Greeting", with no edit of its own). ctx ends when the client
	// cancels the request.
	Completion func(ctx context.Context, params *protocol.CompletionParams) (protocol.CompletionResult, error)
	// ResolveCompletion, set, makes it resolve completion items
	// (completionItem/resolve) with what it answers.
	ResolveCompletion func(ctx context.Context, item *protocol.CompletionItem) (*protocol.CompletionItem, error)
	// CodeActions answers a code-action request; set, the server offers
	// code actions (nil: it offers none). Resolve, set, makes it resolve
	// them; ExecuteCommand runs a command, with the session's client to
	// ask for edits (workspace/applyEdit) as it does.
	CodeActions    func(ctx context.Context, params *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error)
	Resolve        func(ctx context.Context, action *protocol.CodeAction) (*protocol.CodeAction, error)
	ExecuteCommand func(ctx context.Context, params *protocol.ExecuteCommandParams, client protocol.Client) (protocol.LSPAny, error)
	// Commands are more commands it runs than its own lsptest.fix.
	Commands []string
	// Defines and ReferencesEnabled are whether the server advertises those
	// requests (default true). The callbacks answer them when set.
	Defines           bool
	ReferencesEnabled bool
	Definition        func(ctx context.Context, params *protocol.DefinitionParams) (protocol.DefinitionResult, error)
	References        func(ctx context.Context, params *protocol.ReferenceParams) ([]protocol.Location, error)
	// Renames is whether the server offers rename (default false); Rename
	// answers a rename request with the workspace edit it makes.
	Renames bool
	Rename  func(ctx context.Context, params *protocol.RenameParams) (*protocol.WorkspaceEdit, error)
	// Implements, Formats, Hovers and SignatureHelps are whether the server
	// advertises those requests (default false). The callbacks answer them
	// when set.
	Implements     bool
	Formats        bool
	Hovers         bool
	SignatureHelps bool
	Implementation func(ctx context.Context, params *protocol.ImplementationParams) (protocol.DefinitionResult, error)
	Formatting     func(ctx context.Context, params *protocol.DocumentFormattingParams) ([]protocol.TextEdit, error)
	Hover          func(ctx context.Context, params *protocol.HoverParams) (*protocol.Hover, error)
	SignatureHelp  func(ctx context.Context, params *protocol.SignatureHelpParams) (*protocol.SignatureHelp, error)
	// Watch are the glob patterns of the files it registers to hear of
	// (none: it registers nothing).
	Watch []string
	// Features answers workspace symbols, hierarchies and inlay hints
	// (features.go).
	Features
	// Files answers about files and renames (files.go).
	Files

	mu       sync.Mutex
	messages []Message
	waiters  map[string][]chan struct{}
	starts   int
	sessions []*session
	asked    int                          // questions for TypeScript so far (relay.go)
	asks     map[int]chan json.RawMessage // and those waiting for their answer, by id
	settings []protocol.LSPAny            // what it was configured with (it asks, as gopls does)
}

type session struct {
	conn   jsonrpc2.Conn
	client protocol.Client
	proc   *pipe
	done   chan struct{}
	close  sync.Once
}

// New returns a server that takes incremental changes, serves range tokens
// with gopls's legend, offers completion, definitions and references (but no
// implementations, hover, signature help or formatting: set their fields to
// offer them), and reports one error per document.
func New() *Server {
	return &Server{
		Incremental:        true,
		RangeTokens:        true,
		Completes:          true,
		Defines:            true,
		ReferencesEnabled:  true,
		CompletionTriggers: []string{"."},
		Legend: protocol.SemanticTokensLegend{
			TokenTypes:     []string{"namespace", "type", "typeParameter", "parameter", "variable", "function", "method", "macro", "keyword", "comment", "string", "number", "operator", "label"},
			TokenModifiers: []string{"definition", "readonly", "defaultLibrary", "array", "bool", "chan", "format", "interface", "map", "number", "pointer", "signature", "slice", "string", "struct"},
		},
		waiters: map[string][]chan struct{}{},
	}
}

// Process is a started session: the client's end of the pipes, with a
// process's shape (a client's Factory takes it as its own Process).
type Process interface {
	io.ReadWriteCloser
	Wait() error
	Kill() error
}

// Start opens a new session of the server, as a process factory starts a
// process; it ignores the command and the root.
func (s *Server) Start(string, []string, string) (Process, error) {
	return s.start(), nil
}

func (s *Server) start() *pipe {
	c2sRead, c2sWrite := io.Pipe()
	s2cRead, s2cWrite := io.Pipe()
	sess := &session{done: make(chan struct{})}
	p := &pipe{reader: s2cRead, writer: c2sWrite, done: sess.done}
	sess.proc = p
	serverStream := &duplex{reader: c2sRead, writer: s2cWrite}
	_, sess.conn, sess.client = protocol.NewServer(context.Background(), &handler{s: s, sess: sess}, answers{Stream: jsonrpc2.NewStream(serverStream), s: s})
	go func() {
		<-sess.conn.Done()
		sess.close.Do(func() { close(sess.done) })
		_ = serverStream.Close()
	}()
	s.mu.Lock()
	s.starts++
	s.sessions = append(s.sessions, sess)
	s.mu.Unlock()
	return p
}

// Settings is what the server was configured with when it asked on its last
// initialization: one entry per item it asked for.
func (s *Server) Settings() []protocol.LSPAny {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]protocol.LSPAny(nil), s.settings...)
}

// Starts is how many sessions were started.
func (s *Server) Starts() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.starts
}

// Messages returns what the server received for method so far.
func (s *Server) Messages(method string) []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Message
	for _, m := range s.messages {
		if m.Method == method {
			out = append(out, m)
		}
	}
	return out
}

// WaitFor returns the n-th (1-based) message for method, failing the test
// if it does not arrive in time.
func (s *Server) WaitFor(t testing.TB, method string, n int) Message {
	t.Helper()
	deadline := time.NewTimer(testwait.Deadline)
	defer deadline.Stop()
	for {
		// Looking and registering to be woken are one step under the lock:
		// a message recorded between them would wake nobody.
		s.mu.Lock()
		if msg, ok := s.nth(method, n); ok {
			s.mu.Unlock()
			return msg
		}
		ch := make(chan struct{})
		s.waiters[method] = append(s.waiters[method], ch)
		s.mu.Unlock()
		select {
		case <-ch:
		case <-deadline.C:
			t.Fatalf("the server never received %s #%d (had %d)", method, n, len(s.Messages(method)))
		}
	}
}

// nth is the n-th (1-based) message for method, if it has arrived. The
// caller holds s.mu.
func (s *Server) nth(method string, n int) (Message, bool) {
	seen := 0
	for _, m := range s.messages {
		if m.Method == method {
			if seen++; seen == n {
				return m, true
			}
		}
	}
	return Message{}, false
}

// Crash ends every session at once, as a server that dies: the client sees
// EOF and starts another.
func (s *Server) Crash() {
	s.mu.Lock()
	sessions := append([]*session(nil), s.sessions...)
	s.mu.Unlock()
	for _, sess := range sessions {
		sess.end()
	}
}

func (s *Server) record(method string, params jsonrpc2.RawMessage) {
	s.mu.Lock()
	s.messages = append(s.messages, Message{Method: method, Params: append(jsonrpc2.RawMessage(nil), params...)})
	waiters := s.waiters[method]
	delete(s.waiters, method)
	s.mu.Unlock()
	for _, ch := range waiters {
		close(ch)
	}
}

func (sess *session) end() {
	sess.close.Do(func() { close(sess.done) })
	_ = sess.conn.Close()
	_ = sess.proc.Close()
}

// handler is the server side of the protocol.
type handler struct {
	protocol.UnimplementedServer
	s    *Server
	sess *session
}

func (h *handler) Initialize(_ context.Context, params *protocol.InitializeParams) (*protocol.InitializeResult, error) {
	h.s.record("initialize", mustMarshal(params))
	var completion *protocol.CompletionOptions
	if h.s.Completes {
		completion = &protocol.CompletionOptions{TriggerCharacters: h.s.CompletionTriggers}
		if h.s.ResolveCompletion != nil {
			completion.ResolveProvider = boolPointer(true)
		}
	}
	var actions protocol.CodeActionProvider
	if h.s.CodeActions != nil {
		actions = &protocol.CodeActionOptions{ResolveProvider: boolPointer(h.s.Resolve != nil)}
	}
	var signatureHelp *protocol.SignatureHelpOptions
	if h.s.SignatureHelps {
		signatureHelp = &protocol.SignatureHelpOptions{}
	}
	result := &protocol.InitializeResult{
		Capabilities: protocol.ServerCapabilities{
			TextDocumentSync: &protocol.TextDocumentSyncOptions{
				OpenClose: boolPointer(true),
				Change:    kindPointer(h.s.Incremental),
				Save:      &protocol.SaveOptions{IncludeText: boolPointer(false)},
			},
			SemanticTokensProvider: &protocol.SemanticTokensOptions{
				Legend: h.s.Legend,
				Range:  protocol.Boolean(h.s.RangeTokens),
				Full:   protocol.Boolean(true),
			},
			CompletionProvider:         completion,
			CodeActionProvider:         actions,
			ExecuteCommandProvider:     protocol.ExecuteCommandOptions{Commands: append([]string{"lsptest.fix"}, h.s.Commands...)},
			DefinitionProvider:         protocol.Boolean(h.s.Defines),
			RenameProvider:             protocol.Boolean(h.s.Renames),
			ImplementationProvider:     protocol.Boolean(h.s.Implements),
			ReferencesProvider:         protocol.Boolean(h.s.ReferencesEnabled),
			HoverProvider:              protocol.Boolean(h.s.Hovers),
			SignatureHelpProvider:      signatureHelp,
			DocumentFormattingProvider: protocol.Boolean(h.s.Formats),
		},
		ServerInfo: protocol.ServerInfo{Name: "lsptest"},
	}
	h.s.Features.advertise(&result.Capabilities)
	h.s.Files.advertise(result)
	return result, nil
}

func (h *handler) Initialized(ctx context.Context, _ *protocol.InitializedParams) error {
	h.s.record("initialized", nil)
	// Ask for the configuration as gopls does (section "gopls").
	configs, err := h.sess.client.Configuration(ctx, &protocol.ConfigurationParams{Items: []protocol.ConfigurationItem{{Section: stringPointer("gopls")}}})
	if err != nil {
		return err
	}
	h.s.mu.Lock()
	h.s.settings = configs
	h.s.mu.Unlock()
	if len(h.s.Watch) == 0 {
		return nil
	}
	type watcher struct {
		GlobPattern string `json:"globPattern"`
	}
	var options struct {
		Watchers []watcher `json:"watchers"`
	}
	for _, glob := range h.s.Watch {
		options.Watchers = append(options.Watchers, watcher{glob})
	}
	err = h.sess.client.RegisterCapability(ctx, &protocol.RegistrationParams{Registrations: []protocol.Registration{
		{ID: "watch", Method: protocol.MethodWorkspaceDidChangeWatchedFiles, RegisterOptions: protocol.LSPAny(mustMarshal(options))},
	}})
	h.s.record("registered", nil)
	return err
}

func (h *handler) DidChangeWatchedFiles(_ context.Context, params *protocol.DidChangeWatchedFilesParams) error {
	h.s.record("workspace/didChangeWatchedFiles", mustMarshal(params))
	return nil
}

func stringPointer(s string) *string { return &s }

func (h *handler) DidOpen(ctx context.Context, params *protocol.DidOpenTextDocumentParams) error {
	h.s.record("textDocument/didOpen", mustMarshal(params))
	h.publish(ctx, string(params.TextDocument.URI), params.TextDocument.Version)
	return nil
}

func (h *handler) DidChange(ctx context.Context, params *protocol.DidChangeTextDocumentParams) error {
	h.s.record("textDocument/didChange", mustMarshal(params))
	h.publish(ctx, string(params.TextDocument.URI), params.TextDocument.Version)
	return nil
}

func (h *handler) DidSave(_ context.Context, params *protocol.DidSaveTextDocumentParams) error {
	h.s.record("textDocument/didSave", mustMarshal(params))
	return nil
}

func (h *handler) DidClose(_ context.Context, params *protocol.DidCloseTextDocumentParams) error {
	h.s.record("textDocument/didClose", mustMarshal(params))
	return nil
}

func (h *handler) SemanticTokensRange(_ context.Context, params *protocol.SemanticTokensRangeParams) (*protocol.SemanticTokens, error) {
	h.s.record("textDocument/semanticTokens/range", mustMarshal(params))
	data := []uint32{1, 0, 3, 4, 2, 0, 4, 3, 3, 0} // line 1: a readonly variable at 0-3, a parameter at 4-7, by the legend's indexes
	if h.s.Tokens != nil {
		data = h.s.Tokens(string(params.TextDocument.URI))
	}
	return &protocol.SemanticTokens{Data: data}, nil
}

func (h *handler) Completion(ctx context.Context, params *protocol.CompletionParams) (protocol.CompletionResult, error) {
	h.s.record("textDocument/completion", mustMarshal(params))
	if h.s.Completion != nil {
		return h.s.Completion(ctx, params)
	}
	detail := protocol.NewOptional("untyped string")
	return &protocol.CompletionList{Items: []protocol.CompletionItem{{Label: "Greeting", Kind: protocol.CompletionItemKindConstant, Detail: detail}}}, nil
}

func (h *handler) CompletionResolve(ctx context.Context, item *protocol.CompletionItem) (*protocol.CompletionItem, error) {
	h.s.record("completionItem/resolve", mustMarshal(item))
	if h.s.ResolveCompletion == nil {
		return nil, jsonrpc2.ErrMethodNotFound
	}
	return h.s.ResolveCompletion(ctx, item)
}

func (h *handler) CodeAction(ctx context.Context, params *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
	h.s.record("textDocument/codeAction", mustMarshal(params))
	if h.s.CodeActions == nil {
		return nil, jsonrpc2.ErrMethodNotFound
	}
	return h.s.CodeActions(ctx, params)
}

func (h *handler) CodeActionResolve(ctx context.Context, params *protocol.CodeAction) (*protocol.CodeAction, error) {
	h.s.record("codeAction/resolve", mustMarshal(params))
	if h.s.Resolve == nil {
		return nil, jsonrpc2.ErrMethodNotFound
	}
	return h.s.Resolve(ctx, params)
}

func (h *handler) ExecuteCommand(ctx context.Context, params *protocol.ExecuteCommandParams) (protocol.LSPAny, error) {
	h.s.record("workspace/executeCommand", mustMarshal(params))
	if h.s.ExecuteCommand == nil {
		return nil, jsonrpc2.ErrMethodNotFound
	}
	return h.s.ExecuteCommand(ctx, params, h.sess.client)
}

func (h *handler) Definition(ctx context.Context, params *protocol.DefinitionParams) (protocol.DefinitionResult, error) {
	h.s.record("textDocument/definition", mustMarshal(params))
	if h.s.Definition != nil {
		return h.s.Definition(ctx, params)
	}
	return protocol.LocationSlice{}, nil
}

func (h *handler) References(ctx context.Context, params *protocol.ReferenceParams) ([]protocol.Location, error) {
	h.s.record("textDocument/references", mustMarshal(params))
	if h.s.References != nil {
		return h.s.References(ctx, params)
	}
	return []protocol.Location{}, nil
}

func (h *handler) Implementation(ctx context.Context, params *protocol.ImplementationParams) (protocol.DefinitionResult, error) {
	h.s.record("textDocument/implementation", mustMarshal(params))
	if !h.s.Implements {
		return nil, jsonrpc2.ErrMethodNotFound
	}
	if h.s.Implementation != nil {
		return h.s.Implementation(ctx, params)
	}
	return protocol.LocationSlice{}, nil
}

func (h *handler) Formatting(ctx context.Context, params *protocol.DocumentFormattingParams) ([]protocol.TextEdit, error) {
	h.s.record("textDocument/formatting", mustMarshal(params))
	if !h.s.Formats {
		return nil, jsonrpc2.ErrMethodNotFound
	}
	if h.s.Formatting != nil {
		return h.s.Formatting(ctx, params)
	}
	return []protocol.TextEdit{}, nil
}

func (h *handler) Hover(ctx context.Context, params *protocol.HoverParams) (*protocol.Hover, error) {
	h.s.record("textDocument/hover", mustMarshal(params))
	if !h.s.Hovers {
		return nil, jsonrpc2.ErrMethodNotFound
	}
	if h.s.Hover != nil {
		return h.s.Hover(ctx, params)
	}
	return &protocol.Hover{Contents: protocol.String("lsptest")}, nil
}

func (h *handler) SignatureHelp(ctx context.Context, params *protocol.SignatureHelpParams) (*protocol.SignatureHelp, error) {
	h.s.record("textDocument/signatureHelp", mustMarshal(params))
	if !h.s.SignatureHelps {
		return nil, jsonrpc2.ErrMethodNotFound
	}
	if h.s.SignatureHelp != nil {
		return h.s.SignatureHelp(ctx, params)
	}
	return &protocol.SignatureHelp{Signatures: []protocol.SignatureInformation{{Label: "f()"}}}, nil
}

func (h *handler) Rename(ctx context.Context, params *protocol.RenameParams) (*protocol.WorkspaceEdit, error) {
	h.s.record("textDocument/rename", mustMarshal(params))
	if h.s.Rename == nil {
		return nil, jsonrpc2.ErrMethodNotFound
	}
	return h.s.Rename(ctx, params)
}

func (h *handler) Shutdown(_ context.Context) error {
	h.s.record("shutdown", nil)
	return nil
}

func (h *handler) Exit(_ context.Context) error {
	h.s.record("exit", nil)
	go h.sess.end() // the process goes, as a real one does on exit
	return nil
}

// publish reports the document's diagnostics with its version.
func (h *handler) publish(ctx context.Context, u string, version int32) {
	items := []protocol.Diagnostic{{
		Range:    protocol.Range{Start: protocol.Position{Line: 1}, End: protocol.Position{Line: 1, Character: 3}},
		Severity: protocol.DiagnosticSeverityError,
		Message:  protocol.String("undefined: name"),
	}}
	if h.s.Diagnostics != nil {
		items = h.s.Diagnostics(u, version)
	}
	params := protocol.PublishDiagnosticsParams{URI: uri.URI(u), Diagnostics: items}
	params.Version.Set(version)
	_ = h.sess.client.PublishDiagnostics(ctx, &params)
}

// pipe is the client's end of a session: a Process over the pipes whose
// Wait returns when the server ended it.
type pipe struct {
	reader io.ReadCloser
	writer io.WriteCloser
	once   sync.Once
	done   <-chan struct{}
}

func (p *pipe) Read(b []byte) (int, error)  { return p.reader.Read(b) }
func (p *pipe) Write(b []byte) (int, error) { return p.writer.Write(b) }
func (p *pipe) Wait() error                 { <-p.done; return nil }

func (p *pipe) Close() error {
	p.once.Do(func() { _ = p.writer.Close() })
	return nil
}

func (p *pipe) Kill() error { return p.Close() }

type duplex struct {
	reader io.ReadCloser
	writer io.WriteCloser
	once   sync.Once
}

func (d *duplex) Read(b []byte) (int, error)  { return d.reader.Read(b) }
func (d *duplex) Write(b []byte) (int, error) { return d.writer.Write(b) }
func (d *duplex) Close() error {
	d.once.Do(func() {
		_ = d.writer.Close()
		_ = d.reader.Close()
	})
	return nil
}

func boolPointer(v bool) *bool { return &v }

func kindPointer(incremental bool) *protocol.TextDocumentSyncKind {
	kind := protocol.TextDocumentSyncKindFull
	if incremental {
		kind = protocol.TextDocumentSyncKindIncremental
	}
	return &kind
}

func mustMarshal(v any) jsonrpc2.RawMessage {
	data, err := protocol.Marshal(v)
	if err != nil {
		panic(err)
	}
	return data
}
