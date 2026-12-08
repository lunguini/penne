package lsp

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"go.lsp.dev/protocol"

	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// A hover request carries the document position; a markup answer converts
// with its kind and value.
func TestHoverRequestAndAnswer(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Hovers = true
	at := protocol.Position{Line: 1, Character: 11}
	var asked *protocol.HoverParams
	fake.Hover = func(_ context.Context, params *protocol.HoverParams) (*protocol.Hover, error) {
		asked = params
		return &protocol.Hover{Contents: &protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: "name is a **string**"}}, nil
	}
	service, fileURI := navigating(t, fake)

	var init protocol.InitializeParams
	decode(t, fake.WaitFor(t, "initialize", 1), &init)
	if caps := init.Capabilities.TextDocument.Hover; caps == nil || caps.DynamicRegistration == nil || *caps.DynamicRegistration ||
		!reflect.DeepEqual(caps.ContentFormat, []protocol.MarkupKind{protocol.MarkupKindMarkdown, protocol.MarkupKindPlainText}) {
		t.Fatalf("hover capabilities = %+v", caps)
	}

	got, err := service.Hover(context.Background(), PositionQuery{URI: fileURI, Version: 2, At: Position{Line: 1, Character: 11}})
	if err != nil {
		t.Fatal(err)
	}
	fake.WaitFor(t, "textDocument/hover", 1)
	want := &Hover{Kind: "markdown", Value: "name is a **string**"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Hover = %+v, want %+v", got, want)
	}
	if asked == nil || asked.Position != at || string(asked.TextDocument.URI) != fileURI {
		t.Fatalf("hover params = %+v", asked)
	}
}

// The contents a server may send are read: markup, a plain string, a
// string in a language (code, so fenced) and a list of them.
func TestHoverContents(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		contents protocol.HoverContents
		want     *Hover
	}{
		{"markup", &protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: "**x**"}, &Hover{Kind: "markdown", Value: "**x**"}},
		{"plain text", protocol.String("plain"), &Hover{Kind: "plaintext", Value: "plain"}},
		{"code", &protocol.MarkedStringWithLanguage{Language: "go", Value: "f()"}, &Hover{Kind: "markdown", Value: "```go\nf()\n```"}}, //nolint:staticcheck // servers still send the older contents shape
		{"plain list", protocol.MarkedStringSlice{protocol.String("a"), protocol.String("b")}, &Hover{Kind: "plaintext", Value: "a\n\nb"}},
		{"mixed list", protocol.MarkedStringSlice{protocol.String("a"), &protocol.MarkedStringWithLanguage{Language: "go", Value: "b"}}, &Hover{Kind: "markdown", Value: "a\n\n```go\nb\n```"}}, //nolint:staticcheck // servers still send the older contents shape
		{"none", nil, nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := hoverContent(test.contents)
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("hoverContent = %+v, want %+v", got, test.want)
			}
		})
	}
}

// A server with nothing at the position answers null, which stays nil.
func TestHoverNothingThere(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Hovers = true
	fake.Hover = func(context.Context, *protocol.HoverParams) (*protocol.Hover, error) { return nil, nil } //nolint:nilnil // the contract: nothing is at the position
	service, fileURI := navigating(t, fake)
	got, err := service.Hover(context.Background(), PositionQuery{URI: fileURI, Version: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Fatalf("Hover = %+v, want nil", got)
	}
}

func TestHoverUnsupported(t *testing.T) {
	t.Parallel()
	fake := lsptest.New() // no hover offered
	service, fileURI := navigating(t, fake)
	if _, err := service.Hover(context.Background(), PositionQuery{URI: fileURI, Version: 2}); !errors.Is(err, ErrHoverUnsupported) {
		t.Fatalf("Hover error = %v", err)
	}
	if n := len(fake.Messages("textDocument/hover")); n != 0 {
		t.Fatalf("unsupported request sent %d protocol messages", n)
	}
}
