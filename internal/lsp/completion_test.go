package lsp

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"go.lsp.dev/protocol"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/testwait"
)

func completing(t *testing.T, fake *lsptest.Server) (*Service, string) {
	t.Helper()
	return readyDocument(t, fake, []string{"package p", "var x = fmt.Pr"}, 1)
}

func protoRange(sl, sc, el, ec uint32) protocol.Range {
	return protocol.Range{Start: protocol.Position{Line: sl, Character: sc}, End: protocol.Position{Line: el, Character: ec}}
}

func TestCompletionRequestAndCapabilities(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.CompletionTriggers = []string{".", ":"}
	service, fileURI := completing(t, fake)

	var init protocol.InitializeParams
	decode(t, fake.WaitFor(t, "initialize", 1), &init)
	item := init.Capabilities.TextDocument.Completion.CompletionItem
	if item == nil || item.SnippetSupport == nil || !*item.SnippetSupport || !reflect.DeepEqual(item.DocumentationFormat, []protocol.MarkupKind{protocol.MarkupKindPlainText, protocol.MarkupKindMarkdown}) {
		t.Fatalf("completion item capabilities = %+v", item)
	}
	if triggers, ok := service.CompletionTriggers(); !ok || !reflect.DeepEqual(triggers, []string{".", ":"}) {
		t.Fatalf("CompletionTriggers = %v, %v", triggers, ok)
	}

	// Typing the trigger character: a trigger-character request at the cursor.
	at := Position{Line: 1, Character: 12}
	list, err := service.Completion(context.Background(), CompletionQuery{URI: fileURI, Version: 1, At: at, WordStart: at, Trigger: "."})
	if err != nil {
		t.Fatal(err)
	}
	var params protocol.CompletionParams
	decode(t, fake.WaitFor(t, "textDocument/completion", 1), &params)
	if string(params.TextDocument.URI) != fileURI || params.Position != (protocol.Position{Line: 1, Character: 12}) ||
		params.Context.TriggerKind != protocol.CompletionTriggerKindTriggerCharacter || params.Context.TriggerCharacter == nil || *params.Context.TriggerCharacter != "." {
		t.Fatalf("completion params = %+v", params)
	}
	// The fake's default item has no edit: its label replaces the word.
	want := CompletionItem{Label: "Greeting", Kind: protocol.CompletionItemKindConstant, Detail: "untyped string", Edit: TextEdit{Range: Range{Start: at, End: at}, NewText: "Greeting"}}
	if list.Incomplete || len(list.Items) != 1 || !reflect.DeepEqual(plain(list).Items[0], want) {
		t.Fatalf("list = %+v", list)
	}

	// Asked by hand: an invoked request.
	if _, err := service.Completion(context.Background(), CompletionQuery{URI: fileURI, Version: 1, At: at, WordStart: at}); err != nil {
		t.Fatal(err)
	}
	var invoked protocol.CompletionParams
	decode(t, fake.WaitFor(t, "textDocument/completion", 2), &invoked)
	if invoked.Context.TriggerKind != protocol.CompletionTriggerKindInvoked || invoked.Context.TriggerCharacter != nil {
		t.Fatalf("invoked context = %+v", invoked.Context)
	}
}

func TestCompletionListDecoding(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Completion = func(context.Context, *protocol.CompletionParams) (protocol.CompletionResult, error) {
		return &protocol.CompletionList{IsIncomplete: true, Items: []protocol.CompletionItem{
			{
				Label: "Println", Kind: protocol.CompletionItemKindFunction,
				Detail:              protocol.NewOptional("func(a ...any) (n int, err error)"),
				Documentation:       &protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: "Println formats *using* defaults."},
				FilterText:          protocol.NewOptional("Println"),
				SortText:            protocol.NewOptional("00000"),
				TextEdit:            &protocol.TextEdit{Range: protoRange(1, 12, 1, 14), NewText: "Println"},
				AdditionalTextEdits: []protocol.TextEdit{{Range: protoRange(0, 9, 0, 9), NewText: "\n\nimport \"fmt\""}},
			},
			{Label: "Printf", Kind: protocol.CompletionItemKindFunction, Documentation: protocol.String("Printf formats."), InsertText: protocol.NewOptional("Printf(${1:format})"), InsertTextFormat: protocol.InsertTextFormatSnippet},
			{Label: "Sprint", TextEdit: &protocol.InsertReplaceEdit{NewText: "Sprint", Insert: protoRange(1, 12, 1, 14), Replace: protoRange(1, 12, 1, 16)}},
		}}, nil
	}
	service, fileURI := completing(t, fake)
	at, word := Position{Line: 1, Character: 14}, Position{Line: 1, Character: 12}
	list, err := service.Completion(context.Background(), CompletionQuery{URI: fileURI, Version: 1, At: at, WordStart: word})
	if err != nil {
		t.Fatal(err)
	}
	want := CompletionList{Incomplete: true, Items: []CompletionItem{
		{
			Label: "Println", Kind: protocol.CompletionItemKindFunction, Detail: "func(a ...any) (n int, err error)",
			Documentation: "Println formats *using* defaults.", DocMarkdown: true, FilterText: "Println", SortText: "00000",
			Edit:  TextEdit{Range: Range{Start: word, End: at}, NewText: "Println"},
			Extra: []TextEdit{{Range: Range{Start: Position{Character: 9}, End: Position{Character: 9}}, NewText: "\n\nimport \"fmt\""}},
		},
		{Label: "Printf", Kind: protocol.CompletionItemKindFunction, Documentation: "Printf formats.", Edit: TextEdit{Range: Range{Start: word, End: at}, NewText: "Printf(${1:format})"}, Snippet: true},
		{Label: "Sprint", Edit: TextEdit{Range: Range{Start: word, End: at}, NewText: "Sprint"}},
	}}
	if !reflect.DeepEqual(plain(list), want) {
		t.Fatalf("list =\n%+v\nwant\n%+v", list, want)
	}
}

func TestCompletionItemArrayAndListDefaults(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	calls := 0
	fake.Completion = func(context.Context, *protocol.CompletionParams) (protocol.CompletionResult, error) {
		calls++
		if calls == 1 {
			return protocol.CompletionItemSlice{{Label: "alpha"}, {Label: "beta", InsertText: protocol.NewOptional("beta()")}}, nil
		}
		editRange := protoRange(1, 4, 1, 14)
		return &protocol.CompletionList{
			ItemDefaults: &protocol.CompletionItemDefaults{EditRange: &editRange, InsertTextFormat: protocol.InsertTextFormatSnippet},
			Items: []protocol.CompletionItem{
				{Label: "gamma", TextEditText: protocol.NewOptional("gamma($0)")},
				{Label: "delta", InsertTextFormat: protocol.InsertTextFormatPlainText},
			},
		}, nil
	}
	service, fileURI := completing(t, fake)
	at, word := Position{Line: 1, Character: 14}, Position{Line: 1, Character: 12}
	q := CompletionQuery{URI: fileURI, Version: 1, At: at, WordStart: word}

	// A bare array: complete, each item over the word.
	list, err := service.Completion(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	wordRange := Range{Start: word, End: at}
	want := CompletionList{Items: []CompletionItem{{Label: "alpha", Edit: TextEdit{Range: wordRange, NewText: "alpha"}}, {Label: "beta", Edit: TextEdit{Range: wordRange, NewText: "beta()"}}}}
	if !reflect.DeepEqual(plain(list), want) {
		t.Fatalf("array list = %+v", list)
	}

	// A list's defaults: its edit range and format, unless an item says otherwise.
	list, err = service.Completion(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	defaultRange := Range{Start: Position{Line: 1, Character: 4}, End: at}
	want = CompletionList{Items: []CompletionItem{
		{Label: "gamma", Edit: TextEdit{Range: defaultRange, NewText: "gamma($0)"}, Snippet: true},
		{Label: "delta", Edit: TextEdit{Range: defaultRange, NewText: "delta"}},
	}}
	if !reflect.DeepEqual(plain(list), want) {
		t.Fatalf("defaults list = %+v", list)
	}
}

func TestCompletionCancellation(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	cancelled := make(chan struct{})
	fake.Completion = func(ctx context.Context, _ *protocol.CompletionParams) (protocol.CompletionResult, error) {
		<-ctx.Done() // the client's $/cancelRequest ends it
		close(cancelled)
		return nil, ctx.Err()
	}
	service, fileURI := completing(t, fake)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := service.Completion(ctx, CompletionQuery{URI: fileURI, Version: 1})
		done <- err
	}()
	fake.WaitFor(t, "textDocument/completion", 1)
	cancel()
	if err := testwait.Recv(t, done, "the cancelled request to return"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled completion error = %v", err)
	}
	testwait.Recv(t, cancelled, "the server to see the cancellation")

	// Waiting for a version the server never gets ends with ctx too.
	ctx, cancel = context.WithCancel(context.Background())
	cancel()
	if _, err := service.Completion(ctx, CompletionQuery{URI: fileURI, Version: 9}); !errors.Is(err, context.Canceled) {
		t.Fatalf("unsynced completion error = %v", err)
	}
}

func TestCompletionFromAServerWithoutIt(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Completes = false
	service, fileURI := completing(t, fake)
	if triggers, ok := service.CompletionTriggers(); ok || triggers != nil {
		t.Fatalf("CompletionTriggers = %v, %v", triggers, ok)
	}
	if _, err := service.Completion(context.Background(), CompletionQuery{URI: fileURI, Version: 1}); !errors.Is(err, ErrCompletionUnsupported) {
		t.Fatalf("Completion error = %v", err)
	}
	if n := len(fake.Messages("textDocument/completion")); n != 0 {
		t.Fatalf("the server was asked %d times", n)
	}
}

func TestTextPositions(t *testing.T) {
	t.Parallel()
	text := buffer.New([]string{"a😀b", "名"})
	if got := TextPosition(text, buffer.Pos{Line: 0, Col: len("a😀")}); got != (Position{Character: 3}) {
		t.Fatalf("TextPosition = %+v", got)
	}
	if got := TextPosition(text, buffer.Pos{Line: 9, Col: len("名")}); got != (Position{Line: 1, Character: 1}) {
		t.Fatalf("TextPosition past the text = %+v", got)
	}
	if got := TextPos(text, Position{Character: 3}); got != (buffer.Pos{Col: len("a😀")}) {
		t.Fatalf("TextPos = %+v", got)
	}
	if got := TextPos(text, Position{Line: 5}); got != (buffer.Pos{Line: 1, Col: len("名")}) {
		t.Fatalf("TextPos past the text = %+v", got)
	}
}

// plain is l without the items as the server sent them, which only
// resolving reads.
func plain(l CompletionList) CompletionList {
	l.Items = slices.Clone(l.Items)
	for i := range l.Items {
		l.Items[i].raw = nil
	}
	return l
}

func TestResolveCompletionFillsInDetailAndDocumentation(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Completion = func(context.Context, *protocol.CompletionParams) (protocol.CompletionResult, error) {
		return &protocol.CompletionList{Items: []protocol.CompletionItem{{Label: "Println", Preselect: protocol.NewOptional(true), Data: protocol.LSPAny(`"p1"`)}}}, nil
	}
	fake.ResolveCompletion = func(_ context.Context, item *protocol.CompletionItem) (*protocol.CompletionItem, error) {
		if string(item.Data) != `"p1"` {
			return nil, errors.New("resolved without its data")
		}
		out := *item
		out.Detail = protocol.NewOptional("func(a ...any)")
		out.Documentation = &protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: "Println *prints*."}
		out.TextEdit = &protocol.TextEdit{NewText: "ignored"}
		return &out, nil
	}
	service, fileURI := completing(t, fake)
	at := Position{Line: 1, Character: 14}
	list, err := service.Completion(context.Background(), CompletionQuery{URI: fileURI, Version: 1, At: at, WordStart: at})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 || !list.Items[0].Preselect {
		t.Fatalf("items = %+v", list.Items)
	}
	got, err := service.ResolveCompletion(context.Background(), list.Items[0])
	if err != nil {
		t.Fatal(err)
	}
	if got.Detail != "func(a ...any)" || got.Documentation != "Println *prints*." || !got.DocMarkdown || got.Edit != list.Items[0].Edit {
		t.Fatalf("resolved = %+v", got)
	}

	// An item Penne made, not the server: as it is, nothing asked.
	mine := CompletionItem{Label: "mine"}
	if got, err := service.ResolveCompletion(context.Background(), mine); err != nil || !reflect.DeepEqual(got, mine) {
		t.Fatalf("own item resolved = %+v, %v", got, err)
	}
}

func TestResolveCompletionWithoutTheCapability(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	service, fileURI := completing(t, fake)
	at := Position{Line: 1, Character: 14}
	list, err := service.Completion(context.Background(), CompletionQuery{URI: fileURI, Version: 1, At: at, WordStart: at})
	if err != nil {
		t.Fatal(err)
	}
	got, err := service.ResolveCompletion(context.Background(), list.Items[0])
	if err != nil || !reflect.DeepEqual(plain(CompletionList{Items: []CompletionItem{got}}), plain(list)) {
		t.Fatalf("resolved without the capability = %+v, %v", got, err)
	}
	if n := len(fake.Messages("completionItem/resolve")); n != 0 {
		t.Fatalf("asked to resolve %d times", n)
	}
}
