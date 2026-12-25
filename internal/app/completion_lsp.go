package app

import (
	"context"
	"image/color"
	"strings"
	"unicode/utf8"

	"go.lsp.dev/protocol"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/extension"
	"github.com/lunguini/penne/internal/lsp"
)

// serverCompletion is the completion source of f's language server: ok
// only while that server is running, has f open and offers completion. It
// hands the server f's latest text first, so a request built after it
// carries f.lspVersion for req.text; the source waits (off the loop) for
// the server to have that version before it asks.
func (s *State) serverCompletion(f *openFile) (completionSource, bool) {
	svc := s.completingService(f)
	if svc == nil {
		return nil, false
	}
	s.syncLanguageText(svc, f)
	service, u, unit := svc.service, s.fileURI(f.path), s.indentOf(f)
	return func(ctx context.Context, req completionRequest) (completionList, error) {
		q := lsp.CompletionQuery{
			URI:       u,
			Version:   req.version,
			At:        lsp.TextPosition(req.text, req.pos),
			WordStart: lsp.TextPosition(req.text, completionWordStart(req.text, req.pos)),
		}
		if req.trigger != 0 && !req.manual {
			q.Trigger = string(req.trigger)
		}
		list, err := service.Completion(ctx, q)
		if err != nil {
			return completionList{}, err
		}
		return serverCompletionList(service, list, req.text, unit), nil
	}, true
}

// serverTriggers is the characters f's language server says start a
// completion (nil without one that completes).
func (s *State) serverTriggers(f *openFile) []rune {
	svc := s.completingService(f)
	if svc == nil {
		return nil
	}
	triggers, _ := svc.service.CompletionTriggers()
	out := make([]rune, 0, len(triggers))
	for _, t := range triggers {
		if r, size := utf8.DecodeRuneInString(t); r != utf8.RuneError && size == len(t) {
			out = append(out, r)
		}
	}
	return out
}

// completingService is f's language service when it has f open and its
// server is up and offers completion.
func (s *State) completingService(f *openFile) *languageService {
	if f == nil || f.lang == "" {
		return nil
	}
	svc := s.servingService(f)
	if svc == nil {
		return nil
	}
	if _, ok := svc.service.CompletionTriggers(); !ok {
		return nil
	}
	return svc
}

// completionWordStart is where the word being typed at pos starts
// (wordStart on its line).
func completionWordStart(text buffer.Text, pos buffer.Pos) buffer.Pos {
	if pos.Line < 0 || pos.Line >= text.Lines() {
		return pos
	}
	line := text.Line(pos.Line)
	return buffer.Pos{Line: pos.Line, Col: wordStart(line, min(max(pos.Col, 0), len(line)))}
}

// serverCompletionList converts a server's answer to the contract's items,
// its UTF-16 positions to byte columns of text (the request's snapshot);
// a snippet's levels are unit, and an item's details resolve through service.
func serverCompletionList(service *lsp.Service, list lsp.CompletionList, text buffer.Text, unit string) completionList {
	out := completionList{incomplete: list.Incomplete, items: make([]completionItem, 0, len(list.Items))}
	for i := range list.Items {
		item := &list.Items[i]
		edit := serverTextEdit(item.Edit, text)
		var stops []tabStop
		if item.Snippet {
			edit.text, stops = parseSnippet(indentSnippet(edit.text, text, edit.from, unit))
		}
		var extra []textEdit
		for _, e := range item.Extra {
			extra = append(extra, serverTextEdit(e, text))
		}
		kind := serverCompletionKind(item.Kind)
		var swatch color.NRGBA
		if item.Kind == protocol.CompletionItemKindColor && strings.HasPrefix(item.Documentation, "#") {
			if c, ok := extension.ParseColor(item.Documentation); ok {
				kind, swatch = kindColor, c
			}
		}
		out.items = append(out.items, completionItem{
			label:     item.Label,
			detail:    item.Detail,
			doc:       item.Documentation,
			md:        item.DocMarkdown,
			kind:      kind,
			swatch:    swatch,
			filter:    item.FilterText,
			sort:      item.SortText,
			edit:      edit,
			extra:     extra,
			stops:     stops,
			preselect: item.Preselect,
			again:     item.Again,
			server:    true,
			resolve: func(ctx context.Context) (completionInfo, error) {
				r, err := service.ResolveCompletion(ctx, *item)
				info := completionInfo{detail: r.Detail, doc: r.Documentation, md: r.DocMarkdown}
				if len(item.Extra) == 0 {
					for _, e := range r.Extra {
						info.extra = append(info.extra, serverTextEdit(e, text))
					}
				}
				return info, err
			},
		})
	}
	return out
}

func serverTextEdit(e lsp.TextEdit, text buffer.Text) textEdit {
	return textEdit{from: lsp.TextPos(text, e.Range.Start), to: lsp.TextPos(text, e.Range.End), text: e.NewText}
}

// serverCompletionKind is the contract's kind for an LSP item kind.
func serverCompletionKind(kind protocol.CompletionItemKind) completionKind {
	switch kind {
	case protocol.CompletionItemKindFunction, protocol.CompletionItemKindConstructor:
		return kindFunction
	case protocol.CompletionItemKindMethod:
		return kindMethod
	case protocol.CompletionItemKindVariable:
		return kindVariable
	case protocol.CompletionItemKindField, protocol.CompletionItemKindProperty:
		return kindField
	case protocol.CompletionItemKindConstant, protocol.CompletionItemKindEnumMember:
		return kindConstant
	case protocol.CompletionItemKindClass, protocol.CompletionItemKindStruct, protocol.CompletionItemKindInterface,
		protocol.CompletionItemKindEnum, protocol.CompletionItemKindTypeParameter:
		return kindType
	case protocol.CompletionItemKindModule:
		return kindModule
	case protocol.CompletionItemKindKeyword:
		return kindKeyword
	case protocol.CompletionItemKindSnippet:
		return kindSnippet
	case protocol.CompletionItemKindFile, protocol.CompletionItemKindFolder:
		return kindFile
	}
	return kindText
}
