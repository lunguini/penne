package lsp

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"go.lsp.dev/protocol"

	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// A signature-help request carries the document position and the invoked
// context; the answer's signatures convert, with parameter labels resolved
// from their offsets.
func TestSignatureHelpRequestAndAnswer(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.SignatureHelps = true
	at := protocol.Position{Line: 1, Character: 11}
	var asked *protocol.SignatureHelpParams
	fake.SignatureHelp = func(_ context.Context, params *protocol.SignatureHelpParams) (*protocol.SignatureHelp, error) {
		asked = params
		active, parameter := uint32(0), uint32(1)
		help := &protocol.SignatureHelp{
			Signatures: []protocol.SignatureInformation{
				{
					Label:         "func f(a int, b string) error",
					Documentation: &protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: "does f"},
					Parameters: []protocol.ParameterInformation{
						{Label: protocol.ParameterInformationLabelTuple{7, 8}, Documentation: protocol.String("the int")},
						{Label: protocol.String("b string")},
					},
				},
				{Label: "func f()"},
			},
		}
		help.ActiveSignature = &active
		help.ActiveParameter = protocol.NewNullable(parameter)
		return help, nil
	}
	service, fileURI := navigating(t, fake)

	var init protocol.InitializeParams
	decode(t, fake.WaitFor(t, "initialize", 1), &init)
	caps := init.Capabilities.TextDocument.SignatureHelp
	if caps == nil || caps.DynamicRegistration == nil || *caps.DynamicRegistration || caps.ContextSupport == nil || !*caps.ContextSupport ||
		caps.SignatureInformation == nil || caps.SignatureInformation.ParameterInformation == nil || caps.SignatureInformation.ParameterInformation.LabelOffsetSupport == nil ||
		!*caps.SignatureInformation.ParameterInformation.LabelOffsetSupport ||
		!reflect.DeepEqual(caps.SignatureInformation.DocumentationFormat, []protocol.MarkupKind{protocol.MarkupKindMarkdown, protocol.MarkupKindPlainText}) {
		t.Fatalf("signature help capabilities = %+v", caps)
	}

	got, err := service.SignatureHelp(context.Background(), PositionQuery{URI: fileURI, Version: 2, At: Position{Line: 1, Character: 11}})
	if err != nil {
		t.Fatal(err)
	}
	fake.WaitFor(t, "textDocument/signatureHelp", 1)
	want := &SignatureHelp{
		Signatures: []Signature{
			{Label: "func f(a int, b string) error", Parameters: []Parameter{{Label: "a", Start: 7, End: 8}, {Label: "b string", Start: 14, End: 22}}, Documentation: "does f"},
			{Label: "func f()"},
		},
		ActiveSignature: 0,
		ActiveParameter: 1,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SignatureHelp = %+v, want %+v", got, want)
	}
	if asked == nil || asked.Position != at || string(asked.TextDocument.URI) != fileURI || asked.Context.TriggerKind != protocol.SignatureHelpTriggerKindInvoked {
		t.Fatalf("signature help params = %+v", asked)
	}
}

// A server that names no active signature leaves -1 (the first is taken);
// one that puts activeParameter on the signature itself is heard.
func TestSignatureHelpDefaults(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.SignatureHelps = true
	fake.SignatureHelp = func(context.Context, *protocol.SignatureHelpParams) (*protocol.SignatureHelp, error) {
		return &protocol.SignatureHelp{Signatures: []protocol.SignatureInformation{{Label: "f(a)", ActiveParameter: protocol.NewNullable(uint32(0))}}}, nil
	}
	service, fileURI := navigating(t, fake)
	got, err := service.SignatureHelp(context.Background(), PositionQuery{URI: fileURI, Version: 2})
	if err != nil {
		t.Fatal(err)
	}
	want := &SignatureHelp{Signatures: []Signature{{Label: "f(a)"}}, ActiveSignature: -1, ActiveParameter: 0}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SignatureHelp = %+v, want %+v", got, want)
	}
}

// A caret in no call answers null, which stays nil.
func TestSignatureHelpNothingThere(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.SignatureHelps = true
	fake.SignatureHelp = func(context.Context, *protocol.SignatureHelpParams) (*protocol.SignatureHelp, error) { return nil, nil } //nolint:nilnil // the contract: the caret is in no call
	service, fileURI := navigating(t, fake)
	got, err := service.SignatureHelp(context.Background(), PositionQuery{URI: fileURI, Version: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Fatalf("SignatureHelp = %+v, want nil", got)
	}
}

// An active signature outside the signatures names none: the first is
// taken.
func TestSignatureHelpActiveSignatureOutOfRange(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.SignatureHelps = true
	fake.SignatureHelp = func(context.Context, *protocol.SignatureHelpParams) (*protocol.SignatureHelp, error) {
		active := uint32(3)
		return &protocol.SignatureHelp{Signatures: []protocol.SignatureInformation{{Label: "f()"}}, ActiveSignature: &active}, nil
	}
	service, fileURI := navigating(t, fake)
	got, err := service.SignatureHelp(context.Background(), PositionQuery{URI: fileURI, Version: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got.ActiveSignature != -1 {
		t.Fatalf("ActiveSignature = %d, want -1", got.ActiveSignature)
	}
}

// Parameter labels are the text a server sends, found after the
// signature's parenthesis, or the UTF-16 [start, end) offsets it gives
// into the signature's label; offsets that name no whole characters of it
// give none.
func TestParameterOf(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		signature string
		label     protocol.ParameterInformationLabel
		want      Parameter
	}{
		{"text", "func f(a int)", protocol.String("a"), Parameter{Label: "a", Start: 7, End: 8}},
		{"text named as the function", "func a(a int)", protocol.String("a"), Parameter{Label: "a", Start: 7, End: 8}},
		{"text not in the label", "func f(a int)", protocol.String("z"), Parameter{Label: "z"}},
		{"offsets", "func f(a int)", protocol.ParameterInformationLabelTuple{7, 8}, Parameter{Label: "a", Start: 7, End: 8}},
		{"offsets to the end", "f(a)", protocol.ParameterInformationLabelTuple{2, 4}, Parameter{Label: "a)", Start: 2, End: 4}},
		{"past the end", "func f(a int)", protocol.ParameterInformationLabelTuple{7, 100}, Parameter{}},
		{"empty range", "func f(a int)", protocol.ParameterInformationLabelTuple{8, 8}, Parameter{}},
		{"reversed", "func f(a int)", protocol.ParameterInformationLabelTuple{8, 7}, Parameter{}},
		{"wide character", "f(😀 int)", protocol.ParameterInformationLabelTuple{2, 4}, Parameter{Label: "😀", Start: 2, End: 6}},
		{"split surrogate", "f(😀 int)", protocol.ParameterInformationLabelTuple{2, 3}, Parameter{}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := parameterOf(test.signature, test.label); got != test.want {
				t.Fatalf("parameterOf = %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestSignatureHelpUnsupported(t *testing.T) {
	t.Parallel()
	fake := lsptest.New() // no signature help offered
	service, fileURI := navigating(t, fake)
	if _, err := service.SignatureHelp(context.Background(), PositionQuery{URI: fileURI, Version: 2}); !errors.Is(err, ErrSignatureHelpUnsupported) {
		t.Fatalf("SignatureHelp error = %v", err)
	}
	if n := len(fake.Messages("textDocument/signatureHelp")); n != 0 {
		t.Fatalf("unsupported request sent %d protocol messages", n)
	}
}
