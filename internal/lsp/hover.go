package lsp

import (
	"context"
	"errors"
	"strings"

	"go.lsp.dev/protocol"

	"github.com/lunguini/penne/internal/lang"
)

// ErrHoverUnsupported is what a hover request returns from a server that
// offers none.
var ErrHoverUnsupported = errors.New("language server does not offer hover")

// Hover is the documentation under a position: markdown or plain text, as
// the server sent it.
type Hover struct {
	Kind  string // "markdown" or "plaintext"
	Value string
}

// Hover asks the server what is at q.At after q.Version of q.URI has
// synced; it answers nil, nil when there is nothing there.
func (s *Service) Hover(ctx context.Context, q PositionQuery) (*Hover, error) {
	answers, _, err := together(ctx, s, lang.Hover, func(ctx context.Context, s *Service) (*Hover, error) { return s.hoverOne(ctx, q) })
	if err != nil {
		return nil, err
	}
	return mergeHovers(answers), nil
}

func (s *Service) hoverOne(ctx context.Context, q PositionQuery) (*Hover, error) {
	c, err := s.whenSynced(ctx, q.URI, q.Version)
	if err != nil {
		return nil, err
	}
	if !c.hover {
		return nil, ErrHoverUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	result, err := c.server.Hover(ctx, &protocol.HoverParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: c.identifier(q.URI), Position: protocolPosition(q.At),
		},
	})
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, nil //nolint:nilnil // the contract: nothing is at the position
	}
	return hoverContent(result.Contents), nil
}

// hoverContent reads the shapes a server may send: markup (kind and value),
// a plain string, a string with a language (code, so fenced as markdown)
// and a list of the last two.
func hoverContent(contents protocol.HoverContents) *Hover {
	switch content := contents.(type) {
	case *protocol.MarkupContent:
		if content == nil {
			return nil
		}
		kind := string(content.Kind)
		if kind == "" {
			kind = "plaintext"
		}
		return &Hover{Kind: kind, Value: content.Value}
	case protocol.String:
		return &Hover{Kind: "plaintext", Value: string(content)}
	case *protocol.MarkedStringWithLanguage: //nolint:staticcheck // servers still send the older contents shape
		if content == nil {
			return nil
		}
		return &Hover{Kind: "markdown", Value: "```" + content.Language + "\n" + content.Value + "\n```"}
	case protocol.MarkedStringSlice:
		var parts []string
		kind := "plaintext"
		for _, marked := range content {
			switch marked := marked.(type) {
			case protocol.String:
				parts = append(parts, string(marked))
			case *protocol.MarkedStringWithLanguage: //nolint:staticcheck // servers still send the older contents shape
				if marked == nil {
					continue
				}
				kind = "markdown"
				parts = append(parts, "```"+marked.Language+"\n"+marked.Value+"\n```")
			}
		}
		if len(parts) == 0 {
			return nil
		}
		return &Hover{Kind: kind, Value: strings.Join(parts, "\n\n")}
	}
	return nil
}
