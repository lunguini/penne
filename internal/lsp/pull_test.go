package lsp

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/testwait"
)

// A server that gives diagnostics when asked is asked after each change,
// and its answer arrives as a publish for the version asked about; its
// workspace report names files no editor has open.
func TestPullDiagnostics(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Diagnostics = func(string, int32) []protocol.Diagnostic { return nil } // it publishes none itself
	fake.DocumentDiagnostics = func(_ context.Context, params *protocol.DocumentDiagnosticParams) ([]protocol.Diagnostic, error) {
		return []protocol.Diagnostic{{Range: protoRange(1, 4, 1, 8), Severity: protocol.DiagnosticSeverityWarning, Message: protocol.String("pulled"), Source: protocol.NewOptional("pull")}}, nil
	}
	other := string(uri.File(filepath.Join(t.TempDir(), "other.go")))
	fake.WorkspaceDiagnostics = func(context.Context) (map[string][]protocol.Diagnostic, error) {
		return map[string][]protocol.Diagnostic{other: {{Range: protoRange(3, 0, 3, 2), Severity: protocol.DiagnosticSeverityError, Message: protocol.String("elsewhere")}}}, nil
	}
	service, _, events := startService(t, fake)
	fileURI := string(uri.File(filepath.Join(service.root, "main.go")))
	service.Sync(fileURI, "go", buffer.New([]string{"package p", "var name = 1"}), 1)

	var init protocol.InitializeParams
	decode(t, fake.WaitFor(t, "initialize", 1), &init)
	if init.Capabilities.TextDocument.Diagnostic == nil {
		t.Fatal("Penne does not say it asks for diagnostics")
	}
	got := waitEvent(t, events, EventDiagnostics).Diagnostics
	for len(got.Items) == 0 { // its own (empty) publish may come first
		got = waitEvent(t, events, EventDiagnostics).Diagnostics
	}
	if got.URI != fileURI || got.Version == nil || *got.Version != 1 || len(got.Items) != 1 || got.Items[0].Message != "pulled" || got.Items[0].Source != "pull" {
		t.Fatalf("the pulled diagnostics = %+v", got)
	}
	service.Sync(fileURI, "go", buffer.New([]string{"package p", "var name = 2"}), 2)
	for {
		got = waitEvent(t, events, EventDiagnostics).Diagnostics
		if got.Version != nil && *got.Version == 2 && len(got.Items) == 1 {
			break
		}
	}

	all, err := service.WorkspaceDiagnostics(context.Background())
	if err != nil || len(all) != 1 || all[0].URI != other || all[0].Version != nil || all[0].Items[0].Message != "elsewhere" || all[0].Items[0].Severity != SeverityError {
		t.Fatalf("workspace diagnostics = %+v, %v", all, err)
	}
	if !service.WorkspaceDiagnosticsServed() {
		t.Fatal("the server offers workspace pulls")
	}
}

// A server that offers no pulls is never asked.
func TestPullDiagnosticsUnsupported(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	service, _ := navigating(t, fake)
	if _, err := service.WorkspaceDiagnostics(context.Background()); !errors.Is(err, ErrWorkspaceDiagnosticsUnsupported) {
		t.Fatalf("workspace diagnostics = %v", err)
	}
	if service.WorkspaceDiagnosticsServed() {
		t.Fatal("served by a server that does not offer them")
	}
	fake.WaitFor(t, "textDocument/didOpen", 1)
	if n := len(fake.Messages(protocol.MethodTextDocumentDiagnostic)); n != 0 {
		t.Fatalf("asked %d times", n)
	}
}

// Typing on ends the question about the text before: a slow server is not
// left with one for every key.
func TestPullOfAnOlderTextIsEnded(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	ended := make(chan struct{}, 1)
	fake.DocumentDiagnostics = func(ctx context.Context, _ *protocol.DocumentDiagnosticParams) ([]protocol.Diagnostic, error) {
		if len(fake.Messages(protocol.MethodTextDocumentDidChange)) > 0 {
			return nil, nil
		}
		<-ctx.Done()
		ended <- struct{}{}
		return nil, ctx.Err()
	}
	s, _ := running(t, Server{Command: "lint"}, fake)
	s.Sync(tsURI, "typescript", buffer.FromString("one\n"), 1)
	fake.WaitFor(t, protocol.MethodTextDocumentDiagnostic, 1)
	s.Sync(tsURI, "typescript", buffer.FromString("two\n"), 2)
	testwait.Recv(t, ended, "the end of the first question")
}
