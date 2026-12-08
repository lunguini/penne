package lsp

import (
	"context"
	"errors"
	"unicode/utf16"

	"go.lsp.dev/protocol"
)

// ErrSignatureHelpUnsupported is what a signature-help request returns from
// a server that offers none.
var ErrSignatureHelpUnsupported = errors.New("language server does not offer signature help")

// SignatureHelp is the call the caret is in: its candidate signatures and
// which one is active.
type SignatureHelp struct {
	Signatures      []Signature
	ActiveSignature int // index into Signatures; -1 when the server names none (then the first is taken)
	ActiveParameter int // index into the active signature's Parameters; -1 when none
}

// Signature is one overload as the server shows it.
type Signature struct {
	Label         string // the whole signature, e.g. "func Printf(w io.Writer, format string, a ...any) (n int, err error)"
	Parameters    []Parameter
	Documentation string // markdown or plain text ("" none)
}

// Parameter is one parameter of a signature: Label is its text in the
// signature (the [start, end) offsets a server gives into the label, which
// are UTF-16 code units, are resolved to a Go substring; a label given as
// text is kept).
type Parameter struct {
	Label string
}

// SignatureHelp asks the server for the signature at q.At after q.Version
// of q.URI has synced; it answers nil, nil when the caret is in no call.
func (s *Service) SignatureHelp(ctx context.Context, q PositionQuery) (*SignatureHelp, error) {
	c, err := s.whenSynced(ctx, q.URI, q.Version)
	if err != nil {
		return nil, err
	}
	if !c.signatureHelp {
		return nil, ErrSignatureHelpUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	result, err := c.server.SignatureHelp(ctx, &protocol.SignatureHelpParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: c.identifier(q.URI), Position: protocolPosition(q.At),
		},
		Context: protocol.SignatureHelpContext{TriggerKind: protocol.SignatureHelpTriggerKindInvoked},
	})
	if err != nil {
		return nil, err
	}
	return signatureHelpResult(result), nil
}

func signatureHelpResult(result *protocol.SignatureHelp) *SignatureHelp {
	if result == nil {
		return nil
	}
	out := &SignatureHelp{ActiveSignature: -1, ActiveParameter: -1}
	for _, signature := range result.Signatures {
		s := Signature{Label: signature.Label, Documentation: diagnosticMessage(signature.Documentation)}
		for _, parameter := range signature.Parameters {
			s.Parameters = append(s.Parameters, Parameter{Label: parameterLabel(signature.Label, parameter.Label)})
		}
		out.Signatures = append(out.Signatures, s)
	}
	if result.ActiveSignature != nil {
		out.ActiveSignature = int(*result.ActiveSignature)
	}
	if out.ActiveSignature >= len(out.Signatures) {
		out.ActiveSignature = -1 // outside the signatures: none is named
	}
	active := 0
	if out.ActiveSignature > 0 {
		active = out.ActiveSignature
	}
	if len(out.Signatures) == 0 {
		return out
	}
	// Since 3.16 a signature's own activeParameter replaces the help's.
	if parameter, ok := result.Signatures[active].ActiveParameter.Get(); ok {
		out.ActiveParameter = int(parameter)
	} else if parameter, ok := result.ActiveParameter.Get(); ok {
		out.ActiveParameter = int(parameter)
	}
	return out
}

// parameterLabel reads a parameter's label: text as it is, or the UTF-16
// [start, end) offsets into the signature's label as the text they name.
func parameterLabel(signature string, label protocol.ParameterInformationLabel) string {
	switch label := label.(type) {
	case protocol.String:
		return string(label)
	case protocol.ParameterInformationLabelTuple:
		return utf16Substring(signature, label[0], label[1])
	}
	return ""
}

// utf16Substring is label[start:end) in UTF-16 code units, or "" when the
// offsets do not name whole characters of it.
func utf16Substring(label string, start, end uint32) string {
	if start >= end {
		return ""
	}
	units := utf16.Encode([]rune(label))
	if end > uint32(len(units)) {
		return ""
	}
	if isLowSurrogate(units[start]) || end < uint32(len(units)) && isLowSurrogate(units[end]) {
		return ""
	}
	return string(utf16.Decode(units[start:end]))
}

func isLowSurrogate(unit uint16) bool { return unit >= 0xdc00 && unit <= 0xdfff }
