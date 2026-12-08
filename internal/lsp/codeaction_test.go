package lsp

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/testwait"
)

func kindPointer(k protocol.CodeActionKind) *protocol.CodeActionKind { return &k }

// A code-action request carries the range and the problems as published
// (their code and data kept, at the range given now); the answer's
// commands and actions convert, edits by URI and by versioned document.
func TestCodeActionsRequestAndAnswer(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Diagnostics = func(string, int32) []protocol.Diagnostic {
		return []protocol.Diagnostic{{
			Range: protoRange(1, 8, 1, 11), Severity: protocol.DiagnosticSeverityError,
			Message: protocol.String("undefined: fmt"), Code: protocol.String("UndeclaredName"),
			Source: protocol.NewOptional("compiler"), Data: protocol.LSPAny(`{"fix":1}`),
		}}
	}
	var asked *protocol.CodeActionParams
	other := uri.File("/elsewhere/other.go")
	version := int32(1)
	fake.CodeActions = func(_ context.Context, params *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
		asked = params
		return []protocol.CommandOrCodeAction{
			&protocol.Command{Title: "Run fix", Command: "lsptest.fix", Arguments: []protocol.LSPAny{protocol.LSPAny(`"x"`)}},
			&protocol.CodeAction{
				Title: "Add import", Kind: kindPointer(protocol.CodeActionKindQuickFix), IsPreferred: boolPointer(true),
				Edit: &protocol.WorkspaceEdit{DocumentChanges: []protocol.DocumentChange{&protocol.TextDocumentEdit{
					TextDocument: protocol.OptionalVersionedTextDocumentIdentifier{TextDocumentIdentifier: protocol.TextDocumentIdentifier{URI: params.TextDocument.URI}, Version: &version},
					Edits:        []protocol.TextDocumentEditElement{&protocol.TextEdit{Range: protoRange(0, 9, 0, 9), NewText: "\nimport \"fmt\""}},
				}}},
			},
			&protocol.CodeAction{
				Title: "Fix both", Kind: kindPointer(protocol.CodeActionKindRefactorRewrite),
				Edit: &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{
					other: {{Range: protoRange(2, 0, 2, 1), NewText: "y"}},
				}},
			},
			// (protocol v1.0.1 writes a CreateFile's kind as "", and it
			// reads back as a text edit of no document: refused alike.)
			&protocol.CodeAction{
				Title: "Move to new file", Kind: kindPointer(protocol.CodeActionKindRefactorMove),
				Edit: &protocol.WorkspaceEdit{DocumentChanges: []protocol.DocumentChange{&protocol.CreateFile{ResourceOperation: protocol.ResourceOperation{Kind: "create"}, URI: other}}},
			},
		}, nil
	}
	service, fileURI := completing(t, fake)
	var init protocol.InitializeParams
	decode(t, fake.WaitFor(t, "initialize", 1), &init)
	ca := init.Capabilities.TextDocument.CodeAction
	if ca == nil || ca.IsPreferredSupport == nil || !*ca.IsPreferredSupport || !reflect.DeepEqual(ca.ResolveSupport.Properties, []string{"edit"}) ||
		init.Capabilities.Workspace.ApplyEdit == nil || !*init.Capabilities.Workspace.ApplyEdit {
		t.Fatalf("code action capabilities = %+v, workspace %+v", ca, init.Capabilities.Workspace)
	}

	diag := Diagnostic{Range: Range{Start: Position{Line: 1, Character: 8}, End: Position{Line: 1, Character: 11}}, Severity: SeverityError, Message: "undefined: fmt"}
	diag.proto = &protocol.Diagnostic{Range: protoRange(9, 9, 9, 9), Code: protocol.String("UndeclaredName"), Message: protocol.String("undefined: fmt"), Data: protocol.LSPAny(`{"fix":1}`)}
	at := Range{Start: Position{Line: 1, Character: 9}, End: Position{Line: 1, Character: 9}}
	actions, err := service.CodeActions(context.Background(), CodeActionQuery{URI: fileURI, Version: 1, Range: at, Diagnostics: []Diagnostic{diag}})
	if err != nil {
		t.Fatal(err)
	}
	if asked == nil || asked.Range != protoRange(1, 9, 1, 9) || len(asked.Context.Diagnostics) != 1 || asked.Context.TriggerKind != protocol.CodeActionTriggerKindInvoked {
		t.Fatalf("asked %+v", asked)
	}
	sent := asked.Context.Diagnostics[0]
	if sent.Range != protoRange(1, 8, 1, 11) || sent.Code != protocol.String("UndeclaredName") || string(sent.Data) != `{"fix":1}` {
		t.Fatalf("the problem sent = %+v", sent)
	}
	if len(actions) != 4 {
		t.Fatalf("actions = %+v", actions)
	}
	if a := actions[0]; a.Title != "Run fix" || a.Command == nil || a.Command.Command != "lsptest.fix" || a.Edit != nil {
		t.Fatalf("a bare command = %+v", a)
	}
	wantImport := &WorkspaceEdit{Files: []FileEdit{{URI: fileURI, Version: &version, Edits: []TextEdit{{Range: Range{Start: Position{Character: 9}, End: Position{Character: 9}}, NewText: "\nimport \"fmt\""}}}}}
	if a := actions[1]; a.Title != "Add import" || !a.Preferred || !a.QuickFix() || !reflect.DeepEqual(a.Edit, wantImport) {
		t.Fatalf("a quick fix = %+v (edit %+v)", a, a.Edit)
	}
	if a := actions[2]; a.QuickFix() || a.Disabled != "" || len(a.Edit.Files) != 1 || a.Edit.Files[0].URI != string(other) || a.Edit.Files[0].Version != nil {
		t.Fatalf("an edit by URI = %+v", a)
	}
	if a := actions[3]; a.Disabled == "" {
		t.Fatalf("an action creating a file is not disabled: %+v", a)
	}
}

// A server without code actions says so; one with them resolves an
// action's edit lazily, and leaves one that has its edit alone.
func TestCodeActionsResolveLazily(t *testing.T) {
	t.Parallel()
	bare := lsptest.New()
	service, fileURI := completing(t, bare)
	if _, err := service.CodeActions(context.Background(), CodeActionQuery{URI: fileURI, Version: 1}); !errors.Is(err, ErrCodeActionsUnsupported) {
		t.Fatalf("a server without code actions: %v", err)
	}

	fake := lsptest.New()
	fake.CodeActions = func(context.Context, *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
		return []protocol.CommandOrCodeAction{&protocol.CodeAction{Title: "Lazy", Data: protocol.LSPAny(`7`)}}, nil
	}
	fake.Resolve = func(_ context.Context, a *protocol.CodeAction) (*protocol.CodeAction, error) {
		a.Edit = &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{"file:///x.go": {{NewText: "x"}}}}
		return a, nil
	}
	service, fileURI = completing(t, fake)
	actions, err := service.CodeActions(context.Background(), CodeActionQuery{URI: fileURI, Version: 1})
	if err != nil || len(actions) != 1 || actions[0].Edit != nil {
		t.Fatalf("actions = %+v, %v", actions, err)
	}
	resolved, err := service.ResolveCodeAction(context.Background(), actions[0])
	if err != nil || resolved.Edit == nil || resolved.Edit.Files[0].Edits[0].NewText != "x" {
		t.Fatalf("resolved = %+v, %v", resolved, err)
	}
	var sent protocol.CodeAction
	decode(t, fake.WaitFor(t, "codeAction/resolve", 1), &sent)
	if string(sent.Data) != "7" {
		t.Fatalf("the action resolved lost its data: %+v", sent)
	}
	again, err := service.ResolveCodeAction(context.Background(), resolved)
	if err != nil || !reflect.DeepEqual(again, resolved) || len(fake.Messages("codeAction/resolve")) != 1 {
		t.Fatalf("an action with its edit was resolved again: %+v, %v", again, err)
	}
}

// A command runs on the server, which asks for an edit meanwhile: the
// request comes out as an event, and its answer goes back.
func TestExecuteCommandRelaysTheServersEdit(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.CodeActions = func(context.Context, *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
		return nil, nil
	}
	result := make(chan *protocol.ApplyWorkspaceEditResult, 1)
	fake.ExecuteCommand = func(ctx context.Context, params *protocol.ExecuteCommandParams, client protocol.Client) (protocol.LSPAny, error) {
		r, err := client.ApplyEdit(ctx, &protocol.ApplyWorkspaceEditParams{Edit: protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{"file:///a.go": {{NewText: params.Command}}}}})
		if err != nil {
			return nil, err
		}
		result <- r
		return nil, nil
	}
	service, _, events := startService(t, fake)
	waitEvent(t, events, EventReady)
	done := make(chan error, 1)
	go func() { done <- service.ExecuteCommand(context.Background(), Command{Command: "lsptest.fix"}) }()
	e := waitEvent(t, events, EventApplyEdit)
	if len(e.Edit.Files) != 1 || e.Edit.Files[0].URI != "file:///a.go" || e.Edit.Files[0].Edits[0].NewText != "lsptest.fix" {
		t.Fatalf("the edit asked for = %+v", e.Edit)
	}
	e.Reply(false, "the file changed")
	if err := testwait.Recv(t, done, "the command's end"); err != nil {
		t.Fatal(err)
	}
	r := testwait.Recv(t, result, "the server's answer")
	if r.Applied || r.FailureReason == nil || *r.FailureReason != "the file changed" {
		t.Fatalf("the server was answered %+v", r)
	}
}

// An edit that creates, renames or deletes a file is refused whole.
func TestWorkspaceEditRefusesFileOperations(t *testing.T) {
	t.Parallel()
	var e protocol.WorkspaceEdit
	if err := protocol.Unmarshal([]byte(`{"documentChanges":[{"kind":"rename","oldUri":"file:///a","newUri":"file:///b"}]}`), &e); err != nil {
		t.Fatal(err)
	}
	if _, err := workspaceEdit(e); !errors.Is(err, errFileOperations) {
		t.Fatalf("a rename: %v", err)
	}
}

// The actions keep their text after later messages on the connection:
// protocol v1.0.1 decodes a []CommandOrCodeAction result with strings
// that alias the read buffer, which the next message overwrites.
func TestCodeActionsOutliveTheNextMessage(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	n := 0
	fake.CodeActions = func(context.Context, *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
		n++
		if n > 1 {
			return []protocol.CommandOrCodeAction{&protocol.CodeAction{Title: "XXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXX", Kind: kindPointer("XXXXXXXX")}}, nil
		}
		return []protocol.CommandOrCodeAction{
			&protocol.CodeAction{Title: "Remove import", Kind: kindPointer(protocol.CodeActionKindQuickFix)},
			&protocol.Command{Title: "Run the fixer", Command: "lsptest.fix"},
		}, nil
	}
	service, fileURI := completing(t, fake)
	first, err := service.CodeActions(context.Background(), CodeActionQuery{URI: fileURI, Version: 1})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 { // more messages through the same connection
		if _, err := service.CodeActions(context.Background(), CodeActionQuery{URI: fileURI, Version: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if len(first) != 2 || first[0].Title != "Remove import" || first[0].Kind != "quickfix" ||
		first[1].Title != "Run the fixer" || first[1].Command.Command != "lsptest.fix" {
		t.Fatalf("the first answer changed under later messages: %+v, %+v", first[0], first[1])
	}
}

// The action kinds a query asks for go in the request's context, and are
// left out when it asks for none.
func TestCodeActionsOnlyKinds(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	var asked *protocol.CodeActionParams
	fake.CodeActions = func(_ context.Context, params *protocol.CodeActionParams) ([]protocol.CommandOrCodeAction, error) {
		asked = params
		return nil, nil
	}
	service, fileURI := completing(t, fake)
	if _, err := service.CodeActions(context.Background(), CodeActionQuery{URI: fileURI, Version: 1, Only: []string{"quickfix", "refactor.extract"}}); err != nil {
		t.Fatal(err)
	}
	if asked == nil || !reflect.DeepEqual(asked.Context.Only, []protocol.CodeActionKind{"quickfix", "refactor.extract"}) {
		t.Fatalf("only kinds = %+v", asked)
	}
	asked = nil
	if _, err := service.CodeActions(context.Background(), CodeActionQuery{URI: fileURI, Version: 1}); err != nil {
		t.Fatal(err)
	}
	if asked == nil || len(asked.Context.Only) != 0 {
		t.Fatalf("kinds asked for none: %+v", asked)
	}
}
