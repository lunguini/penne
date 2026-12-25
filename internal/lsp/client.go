package lsp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/penne/internal/lang"
)

// ErrSemanticTokensUnsupported is what a range request returns from a server
// that does not provide semantic tokens for ranges.
var ErrSemanticTokensUnsupported = errors.New("language server does not support semantic tokens for a range")

// initializeTimeout bounds the initialize handshake and a semantic-token
// request; shutdownTimeout the shutdown handshake.
const (
	initializeTimeout = 15 * time.Second
	requestTimeout    = 10 * time.Second
	shutdownTimeout   = 2 * time.Second
)

// client is one server connection: Penne's side of the protocol for one
// session. Its methods may be called from any goroutine (the service's loop
// syncs documents, the loop's Latest work requests tokens); the connection
// serializes writes.
type client struct {
	protocol.UnimplementedClient // every other server-to-client message is a no-op or "not implemented"
	conn                         jsonrpc2.Conn
	server                       protocol.Server
	folder                       protocol.WorkspaceFolder
	legend                       protocol.SemanticTokensLegend
	tokens                       bool           // the server answers semantic-token range requests
	incremental                  bool           // it takes incremental didChange (else whole documents)
	completion                   bool           // the server offers completion
	triggers                     []string       // the characters it says start a completion
	resolvesCompletion           bool           // it fills in items' details on completionItem/resolve
	definition                   bool           // the server offers textDocument/definition
	implementation               bool           // the server offers textDocument/implementation
	references                   bool           // the server offers textDocument/references
	rename                       bool           // the server offers textDocument/rename
	hover                        bool           // the server offers textDocument/hover
	signatureHelp                bool           // the server offers textDocument/signatureHelp
	formatting                   bool           // the server offers textDocument/formatting
	settings                     []byte         // its configuration as JSON, when it asks (nil: nothing set)
	sections                     bool           // it asks for it by section
	options                      []byte         // its initialization options (nil: none)
	codeActions                  bool           // the server offers code actions
	resolvesActions              bool           // and fills in their edits on codeAction/resolve
	features                                    // workspace symbols, hierarchies, inlay hints (features.go)
	pulls                                       // diagnostics given when asked (pull.go)
	fileOperations                              // the files it follows (filemoves.go)
	says                                        // what it says of itself (says.go)
	preparesRename               bool           // it says beforehand what can be renamed
	typescript                   bool           // it passes requests on to a tsserver (tsserver.go)
	offers                       Offers         // the rest (offers.go)
	only                         []lang.Feature // what it is asked for (nil: all it offers)

	onDiagnostics func(Diagnostics)
	onMessage     func(*protocol.ShowMessageParams)
	onWatch       func(edit func([]watch) []watch) // the files to tell of changed (watch.go)
	onApplyEdit   func(context.Context, WorkspaceEdit) (applied bool, reason string)
}

// newClient starts serving Penne's client side over stream, answering the
// server's settings requests with settings (nil: nothing set).
func newClient(stream jsonrpc2.Stream, root string, settings []byte, onDiagnostics func(Diagnostics)) *client {
	c := &client{folder: protocol.WorkspaceFolder{URI: uri.File(root), Name: filepath.Base(root)}, settings: settings, onDiagnostics: onDiagnostics, incremental: true, pulls: pulls{pulling: map[string]context.CancelFunc{}}}
	// The connection's context is its own: a cancelled caller must still be
	// able to perform the shutdown handshake before it closes.
	_, c.conn, c.server = protocol.NewClient(context.Background(), c, stream)
	return c
}

// initialize performs the lifecycle handshake and reads the server's
// capabilities.
func (c *client) initialize(ctx context.Context) error {
	pid := int32(os.Getpid())
	rootURI := c.folder.URI
	params := &protocol.InitializeParams{
		ProcessID:    &pid,
		RootURI:      &rootURI, //nolint:staticcheck // servers that predate workspace folders still read it
		ClientInfo:   protocol.ClientInfo{Name: "penne"},
		Capabilities: capabilities(),
	}
	if c.movesFiles {
		params.Capabilities.Workspace.WorkspaceEdit.ResourceOperations = []protocol.ResourceOperationKind{protocol.ResourceOperationKindRename}
	}
	params.InitializationOptions = c.options
	params.WorkspaceFolders = protocol.NewNullable([]protocol.WorkspaceFolder{c.folder})
	ctx, cancel := context.WithTimeout(ctx, initializeTimeout)
	defer cancel()
	result, err := c.server.Initialize(ctx, params)
	if err != nil {
		return fmt.Errorf("initialize: %w", err)
	}
	c.name = strings.Clone(result.ServerInfo.Name)
	c.readCapabilities(result.Capabilities)
	if err := c.server.Initialized(ctx, &protocol.InitializedParams{}); err != nil {
		return fmt.Errorf("initialized: %w", err)
	}
	return nil
}

// capabilities is what Penne tells a server it can do: incremental text
// sync with save notifications, diagnostics tagged with the document
// version, semantic tokens for full documents and ranges, completion
// (completionCapabilities), code actions and the edits and commands they
// make (codeActionCapabilities, workspaceEditCapabilities), definitions,
// implementations, references, hover (markdown or plain text), signature
// help (with label offsets and a request context), formatting, and UTF-16
// positions (the only encoding it converts).
func capabilities() protocol.ClientCapabilities {
	cs := protocol.ClientCapabilities{
		Workspace: &protocol.WorkspaceClientCapabilities{
			WorkspaceFolders: boolPointer(true),
			Configuration:    boolPointer(true),
		},
		TextDocument: &protocol.TextDocumentClientCapabilities{
			Synchronization: &protocol.TextDocumentSyncClientCapabilities{DynamicRegistration: boolPointer(false), DidSave: boolPointer(true)},
			PublishDiagnostics: &protocol.PublishDiagnosticsClientCapabilities{
				VersionSupport:          boolPointer(true),
				DiagnosticsCapabilities: protocol.DiagnosticsCapabilities{DataSupport: boolPointer(true)},
			},
			SemanticTokens: protocol.SemanticTokensClientCapabilities{
				DynamicRegistration: boolPointer(false),
				Requests: protocol.ClientSemanticTokensRequestOptions{
					Range: protocol.Boolean(true),
					Full:  protocol.Boolean(true),
				},
				TokenTypes: []string{
					"namespace", "type", "class", "enum", "interface", "struct", "typeParameter",
					"parameter", "variable", "property", "enumMember", "event", "function", "method",
					"macro", "keyword", "modifier", "comment", "string", "number", "regexp", "operator", "decorator",
				},
				TokenModifiers: []string{
					"declaration", "definition", "readonly", "static", "deprecated", "abstract", "async",
					"modification", "documentation", "defaultLibrary",
				},
				Formats:                 []protocol.TokenFormat{protocol.TokenFormatRelative},
				OverlappingTokenSupport: boolPointer(false),
				MultilineTokenSupport:   boolPointer(false),
				AugmentsSyntaxTokens:    boolPointer(true),
			},
			Completion:     completionCapabilities(),
			CodeAction:     codeActionCapabilities(),
			Definition:     &protocol.DefinitionClientCapabilities{DynamicRegistration: boolPointer(false), LinkSupport: boolPointer(true)},
			Implementation: &protocol.ImplementationClientCapabilities{DynamicRegistration: boolPointer(false), LinkSupport: boolPointer(true)},
			Rename:         &protocol.RenameClientCapabilities{DynamicRegistration: boolPointer(false), PrepareSupport: boolPointer(true)},
			References:     &protocol.ReferenceClientCapabilities{DynamicRegistration: boolPointer(false)},
			Hover: &protocol.HoverClientCapabilities{
				DynamicRegistration: boolPointer(false),
				ContentFormat:       []protocol.MarkupKind{protocol.MarkupKindMarkdown, protocol.MarkupKindPlainText},
			},
			SignatureHelp: &protocol.SignatureHelpClientCapabilities{
				DynamicRegistration: boolPointer(false),
				SignatureInformation: &protocol.ClientSignatureInformationOptions{
					DocumentationFormat:  []protocol.MarkupKind{protocol.MarkupKindMarkdown, protocol.MarkupKindPlainText},
					ParameterInformation: &protocol.ClientSignatureParameterInformationOptions{LabelOffsetSupport: boolPointer(true)},
				},
				ContextSupport: boolPointer(true),
			},
			Formatting: &protocol.DocumentFormattingClientCapabilities{DynamicRegistration: boolPointer(false)},
		},
		General: &protocol.GeneralClientCapabilities{
			PositionEncodings: []protocol.PositionEncodingKind{protocol.PositionEncodingKindUTF16},
		},
	}
	workspaceEditCapabilities(cs.Workspace)
	featureCapabilities(&cs)
	offerCapabilities(&cs)
	pullCapabilities(&cs)
	watchCapabilities(&cs)
	fileOperationCapabilities(&cs)
	saysCapabilities(&cs)
	return cs
}

func boolPointer(value bool) *bool { return &value }

// readCapabilities keeps what the rest of the client depends on: how
// documents sync, the semantic-token legend (and whether ranges are
// served), and whether it offers completion, definitions, implementations,
// references, hover, signature help and formatting.
func (c *client) readCapabilities(cs protocol.ServerCapabilities) {
	if sync, ok := cs.TextDocumentSync.(*protocol.TextDocumentSyncOptions); ok && sync.Change != nil {
		c.incremental = *sync.Change == protocol.TextDocumentSyncKindIncremental
	} else if kind, ok := cs.TextDocumentSync.(protocol.TextDocumentSyncKind); ok {
		c.incremental = kind == protocol.TextDocumentSyncKindIncremental
	}
	c.readCodeActionCapabilities(cs)
	c.readFeatures(cs)
	c.readPulls(cs)
	c.readFileOperations(cs)
	c.offers = offersOf(cs)
	c.typescript = slices.Contains(cs.ExecuteCommandProvider.Commands, commandTSServerRequest)
	if p := cs.CompletionProvider; p != nil {
		c.completion, c.triggers = true, append([]string(nil), p.TriggerCharacters...)
		c.resolvesCompletion = p.ResolveProvider != nil && *p.ResolveProvider
	}
	c.definition = served(cs.DefinitionProvider)
	c.implementation = served(cs.ImplementationProvider)
	c.rename = served(cs.RenameProvider)
	if o, ok := cs.RenameProvider.(*protocol.RenameOptions); ok && o != nil {
		c.preparesRename = o.PrepareProvider != nil && *o.PrepareProvider
	}
	c.references = served(cs.ReferencesProvider)
	c.hover = served(cs.HoverProvider)
	c.signatureHelp = cs.SignatureHelpProvider != nil
	c.formatting = served(cs.DocumentFormattingProvider)
	switch p := cs.SemanticTokensProvider.(type) {
	case *protocol.SemanticTokensOptions:
		c.legend, c.tokens = p.Legend, served(p.Range)
	case *protocol.SemanticTokensRegistrationOptions:
		c.legend, c.tokens = p.Legend, served(p.Range)
	}
	c.limit()
}

// limit forgets what the server offers beyond what it is asked for
// (Server.For).
func (c *client) limit() {
	if len(c.only) == 0 {
		return
	}
	leave := func(f lang.Feature, offered ...*bool) {
		if !slices.Contains(c.only, f) {
			for _, o := range offered {
				*o = false
			}
		}
	}
	leave(lang.Diagnostics, &c.documentPull, &c.workspacePull)
	leave(lang.Completion, &c.completion, &c.resolvesCompletion)
	leave(lang.Hover, &c.hover)
	leave(lang.SignatureHelp, &c.signatureHelp)
	leave(lang.CodeActions, &c.codeActions, &c.resolvesActions)
	leave(lang.Formatting, &c.formatting, &c.offers.RangeFormatting)
	leave(lang.Definition, &c.definition, &c.implementation, &c.offers.TypeDefinition, &c.offers.Declaration)
	leave(lang.References, &c.references, &c.callHierarchy, &c.typeHierarchy)
	leave(lang.Rename, &c.rename)
	leave(lang.Symbols, &c.workspaceSymbols)
	leave(lang.Highlights, &c.offers.Highlights)
	leave(lang.Links, &c.offers.Links)
	leave(lang.Colors, &c.offers.Colors)
	leave(lang.SemanticTokens, &c.tokens)
	leave(lang.InlayHints, &c.inlayHints)
}

// gives reports whether the server is asked for f.
func (c *client) gives(f lang.Feature) bool { return len(c.only) == 0 || slices.Contains(c.only, f) }

// served reads a capability a server gives as a Boolean or as its
// options: offered when true, or when the options are there.
func served(value any) bool {
	if b, ok := value.(protocol.Boolean); ok {
		return bool(b)
	}
	v := reflect.ValueOf(value)
	return v.IsValid() && (v.Kind() != reflect.Pointer || !v.IsNil())
}

func (c *client) identifier(u string) protocol.TextDocumentIdentifier {
	return protocol.TextDocumentIdentifier{URI: uri.URI(u)}
}

func (c *client) didOpen(ctx context.Context, u, language, text string, version int32) error {
	return c.server.DidOpen(ctx, &protocol.DidOpenTextDocumentParams{TextDocument: protocol.TextDocumentItem{
		URI: uri.URI(u), LanguageID: protocol.LanguageKind(LanguageID(language)), Version: version, Text: text,
	}})
}

// didChange sends one replacement (incremental servers), else the whole
// document text.
func (c *client) didChange(ctx context.Context, u string, version int32, change Change, text string) error {
	event := protocol.TextDocumentContentChangeEvent(&protocol.TextDocumentContentChangePartial{Range: protocolRange(change.Range), Text: change.Text})
	if !c.incremental {
		event = &protocol.TextDocumentContentChangeWholeDocument{Text: text}
	}
	return c.server.DidChange(ctx, &protocol.DidChangeTextDocumentParams{
		TextDocument:   protocol.VersionedTextDocumentIdentifier{TextDocumentIdentifier: c.identifier(u), Version: version},
		ContentChanges: []protocol.TextDocumentContentChangeEvent{event},
	})
}

func (c *client) didSave(ctx context.Context, u string) error {
	return c.server.DidSave(ctx, &protocol.DidSaveTextDocumentParams{TextDocument: c.identifier(u)})
}

func (c *client) didClose(ctx context.Context, u string) error {
	return c.server.DidClose(ctx, &protocol.DidCloseTextDocumentParams{TextDocument: c.identifier(u)})
}

// semanticTokens asks for the tokens of r in the document as last synced.
func (c *client) semanticTokens(ctx context.Context, u string, r Range) ([]Token, error) {
	if !c.tokens {
		return nil, ErrSemanticTokensUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	result, err := callCopied[*protocol.SemanticTokens](ctx, c, protocol.MethodTextDocumentSemanticTokensRange, &protocol.SemanticTokensRangeParams{
		TextDocument: c.identifier(u),
		Range:        protocolRange(r),
	})
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, nil
	}
	return DecodeSemanticTokens(result.Data, c.legend), nil
}

// shutdown ends the session by the protocol: a shutdown request, an exit
// notification, then the connection. Each step is best effort within its
// budget so a hung server never holds the quit.
func (c *client) shutdown(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, shutdownTimeout)
	defer cancel()
	_ = c.server.Shutdown(ctx)
	_ = c.server.Exit(context.WithoutCancel(ctx))
	_ = c.conn.Close()
}

func (c *client) close() { _ = c.conn.Close() }

// PublishDiagnostics forwards a server's diagnostics with the version they
// were computed for, when it says.
func (c *client) PublishDiagnostics(_ context.Context, params *protocol.PublishDiagnosticsParams) error {
	d := Diagnostics{URI: string(params.URI)}
	if v, ok := params.Version.Get(); ok {
		d.Version = &v
	}
	d.Items = diagnosticsFrom(params.Diagnostics)
	if c.onDiagnostics != nil && c.gives(lang.Diagnostics) {
		c.onDiagnostics(d)
	}
	return nil
}

// diagnosticsFrom is what a server said, published or pulled, as Penne
// keeps it.
func diagnosticsFrom(items []protocol.Diagnostic) []Diagnostic {
	var out []Diagnostic
	for _, item := range items {
		source, _ := item.Source.Get()
		out = append(out, Diagnostic{
			Range:    rangeFrom(item.Range),
			Severity: Severity(item.Severity),
			Message:  diagnosticMessage(item.Message),
			proto:    &item,
			Source:   source,
			Code:     diagnosticCode(item.Code),
		})
	}
	return out
}

func diagnosticCode(code protocol.ProgressToken) string {
	switch value := code.(type) {
	case protocol.String:
		return string(value)
	case protocol.Integer:
		return strconv.FormatInt(int64(value), 10)
	}
	return ""
}

// diagnosticMessage flattens a diagnostic's message or a completion item's
// documentation: a string, or the text of markup (the generated type names the string-or-markup union after a
// feature that shares it).
func diagnosticMessage(value protocol.InlayHintTooltip) string {
	switch message := value.(type) {
	case protocol.String:
		return string(message)
	case *protocol.MarkupContent:
		if message != nil {
			return message.Value
		}
	}
	return ""
}

// Configuration answers a settings request with the server's configured
// settings (its table entry; nothing set when it has none).
func (c *client) Configuration(_ context.Context, params *protocol.ConfigurationParams) ([]protocol.LSPAny, error) {
	settings := protocol.LSPAny(c.settings)
	if len(settings) == 0 {
		settings = protocol.LSPAny("{}")
	}
	out := make([]protocol.LSPAny, len(params.Items))
	for i, item := range params.Items {
		out[i] = settings
		if c.sections {
			out[i] = section(settings, optional(item.Section))
		}
	}
	return out, nil
}

// WorkspaceFolders names the one folder a service was started for.
func (c *client) WorkspaceFolders(context.Context) ([]protocol.WorkspaceFolder, error) {
	return []protocol.WorkspaceFolder{c.folder}, nil
}
