package lsp

import (
	"context"
	"strings"

	"go.lsp.dev/protocol"

	"github.com/lunguini/penne/internal/lang"
)

// InlayHintKind is what a hint says: a type, a parameter's name, or
// something else (0).
type InlayHintKind uint8

const (
	InlayType      InlayHintKind = InlayHintKind(protocol.InlayHintKindType)
	InlayParameter InlayHintKind = InlayHintKind(protocol.InlayHintKindParameter)
)

// InlayHint is text a server would show in the code without it being part
// of it: a variable's type after its name, a parameter's name before an
// argument. At is where it goes; padding asks for a space before or after
// it.
type InlayHint struct {
	At           Position
	Label        string
	Kind         InlayHintKind
	Tooltip      string
	PaddingLeft  bool
	PaddingRight bool
}

// RangeQuery asks about a range of a document version the server has
// already synced.
type RangeQuery struct {
	URI     string
	Version int32
	Range   Range
}

// InlayHints asks for the hints in q.Range after q.Version of q.URI has
// synced.
func (s *Service) InlayHints(ctx context.Context, q RangeQuery) ([]InlayHint, error) {
	return joined(ctx, s, lang.InlayHints, func(h InlayHint) InlayHint { return h }, func(ctx context.Context, s *Service) ([]InlayHint, error) { return s.inlayHintsOne(ctx, q) })
}

func (s *Service) inlayHintsOne(ctx context.Context, q RangeQuery) ([]InlayHint, error) {
	c, err := s.whenSynced(ctx, q.URI, q.Version)
	if err != nil {
		return nil, err
	}
	if !c.inlayHints {
		return nil, ErrInlayHintsUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	hints, err := callCopied[[]protocol.InlayHint](ctx, c, protocol.MethodTextDocumentInlayHint, &protocol.InlayHintParams{
		TextDocument: c.identifier(q.URI), Range: protocolRange(q.Range),
	})
	if err != nil {
		return nil, err
	}
	out := make([]InlayHint, 0, len(hints))
	for _, h := range hints {
		hint := InlayHint{
			At: Position{Line: h.Position.Line, Character: h.Position.Character}, Kind: InlayHintKind(h.Kind),
			Tooltip: diagnosticMessage(h.Tooltip), PaddingLeft: h.PaddingLeft != nil && *h.PaddingLeft, PaddingRight: h.PaddingRight != nil && *h.PaddingRight,
		}
		switch label := h.Label.(type) {
		case protocol.String:
			hint.Label = string(label)
		case protocol.InlayHintLabelPartSlice:
			var b strings.Builder
			for _, part := range label {
				b.WriteString(part.Value)
			}
			hint.Label = b.String()
		}
		if hint.Label = strings.TrimSpace(strings.ReplaceAll(hint.Label, "\n", " ")); hint.Label != "" {
			out = append(out, hint)
		}
	}
	return out, nil
}

// InlayHintRefresh is the server saying its hints changed (a dependency
// was built, settings changed): the app asks again.
func (c *client) InlayHintRefresh(context.Context) error {
	if c.onInlayRefresh != nil {
		c.onInlayRefresh()
	}
	return nil
}
