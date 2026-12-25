package lsp

import (
	"context"
	"errors"
	"strings"
	"unicode/utf16"

	"go.lsp.dev/protocol"

	"github.com/lunguini/penne/internal/lang"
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

// Parameter is one parameter of a signature: Label is its text, and
// Start and End its bytes in the signature's label (the [start, end)
// UTF-16 offsets a server gives, or where a label given as text first
// stands after the opening parenthesis; End 0: not in the label).
type Parameter struct {
	Label      string
	Start, End int
}

// SignatureHelp asks the server for the signature at q.At after q.Version
// of q.URI has synced; it answers nil, nil when the caret is in no call.
func (s *Service) SignatureHelp(ctx context.Context, q PositionQuery) (*SignatureHelp, error) {
	answers, _, err := together(ctx, s, lang.SignatureHelp, func(ctx context.Context, s *Service) (*SignatureHelp, error) { return s.signatureHelpOne(ctx, q) })
	if err != nil {
		return nil, err
	}
	for _, a := range answers {
		if a != nil && len(a.Signatures) > 0 {
			return a, nil
		}
	}
	if len(answers) == 1 {
		return answers[0], nil
	}
	return nil, nil //nolint:nilnil // the contract: the caret is in no call
}

func (s *Service) signatureHelpOne(ctx context.Context, q PositionQuery) (*SignatureHelp, error) {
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
			s.Parameters = append(s.Parameters, parameterOf(signature.Label, parameter.Label))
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

// parameterOf reads a parameter's label: the UTF-16 [start, end) offsets
// into the signature's label, or text, found in the label after its
// opening parenthesis (a parameter named as its function is not taken for
// the function's name).
func parameterOf(signature string, label protocol.ParameterInformationLabel) Parameter {
	switch label := label.(type) {
	case protocol.String:
		p := Parameter{Label: string(label)}
		from := max(strings.IndexByte(signature, '('), 0)
		if i := strings.Index(signature[from:], p.Label); p.Label != "" && i >= 0 {
			p.Start, p.End = from+i, from+i+len(p.Label)
		}
		return p
	case protocol.ParameterInformationLabelTuple:
		if start, end, ok := utf16Bytes(signature, label[0], label[1]); ok {
			return Parameter{Label: signature[start:end], Start: start, End: end}
		}
	}
	return Parameter{}
}

// utf16Bytes are the bytes of label that UTF-16 offsets [start, end)
// name, or false when they do not name whole characters of it.
func utf16Bytes(label string, start, end uint32) (from, to int, ok bool) {
	if start >= end {
		return 0, 0, false
	}
	from, to = -1, -1
	var units uint32
	for i, r := range label {
		if units == start {
			from = i
		}
		if units == end {
			to = i
		}
		units += uint32(utf16.RuneLen(r))
	}
	if units == end {
		to = len(label)
	}
	return from, to, from >= 0 && to >= 0
}
