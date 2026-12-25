package lsp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"

	"go.lsp.dev/uri"

	"github.com/lunguini/penne/internal/lang"
)

// ErrCodeActionsUnsupported is what a code-action request returns from a
// server that offers none.
var ErrCodeActionsUnsupported = errors.New("language server does not offer code actions")

// CodeActionQuery is what a code-action request asks: the document at the
// version the server must have synced first, the range (the selection, or
// the caret's point or the problem it is on), and the problems there, as
// the server published them with their ranges where they are now.
type CodeActionQuery struct {
	URI         string
	Version     int32
	Range       Range
	Diagnostics []Diagnostic
	Only        []string // the action kinds the server should return (LSP CodeActionContext.Only)
}

// FileEdit is the edits a workspace edit makes to one document, in that
// document's LSP coordinates; Version, when set, is the version they were
// computed for (an open document that moved on since must not take them).
type FileEdit struct {
	URI     string
	Version *int32
	Edits   []TextEdit
}

// WorkspaceEdit is a change to one or more documents (text edits only:
// Penne does not tell servers it creates, renames or deletes files).
type WorkspaceEdit struct {
	Files []FileEdit
}

// Command is a server command: run through ExecuteCommand.
type Command struct {
	Title     string
	Command   string
	Arguments []protocol.LSPAny

	origin *Service // whose command it is
}

// CodeAction is one action a server offers. Edit is applied before
// Command is run; an action with neither may get its edit by
// ResolveCodeAction. Disabled says why it cannot be applied now.
type CodeAction struct {
	Title     string
	Kind      string
	Preferred bool
	Disabled  string
	Edit      *WorkspaceEdit
	Command   *Command

	raw    *protocol.CodeAction // as the server sent it, for resolving; nil for a bare command
	origin *Service             // whose action it is
}

// QuickFix reports a quick fix (its kind, or one under it).
func (a CodeAction) QuickFix() bool {
	return a.Kind == string(protocol.CodeActionKindQuickFix) || strings.HasPrefix(a.Kind, string(protocol.CodeActionKindQuickFix)+".")
}

// Source reports a source action (its kind, or one under it): about the
// whole file or package, not the code at hand (organize imports, browse
// the documentation, split the package).
func (a CodeAction) Source() bool {
	return a.Kind == string(protocol.CodeActionKindSource) || strings.HasPrefix(a.Kind, string(protocol.CodeActionKindSource)+".")
}

// CodeActions asks the server for the actions at q.Range, after it has
// synced q.Version of the document. It waits for the sync, and for a
// server that is starting, until ctx is done.
func (s *Service) CodeActions(ctx context.Context, q CodeActionQuery) ([]CodeAction, error) {
	return joined(ctx, s, lang.CodeActions, func(a CodeAction) [2]string { return [2]string{a.Kind, a.Title} }, func(ctx context.Context, s *Service) ([]CodeAction, error) { return s.codeActionsOne(ctx, q) })
}

func (s *Service) codeActionsOne(ctx context.Context, q CodeActionQuery) ([]CodeAction, error) {
	c, err := s.whenSynced(ctx, q.URI, q.Version)
	if err != nil {
		return nil, err
	}
	if !c.codeActions {
		return nil, ErrCodeActionsUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	diags := make([]protocol.Diagnostic, 0, len(q.Diagnostics))
	for _, d := range q.Diagnostics {
		diags = append(diags, d.wire())
	}
	var only []protocol.CodeActionKind
	if len(q.Only) > 0 {
		only = make([]protocol.CodeActionKind, len(q.Only))
		for i, kind := range q.Only {
			only[i] = protocol.CodeActionKind(kind)
		}
	}
	result, err := c.codeActionRequest(ctx, &protocol.CodeActionParams{
		TextDocument: c.identifier(q.URI),
		Range:        protocolRange(q.Range),
		Context:      protocol.CodeActionContext{Diagnostics: diags, Only: only, TriggerKind: protocol.CodeActionTriggerKindInvoked},
	})
	if err != nil {
		return nil, err
	}
	out := make([]CodeAction, 0, len(result))
	for _, r := range result {
		switch a := r.(type) {
		case *protocol.Command:
			if a != nil {
				out = append(out, CodeAction{Title: a.Title, Command: command(*a)}.of(s))
			}
		case *protocol.CodeAction:
			if a != nil {
				out = append(out, codeAction(a).of(s))
			}
		}
	}
	return out, nil
}

// codeActionRequest is the server's CodeAction through callCopied.
func (c *client) codeActionRequest(ctx context.Context, params *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
	return callCopied[[]protocol.CommandOrCodeAction](ctx, c, protocol.MethodTextDocumentCodeAction, params)
}

// callCopied calls method without the protocol's aliasing: protocol
// v1.0.1 decodes some results straight from the connection's read buffer
// with strings that point into it, and the next message read overwrites
// them (code-action titles became other messages' bytes). The result is
// taken as raw bytes (the codec copies those) and decoded from that copy,
// which nothing reuses. A null result is T's zero value.
func callCopied[T any](ctx context.Context, c *client, method string, params any) (T, error) {
	var out T
	var raw jsonrpc2.RawMessage
	if err := protocol.Call(ctx, c.conn, method, params, &raw); err != nil {
		return out, err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return out, nil
	}
	err := protocol.Unmarshal(raw, &out)
	return out, err
}

// ResolveCodeAction fills in an action's edit, when it has none and the
// server resolves actions; any other action comes back as it is.
func (s *Service) ResolveCodeAction(ctx context.Context, a CodeAction) (CodeAction, error) {
	if a.raw == nil || a.Edit != nil {
		return a, nil
	}
	origin := s.from(a.origin)
	c, err := origin.running()
	if err != nil {
		return a, err
	}
	if !c.resolvesActions {
		return a, nil
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	resolved, err := c.server.CodeActionResolve(ctx, a.raw)
	if err != nil {
		return a, err
	}
	if resolved == nil {
		return a, nil
	}
	return codeAction(resolved).of(origin), nil
}

// ExecuteCommand runs a server command; the server may ask for edits
// meanwhile (EventApplyEdit).
func (s *Service) ExecuteCommand(ctx context.Context, cmd Command) error {
	c, err := s.from(cmd.origin).running()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	_, err = c.server.ExecuteCommand(ctx, &protocol.ExecuteCommandParams{Command: cmd.Command, Arguments: cmd.Arguments})
	return err
}

// running is the running server's client.
func (s *Service) running() (*client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client == nil {
		return nil, ErrStopped
	}
	return s.client, nil
}

// applyEditTimeout bounds how long a server's workspace/applyEdit waits for
// the app to apply it.
const applyEditTimeout = 10 * time.Second

// applyEditHandler is how a session hands a server's edit request to the
// app: an EventApplyEdit whose Reply it waits for, bounded.
func applyEditHandler(emit func(Event)) func(context.Context, WorkspaceEdit) (bool, string) {
	return func(ctx context.Context, edit WorkspaceEdit) (bool, string) {
		type answer struct {
			applied bool
			reason  string
		}
		done := make(chan answer, 1)
		emit(Event{Kind: EventApplyEdit, Edit: edit, Reply: func(applied bool, reason string) {
			select {
			case done <- answer{applied, reason}:
			default: // replied already
			}
		}})
		timer := time.NewTimer(applyEditTimeout)
		defer timer.Stop()
		select {
		case a := <-done:
			return a.applied, a.reason
		case <-ctx.Done():
			return false, "cancelled"
		case <-timer.C:
			return false, "the editor did not answer"
		}
	}
}

// ApplyEdit answers a server's request to change documents: the app
// applies it (onApplyEdit) or says why not.
func (c *client) ApplyEdit(ctx context.Context, params *protocol.ApplyWorkspaceEditParams) (*protocol.ApplyWorkspaceEditResult, error) {
	fail := func(reason string) (*protocol.ApplyWorkspaceEditResult, error) {
		return &protocol.ApplyWorkspaceEditResult{Applied: false, FailureReason: &reason}, nil
	}
	edit, err := workspaceEdit(params.Edit)
	if err != nil {
		return fail(err.Error())
	}
	if c.onApplyEdit == nil {
		return fail("edits are not applied here")
	}
	applied, reason := c.onApplyEdit(ctx, edit)
	if !applied {
		return fail(reason)
	}
	return &protocol.ApplyWorkspaceEditResult{Applied: true}, nil
}

// codeAction converts a server's action; an edit Penne cannot apply makes
// it disabled.
func codeAction(a *protocol.CodeAction) CodeAction {
	out := CodeAction{Title: a.Title, Disabled: a.Disabled.Reason, raw: a}
	if a.Kind != nil {
		out.Kind = string(*a.Kind)
	}
	if a.IsPreferred != nil {
		out.Preferred = *a.IsPreferred
	}
	if a.Edit != nil {
		edit, err := workspaceEdit(*a.Edit)
		if err != nil && out.Disabled == "" {
			out.Disabled = err.Error()
		}
		out.Edit = &edit
	}
	if a.Command.Command != "" {
		out.Command = command(a.Command)
	}
	return out
}

// of is a as s's own: resolving it and running its command ask s.
func (a CodeAction) of(s *Service) CodeAction {
	a.origin = s
	if a.Command != nil {
		a.Command.origin = s
	}
	return a
}

func command(c protocol.Command) *Command {
	return &Command{Title: c.Title, Command: c.Command, Arguments: c.Arguments}
}

// errFileOperations is an edit that would create, rename or delete files.
var errFileOperations = errors.New("it creates, renames or deletes files")

// workspaceEdit converts either shape of edit: document changes (text
// edits by versioned document) or changes by URI, in a stable order.
func workspaceEdit(e protocol.WorkspaceEdit) (WorkspaceEdit, error) {
	var out WorkspaceEdit
	if len(e.DocumentChanges) > 0 {
		for _, change := range e.DocumentChanges {
			te, ok := change.(*protocol.TextDocumentEdit)
			if !ok || te == nil || te.TextDocument.URI == "" { // a file operation the decoder took for a text edit (one without its kind)
				return WorkspaceEdit{}, errFileOperations
			}
			fe := FileEdit{URI: string(te.TextDocument.URI), Version: te.TextDocument.Version}
			for _, el := range te.Edits {
				edit, err := elementEdit(el)
				if err != nil {
					return WorkspaceEdit{}, err
				}
				fe.Edits = append(fe.Edits, edit)
			}
			out.Files = append(out.Files, fe)
		}
		return out, nil
	}
	uris := make([]uri.URI, 0, len(e.Changes))
	for u := range e.Changes {
		uris = append(uris, u)
	}
	slices.Sort(uris)
	for _, u := range uris {
		out.Files = append(out.Files, FileEdit{URI: string(u), Edits: textEdits(e.Changes[u])})
	}
	return out, nil
}

// elementEdit is a document edit's text edit (an annotated one's too; a
// snippet edit's snippet as its text).
func elementEdit(el protocol.TextDocumentEditElement) (TextEdit, error) {
	switch e := el.(type) {
	case *protocol.TextEdit:
		if e != nil {
			return TextEdit{Range: rangeFrom(e.Range), NewText: e.NewText}, nil
		}
	case *protocol.AnnotatedTextEdit:
		if e != nil {
			return TextEdit{Range: rangeFrom(e.Range), NewText: e.NewText}, nil
		}
	}
	return TextEdit{}, fmt.Errorf("an edit of a kind Penne does not apply (%T)", el)
}

// wire is the diagnostic as the server published it (its code, source
// and data, which servers match fixes by), at its range now.
func (d Diagnostic) wire() protocol.Diagnostic {
	var out protocol.Diagnostic
	if d.proto != nil {
		out = *d.proto
	} else {
		out = protocol.Diagnostic{Severity: protocol.DiagnosticSeverity(d.Severity), Message: protocol.String(d.Message)}
	}
	out.Range = protocolRange(d.Range)
	return out
}

// codeActionCapabilities is what Penne tells a server about code actions:
// literal actions of every kind it lists, preferred and disabled ones,
// data kept for resolving, and resolving their edit lazily.
func codeActionCapabilities() *protocol.CodeActionClientCapabilities {
	return &protocol.CodeActionClientCapabilities{
		DynamicRegistration: boolPointer(false),
		CodeActionLiteralSupport: protocol.ClientCodeActionLiteralOptions{CodeActionKind: protocol.ClientCodeActionKindOptions{ValueSet: []protocol.CodeActionKind{
			protocol.CodeActionKindEmpty, protocol.CodeActionKindQuickFix, protocol.CodeActionKindRefactor,
			protocol.CodeActionKindRefactorExtract, protocol.CodeActionKindRefactorInline, protocol.CodeActionKindRefactorMove,
			protocol.CodeActionKindRefactorRewrite, protocol.CodeActionKindSource, protocol.CodeActionKindSourceOrganizeImports,
			protocol.CodeActionKindSourceFixAll,
		}}},
		IsPreferredSupport: boolPointer(true),
		DisabledSupport:    boolPointer(true),
		DataSupport:        boolPointer(true),
		ResolveSupport:     protocol.ClientCodeActionResolveOptions{Properties: []string{"edit"}},
	}
}

// workspaceEditCapabilities: Penne applies servers' edits (text edits by
// versioned document; no file operations) and runs their commands.
func workspaceEditCapabilities(w *protocol.WorkspaceClientCapabilities) {
	w.ApplyEdit = boolPointer(true)
	w.WorkspaceEdit = &protocol.WorkspaceEditClientCapabilities{DocumentChanges: boolPointer(true)}
	w.ExecuteCommand = &protocol.ExecuteCommandClientCapabilities{DynamicRegistration: boolPointer(false)}
}

// readCodeActionCapabilities keeps whether the server offers code actions
// and resolves them.
func (c *client) readCodeActionCapabilities(cs protocol.ServerCapabilities) {
	switch p := cs.CodeActionProvider.(type) {
	case protocol.Boolean:
		c.codeActions = bool(p)
	case *protocol.CodeActionOptions:
		c.codeActions = p != nil
		c.resolvesActions = p != nil && p.ResolveProvider != nil && *p.ResolveProvider
	}
}
