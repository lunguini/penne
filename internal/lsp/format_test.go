package lsp

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"go.lsp.dev/protocol"

	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// A formatting request carries the document and the editor's options; the
// answer's edits convert to Penne's coordinates.
func TestFormattingRequestAndAnswer(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Formats = true
	var asked *protocol.DocumentFormattingParams
	fake.Formatting = func(_ context.Context, params *protocol.DocumentFormattingParams) ([]protocol.TextEdit, error) {
		asked = params
		return []protocol.TextEdit{
			{Range: protoRange(0, 0, 0, 1), NewText: "x"},
			{Range: protoRange(1, 2, 1, 4), NewText: "yz"},
		}, nil
	}
	service, fileURI := navigating(t, fake)

	var init protocol.InitializeParams
	decode(t, fake.WaitFor(t, "initialize", 1), &init)
	if caps := init.Capabilities.TextDocument.Formatting; caps == nil || caps.DynamicRegistration == nil || *caps.DynamicRegistration {
		t.Fatalf("formatting capabilities = %+v", caps)
	}

	got, err := service.Formatting(context.Background(), DocumentQuery{URI: fileURI, Version: 2, TabSize: 4, InsertSpaces: true})
	if err != nil {
		t.Fatal(err)
	}
	fake.WaitFor(t, "textDocument/formatting", 1)
	want := []TextEdit{
		{Range: Range{Start: Position{}, End: Position{Character: 1}}, NewText: "x"},
		{Range: Range{Start: Position{Line: 1, Character: 2}, End: Position{Line: 1, Character: 4}}, NewText: "yz"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Formatting = %+v, want %+v", got, want)
	}
	if asked == nil || string(asked.TextDocument.URI) != fileURI || asked.Options.TabSize != 4 || !asked.Options.InsertSpaces {
		t.Fatalf("formatting params = %+v", asked)
	}
	if asked.Options.TrimTrailingWhitespace != nil || asked.Options.InsertFinalNewline != nil || asked.Options.TrimFinalNewlines != nil {
		t.Fatalf("formatting options sent beyond the editor's = %+v", asked.Options)
	}
}

func TestFormattingUnsupported(t *testing.T) {
	t.Parallel()
	fake := lsptest.New() // no formatting offered
	service, fileURI := navigating(t, fake)
	if _, err := service.Formatting(context.Background(), DocumentQuery{URI: fileURI, Version: 2, TabSize: 4, InsertSpaces: true}); !errors.Is(err, ErrFormattingUnsupported) {
		t.Fatalf("Formatting error = %v", err)
	}
	if n := len(fake.Messages("textDocument/formatting")); n != 0 {
		t.Fatalf("unsupported request sent %d protocol messages", n)
	}
}
