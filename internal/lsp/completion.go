package lsp

import (
	"context"
	"errors"
	"slices"

	"go.lsp.dev/protocol"

	"github.com/lunguini/penne/internal/lang"
)

// ErrCompletionUnsupported is what a completion request returns from a
// server that does not offer completion.
var ErrCompletionUnsupported = errors.New("language server does not offer completion")

// CompletionQuery is what a completion request asks: the document at the
// version the server must have synced first, the cursor, where the word
// being typed starts (what an item without its own edit replaces), and the
// trigger character typed ("" when invoked by hand or by a letter).
type CompletionQuery struct {
	URI       string
	Version   int32
	At        Position
	WordStart Position
	Trigger   string
}

// TextEdit replaces Range with NewText, in LSP coordinates.
type TextEdit struct {
	Range   Range
	NewText string
}

// CompletionItem is one suggestion, in LSP coordinates. Edit is what
// choosing it does (the server's text edit, else its insert text or label
// over the word being typed); Snippet says Edit.NewText is in snippet
// syntax. Extra are its additional edits (an import, say).
type CompletionItem struct {
	Label         string
	Kind          protocol.CompletionItemKind
	Detail        string
	Documentation string // plain text or Markdown, as the server sent it
	DocMarkdown   bool   // Documentation is Markdown
	Preselect     bool   // the server says to select it when shown
	FilterText    string
	SortText      string
	Edit          TextEdit
	Snippet       bool
	Extra         []TextEdit
	Again         bool // once chosen, more is to be asked for

	raw    *protocol.CompletionItem // as sent, for completionItem/resolve
	origin *Service                 // whose item it is, when two answered (beside.go)
}

// CompletionList is a server's answer; Incomplete: typing on may give
// other items, so it should be asked again.
type CompletionList struct {
	Items      []CompletionItem
	Incomplete bool
}

// CompletionTriggers is whether the running server offers completion, and
// the characters it says start one. False while no server is ready.
func (s *Service) CompletionTriggers() ([]string, bool) {
	var out []string
	offered := false
	for _, one := range s.each(lang.Completion) {
		triggers, ok := one.triggers()
		offered = offered || ok
		for _, t := range triggers {
			if !slices.Contains(out, t) {
				out = append(out, t)
			}
		}
	}
	return out, offered
}

// triggers is CompletionTriggers of s's server alone.
func (s *Service) triggers() ([]string, bool) {
	s.mu.Lock()
	c := s.client
	s.mu.Unlock()
	if c == nil || !c.completion {
		return nil, false
	}
	return append([]string(nil), c.triggers...), true
}

// Completion asks the server for completions at q.At, after it has synced
// q.Version of the document. It waits for the sync, and for a server that
// is starting, until ctx is done; cancelling ctx cancels the request.
func (s *Service) Completion(ctx context.Context, q CompletionQuery) (CompletionList, error) {
	several := len(s.companions()) > 0
	answers, refused, err := together(ctx, s, lang.Completion, func(ctx context.Context, s *Service) (CompletionList, error) {
		if triggers, _ := s.triggers(); several && q.Trigger != "" && !slices.Contains(triggers, q.Trigger) {
			return CompletionList{}, nil // it starts one on other characters
		}
		list, err := s.completionOne(ctx, q)
		if !several {
			return list, err
		}
		for i := range list.Items {
			list.Items[i].origin = s
		}
		return list, err
	})
	if err != nil {
		return CompletionList{}, err
	}
	if len(answers) == 1 && refused == nil {
		return answers[0], nil
	}
	out := mergeCompletions(answers)
	if len(out.Items) == 0 && refused != nil {
		return CompletionList{}, refused
	}
	return out, nil
}

func (s *Service) completionOne(ctx context.Context, q CompletionQuery) (CompletionList, error) {
	c, err := s.whenSynced(ctx, q.URI, q.Version)
	if err != nil {
		return CompletionList{}, err
	}
	return c.completionRequest(ctx, q)
}

// completionRequest sends one completion request and converts its answer.
func (c *client) completionRequest(ctx context.Context, q CompletionQuery) (CompletionList, error) {
	if !c.completion {
		return CompletionList{}, ErrCompletionUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	params := &protocol.CompletionParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{TextDocument: c.identifier(q.URI), Position: protocolPosition(q.At)},
		Context:                    protocol.CompletionContext{TriggerKind: protocol.CompletionTriggerKindInvoked},
	}
	if q.Trigger != "" {
		trigger := q.Trigger
		params.Context = protocol.CompletionContext{TriggerKind: protocol.CompletionTriggerKindTriggerCharacter, TriggerCharacter: &trigger}
	}
	result, err := c.server.Completion(ctx, params)
	if err != nil {
		return CompletionList{}, err
	}
	return completionList(result, q), nil
}

// completionList converts either answer shape: a list (with its item
// defaults) or a bare array of items.
func completionList(result protocol.CompletionResult, q CompletionQuery) CompletionList {
	word := Range{Start: q.WordStart, End: q.At}
	switch r := result.(type) {
	case *protocol.CompletionList:
		if r == nil {
			return CompletionList{}
		}
		format := protocol.InsertTextFormatPlainText
		if r.ItemDefaults != nil {
			word = defaultEditRange(r.ItemDefaults.EditRange, word)
			if r.ItemDefaults.InsertTextFormat != 0 {
				format = r.ItemDefaults.InsertTextFormat
			}
		}
		return CompletionList{Items: completionItems(r.Items, word, format), Incomplete: r.IsIncomplete}
	case protocol.CompletionItemSlice:
		return CompletionList{Items: completionItems(r, word, protocol.InsertTextFormatPlainText)}
	}
	return CompletionList{}
}

// defaultEditRange is a list's default edit range (the insert range of an
// insert-or-replace pair), else word.
func defaultEditRange(value protocol.CompletionItemDefaultsEditRange, word Range) Range {
	switch r := value.(type) {
	case *protocol.Range:
		if r != nil {
			return rangeFrom(*r)
		}
	case *protocol.EditRangeWithInsertReplace:
		if r != nil {
			return rangeFrom(r.Insert)
		}
	}
	return word
}

// commandSuggest is the command, VS Code's, by which an item asks for more.
const commandSuggest = "editor.action.triggerSuggest"

func completionItems(items []protocol.CompletionItem, word Range, format protocol.InsertTextFormat) []CompletionItem {
	out := make([]CompletionItem, 0, len(items))
	for i := range items {
		item := &items[i]
		detail, _ := item.Detail.Get()
		filter, _ := item.FilterText.Get()
		sortText, _ := item.SortText.Get()
		itemFormat := format
		if item.InsertTextFormat != 0 {
			itemFormat = item.InsertTextFormat
		}
		preselect, _ := item.Preselect.Get()
		out = append(out, CompletionItem{
			Label:         item.Label,
			Kind:          item.Kind,
			Detail:        detail,
			Documentation: diagnosticMessage(item.Documentation),
			DocMarkdown:   markdownDoc(item.Documentation),
			Preselect:     preselect,
			FilterText:    filter,
			SortText:      sortText,
			Edit:          itemEdit(*item, word),
			Snippet:       itemFormat == protocol.InsertTextFormatSnippet,
			Extra:         textEdits(item.AdditionalTextEdits),
			Again:         item.Command.Command == commandSuggest,
			raw:           item,
		})
	}
	return out
}

// itemEdit is what choosing item does: its text edit (the insert range of
// an insert-or-replace edit), else its insert text, else its label, over
// word.
func itemEdit(item protocol.CompletionItem, word Range) TextEdit {
	switch e := item.TextEdit.(type) {
	case *protocol.TextEdit:
		if e != nil {
			return TextEdit{Range: rangeFrom(e.Range), NewText: e.NewText}
		}
	case *protocol.InsertReplaceEdit:
		if e != nil {
			return TextEdit{Range: rangeFrom(e.Insert), NewText: e.NewText}
		}
	}
	text := item.Label
	if insert, ok := item.TextEditText.Get(); ok {
		text = insert // the text for a list's default edit range
	} else if insert, ok := item.InsertText.Get(); ok {
		text = insert
	}
	return TextEdit{Range: word, NewText: text}
}

func textEdits(edits []protocol.TextEdit) []TextEdit {
	if len(edits) == 0 {
		return nil
	}
	out := make([]TextEdit, len(edits))
	for i, e := range edits {
		out[i] = TextEdit{Range: rangeFrom(e.Range), NewText: e.NewText}
	}
	return out
}

// completionCapabilities is what Penne tells a server about completion:
// snippets (a function's call with its stops), documentation as plain text or Markdown, and
// the list defaults it reads.
func completionCapabilities() *protocol.CompletionClientCapabilities {
	return &protocol.CompletionClientCapabilities{
		DynamicRegistration: boolPointer(false),
		CompletionItem: &protocol.ClientCompletionItemOptions{
			SnippetSupport:       boolPointer(true),
			DocumentationFormat:  []protocol.MarkupKind{protocol.MarkupKindPlainText, protocol.MarkupKindMarkdown},
			InsertReplaceSupport: boolPointer(false),
			ResolveSupport:       protocol.ClientCompletionItemResolveOptions{Properties: []string{"documentation", "detail", "additionalTextEdits"}},
		},
		ContextSupport: boolPointer(true),
		CompletionList: &protocol.CompletionListCapabilities{ItemDefaults: []string{"editRange", "insertTextFormat"}},
	}
}

func rangeFrom(r protocol.Range) Range {
	return Range{Start: Position{Line: r.Start.Line, Character: r.Start.Character}, End: Position{Line: r.End.Line, Character: r.End.Character}}
}

func protocolPosition(p Position) protocol.Position {
	return protocol.Position{Line: p.Line, Character: p.Character}
}

func protocolRange(r Range) protocol.Range {
	return protocol.Range{Start: protocolPosition(r.Start), End: protocolPosition(r.End)}
}
