package app

import (
	"context"
	"strings"
	"unicode/utf8"

	"go.lsp.dev/protocol"

	"github.com/lunguini/penne/internal/buffer"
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
	service, u := svc.service, s.fileURI(f.path)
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
		return serverCompletionList(list, req.text), nil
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
	svc := s.servers.services[f.lang]
	if svc == nil || s.servers.docs[f.path].file != f {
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
// its UTF-16 positions to byte columns of text (the request's snapshot).
func serverCompletionList(list lsp.CompletionList, text buffer.Text) completionList {
	out := completionList{incomplete: list.Incomplete, items: make([]completionItem, 0, len(list.Items))}
	for _, item := range list.Items {
		edit := serverTextEdit(item.Edit, text)
		if item.Snippet {
			edit.text = snippetText(edit.text)
		}
		var extra []textEdit
		for _, e := range item.Extra {
			extra = append(extra, serverTextEdit(e, text))
		}
		out.items = append(out.items, completionItem{
			label:  item.Label,
			detail: item.Detail,
			doc:    item.Documentation,
			kind:   serverCompletionKind(item.Kind),
			filter: item.FilterText,
			sort:   item.SortText,
			edit:   edit,
			extra:  extra,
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

// snippetText is an LSP snippet as plain text: tab stops and variables
// without a default drop out, a placeholder becomes its default text, a
// choice its first option, and escapes their character.
func snippetText(snippet string) string {
	var b strings.Builder
	snippetInto(&b, snippet, 0, false)
	return b.String()
}

// snippetInto writes snippet from i to b, up to the "}" that ends a
// placeholder when nested; it returns the index after what it consumed.
func snippetInto(b *strings.Builder, snippet string, i int, nested bool) int {
	for i < len(snippet) {
		c := snippet[i]
		switch {
		case c == '\\' && i+1 < len(snippet) && strings.IndexByte(`$}\`, snippet[i+1]) >= 0:
			b.WriteByte(snippet[i+1])
			i += 2
		case c == '}' && nested:
			return i + 1
		case c == '$' && i+1 < len(snippet) && snippet[i+1] == '{':
			i = snippetPlaceholder(b, snippet, i+2)
		case c == '$' && i+1 < len(snippet) && isSnippetName(snippet[i+1]):
			i++ // $1 or $name: nothing to insert
			digits := isDigit(snippet[i])
			for i < len(snippet) && (isDigit(snippet[i]) || !digits && isSnippetName(snippet[i])) {
				i++
			}
		default:
			b.WriteByte(c)
			i++
		}
	}
	return i
}

// snippetPlaceholder writes what ${...} from i (after "${") reduces to:
// ${1}, ${1:default}, ${1|one,two|}, ${name:default} or a transform
// ${name/regex/format/}, which inserts nothing.
func snippetPlaceholder(b *strings.Builder, snippet string, i int) int {
	for i < len(snippet) && isSnippetName(snippet[i]) {
		i++
	}
	if i >= len(snippet) {
		return i
	}
	switch snippet[i] {
	case ':':
		return snippetInto(b, snippet, i+1, true)
	case '|':
		return snippetChoice(b, snippet, i+1)
	}
	// "}" or a transform: skip to the closing brace, escapes included.
	for i < len(snippet) && snippet[i] != '}' {
		if snippet[i] == '\\' {
			i++
		}
		i++
	}
	return min(i+1, len(snippet))
}

// snippetChoice writes a choice's first option and skips past its "|}".
func snippetChoice(b *strings.Builder, snippet string, i int) int {
	first := true
	for i < len(snippet) {
		c := snippet[i]
		switch {
		case c == '\\' && i+1 < len(snippet):
			if first {
				b.WriteByte(snippet[i+1])
			}
			i += 2
		case c == ',':
			first = false
			i++
		case c == '|' && i+1 < len(snippet) && snippet[i+1] == '}':
			return i + 2
		default:
			if first {
				b.WriteByte(c)
			}
			i++
		}
	}
	return i
}

func isSnippetName(c byte) bool {
	return c == '_' || isDigit(c) || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }
