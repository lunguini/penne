package lsp

import (
	"context"
	"errors"
	"testing"

	"go.lsp.dev/protocol"
	"go.lsp.dev/uri"

	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// A rename request carries the position and the new name; the answer's
// workspace edit converts; a server that offers none says so.
func TestRenameRequestAndAnswer(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Renames = true
	var asked *protocol.RenameParams
	fake.Rename = func(_ context.Context, params *protocol.RenameParams) (*protocol.WorkspaceEdit, error) {
		asked = params
		return &protocol.WorkspaceEdit{Changes: map[uri.URI][]protocol.TextEdit{
			params.TextDocument.URI: {{Range: protoRange(1, 6, 1, 14), NewText: params.NewName}},
		}}, nil
	}
	service, fileURI := navigating(t, fake)

	var init protocol.InitializeParams
	decode(t, fake.WaitFor(t, "initialize", 1), &init)
	if caps := init.Capabilities.TextDocument.Rename; caps == nil || caps.DynamicRegistration == nil || *caps.DynamicRegistration {
		t.Fatalf("rename capabilities = %+v", caps)
	}
	got, err := service.Rename(context.Background(), RenameQuery{PositionQuery: PositionQuery{URI: fileURI, Version: 2, At: Position{Line: 4, Character: 8}}, NewName: "Hello"})
	if err != nil {
		t.Fatal(err)
	}
	fake.WaitFor(t, "textDocument/rename", 1)
	if asked == nil || asked.NewName != "Hello" || asked.Position != (protocol.Position{Line: 4, Character: 8}) {
		t.Fatalf("rename params = %+v", asked)
	}
	if len(got.Files) != 1 || got.Files[0].URI != fileURI || len(got.Files[0].Edits) != 1 || got.Files[0].Edits[0].Range != (Range{Start: Position{Line: 1, Character: 6}, End: Position{Line: 1, Character: 14}}) {
		t.Fatalf("rename edit = %+v", got)
	}
}

func TestRenameUnsupported(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	service, fileURI := navigating(t, fake)
	_, err := service.Rename(context.Background(), RenameQuery{PositionQuery: PositionQuery{URI: fileURI, Version: 2}, NewName: "x"})
	if !errors.Is(err, ErrRenameUnsupported) {
		t.Fatalf("rename without the offer = %v", err)
	}
	if n := len(fake.Messages("textDocument/rename")); n != 0 {
		t.Fatalf("unsupported request sent %d times", n)
	}
}
