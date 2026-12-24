package app

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"go.lsp.dev/protocol"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

func TestServerCompletionConvertsTheServersItems(t *testing.T) {
	t.Parallel()
	// Line 3 has a CJK rune and an emoji (two UTF-16 units) before the word.
	root := restoreRoot(t, map[string]string{
		"go.mod":  "module example.com/fixture\n\ngo 1.26.0\n",
		"main.go": "package main\n\nfunc f() {\n\ts := \"名😀\" + Gr\n}\n",
	})
	fake := lsptest.New()
	fake.CompletionTriggers = []string{".", "::"}
	var asked *protocol.CompletionParams
	fake.Completion = func(_ context.Context, params *protocol.CompletionParams) (protocol.CompletionResult, error) {
		asked = params
		r := func(sl, sc, el, ec uint32) protocol.Range {
			return protocol.Range{Start: protocol.Position{Line: sl, Character: sc}, End: protocol.Position{Line: el, Character: ec}}
		}
		return &protocol.CompletionList{IsIncomplete: true, Items: []protocol.CompletionItem{
			{
				Label: "Greeting", Kind: protocol.CompletionItemKindConstant, Detail: protocol.NewOptional("untyped string"),
				Documentation: protocol.String("Greeting greets."), SortText: protocol.NewOptional("0001"),
				TextEdit:            &protocol.TextEdit{Range: r(3, 14, 3, 16), NewText: "Greeting"},
				AdditionalTextEdits: []protocol.TextEdit{{Range: r(0, 12, 0, 12), NewText: "\n\nimport \"fmt\""}},
			},
			{Label: "Grow", Kind: protocol.CompletionItemKindMethod, FilterText: protocol.NewOptional("Grow"), InsertText: protocol.NewOptional("Grow(${1:n int})$0"), InsertTextFormat: protocol.InsertTextFormatSnippet},
			{Label: "Graph", Kind: protocol.CompletionItemKindStruct},
		}}, nil
	}
	d := launch(t, root, withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "a server that completes", func(s *State) bool { _, ok := s.serverCompletion(f); return ok })
	s := d.State()
	if got := s.serverTriggers(f); !reflect.DeepEqual(got, []rune{'.'}) {
		t.Fatalf("completionTriggers = %q (a two-character trigger is not one)", got)
	}

	source, _ := s.serverCompletion(f)
	line := f.doc.Line(3)
	cursor := buffer.Pos{Line: 3, Col: len(line)}
	list, err := source(context.Background(), completionRequest{text: f.doc.Text(), version: f.lspVersion, pos: cursor})
	if err != nil {
		t.Fatal(err)
	}
	// Asked at the cursor in UTF-16 units: \t s space : = space " 名 😀(2) " space + space G r.
	if asked.Position != (protocol.Position{Line: 3, Character: 16}) || asked.Context.TriggerKind != protocol.CompletionTriggerKindInvoked {
		t.Fatalf("asked %+v", asked)
	}
	word := buffer.Pos{Line: 3, Col: len(line) - len("Gr")}
	want := completionList{incomplete: true, items: []completionItem{
		{
			label: "Greeting", detail: "untyped string", doc: "Greeting greets.", kind: kindConstant, sort: "0001", server: true,
			edit:  textEdit{from: word, to: cursor, text: "Greeting"},
			extra: []textEdit{{from: buffer.Pos{Line: 0, Col: len("package main")}, to: buffer.Pos{Line: 0, Col: len("package main")}, text: "\n\nimport \"fmt\""}},
		},
		// No edit of its own: its snippet, reduced to text, replaces the word;
		// its stops are kept.
		{label: "Grow", server: true, kind: kindMethod, filter: "Grow", edit: textEdit{from: word, to: cursor, text: "Grow(n int)"},
			stops: []tabStop{{n: 1, from: 5, to: 10}, {n: 0, from: 11, to: 11}}},
		{label: "Graph", server: true, kind: kindType, edit: textEdit{from: word, to: cursor, text: "Graph"}},
	}}
	for i := range list.items {
		if list.items[i].resolve == nil {
			t.Fatalf("item %d does not resolve", i)
		}
		list.items[i].resolve = nil // compared apart: TestCompletionSidePanelResolves
	}
	if !reflect.DeepEqual(list, want) {
		t.Fatalf("list =\n%+v\nwant\n%+v", list, want)
	}

	// A trigger character typed is sent as one.
	if _, err := source(context.Background(), completionRequest{text: f.doc.Text(), version: f.lspVersion, pos: cursor, trigger: '.'}); err != nil {
		t.Fatal(err)
	}
	if asked.Context.TriggerKind != protocol.CompletionTriggerKindTriggerCharacter || asked.Context.TriggerCharacter == nil || *asked.Context.TriggerCharacter != "." {
		t.Fatalf("trigger context = %+v", asked.Context)
	}
}

func TestServerCompletionNeedsAServerThatCompletes(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Completes = false
	d := launch(t, languageFixture(t), withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "diagnostics", func(s *State) bool { return len(s.currentFile().diagnostics.items) == 1 }) // the server is up
	if _, ok := d.State().serverCompletion(f); ok {
		t.Fatal("a server that does not complete gave a source")
	}
	if got := d.State().serverTriggers(f); len(got) != 0 {
		t.Fatalf("completionTriggers = %q", got)
	}

	// A file no server has open has no source either.
	openAll(t, d, "notes.txt")
	if _, ok := d.State().serverCompletion(d.State().currentFile().openFile); ok {
		t.Fatal("plain text got a server source")
	}
}

func TestCompletionWordStart(t *testing.T) {
	t.Parallel()
	text := buffer.New([]string{"x := fmt.Pri", "名前x", "a + "})
	for _, tc := range []struct {
		at, want buffer.Pos
	}{
		{buffer.Pos{Line: 0, Col: 12}, buffer.Pos{Line: 0, Col: 9}},
		{buffer.Pos{Line: 0, Col: 9}, buffer.Pos{Line: 0, Col: 9}}, // right after the dot: nothing typed
		{buffer.Pos{Line: 1, Col: len("名前x")}, buffer.Pos{Line: 1, Col: 0}},
		{buffer.Pos{Line: 2, Col: 4}, buffer.Pos{Line: 2, Col: 4}},
	} {
		if got := completionWordStart(text, tc.at); got != tc.want {
			t.Errorf("completionWordStart(%v) = %v, want %v", tc.at, got, tc.want)
		}
	}
}

func TestSnippetText(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ snippet, want string }{
		{"Println()", "Println()"},
		{"Println($1)$0", "Println()"},
		{"Printf(${1:format}, ${2:a ...any})", "Printf(format, a ...any)"},
		{"for ${1:i} := 0; $1 < ${2:n}; $1++ {\n\t$0\n}", "for i := 0; i < n; i++ {\n\t\n}"},
		{"${1:outer ${2:inner}}", "outer inner"},
		{"${1|one,two|}", "one"},
		{`${1|a\,b,c|}`, "a,b"},
		{"${TM_FILENAME}x${NAME:dflt}", "xdflt"},
		{"${1/(.*)/$1/}y", "y"},
		{`cost \$5 \} \\ \x`, `cost $5 } \ \x`},
		{"${1:a \\} b}", "a } b"},
		{"$1abc", "abc"},
		{"$ alone, $", "$ alone, $"},
		{"${1:unclosed", "unclosed"},
	} {
		if got := snippetText(tc.snippet); got != tc.want {
			t.Errorf("snippetText(%q) = %q, want %q", tc.snippet, got, tc.want)
		}
	}
}

func TestServerCompletionKinds(t *testing.T) {
	t.Parallel()
	for kind, want := range map[protocol.CompletionItemKind]completionKind{
		protocol.CompletionItemKindFunction: kindFunction, protocol.CompletionItemKindMethod: kindMethod,
		protocol.CompletionItemKindVariable: kindVariable, protocol.CompletionItemKindField: kindField,
		protocol.CompletionItemKindProperty: kindField, protocol.CompletionItemKindConstant: kindConstant,
		protocol.CompletionItemKindClass: kindType, protocol.CompletionItemKindStruct: kindType,
		protocol.CompletionItemKindInterface: kindType, protocol.CompletionItemKindEnum: kindType,
		protocol.CompletionItemKindTypeParameter: kindType, protocol.CompletionItemKindModule: kindModule,
		protocol.CompletionItemKindKeyword: kindKeyword, protocol.CompletionItemKindSnippet: kindSnippet,
		protocol.CompletionItemKindFile: kindFile, protocol.CompletionItemKindFolder: kindFile,
		protocol.CompletionItemKindText: kindText, protocol.CompletionItemKindColor: kindText, 0: kindText,
	} {
		if got := serverCompletionKind(kind); got != want {
			t.Errorf("serverCompletionKind(%d) = %d, want %d", kind, got, want)
		}
	}
}

// With a server running, ⌃Space shows its items (not the words fallback);
// Tab applies its edit and its import together, and one ⌘Z undoes both.
func TestSuggestFromTheLanguageServer(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{
		"go.mod":  "module example.com/fixture\n\ngo 1.26.0\n",
		"main.go": "package main\n\nfunc f() {\n\ts := Gr\n}\n",
	})
	fake := lsptest.New()
	fake.Completion = func(_ context.Context, params *protocol.CompletionParams) (protocol.CompletionResult, error) {
		at := params.Position
		return &protocol.CompletionList{Items: []protocol.CompletionItem{{
			Label: "Greeting", Kind: protocol.CompletionItemKindConstant,
			TextEdit:            &protocol.TextEdit{Range: protocol.Range{Start: protocol.Position{Line: at.Line, Character: at.Character - 2}, End: at}, NewText: "Greeting"},
			AdditionalTextEdits: []protocol.TextEdit{{Range: protocol.Range{Start: protocol.Position{Line: 0, Character: 12}, End: protocol.Position{Line: 0, Character: 12}}, NewText: "\n\nimport \"fmt\""}},
		}}}, nil
	}
	d := launch(t, root, withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "a server that completes", func(s *State) bool { _, ok := s.serverCompletion(f); return ok })
	d.State().currentFile().doc.SetCursor(buffer.Pos{Line: 3, Col: len(f.doc.Line(3))}, false)
	d.Send(ctrlSpace)
	waitFor(t, d, "the server's answer", func(s *State) bool { return s.completion.answered })
	if got := suggested(d.State()); !reflect.DeepEqual(got, []string{"Greeting"}) {
		t.Fatalf("suggested %v, want the server's item alone", got)
	}
	before := f.doc.Text().String()
	d.Send(key(flatte.KeyTab))
	d.Settle()
	if got := strings.TrimSuffix(f.doc.Text().String(), "\n"); got != "package main\n\nimport \"fmt\"\n\nfunc f() {\n\ts := Greeting\n}" {
		t.Fatalf("after Tab:\n%s", got)
	}
	d.Send(cmdKey('z'))
	d.Settle()
	if got := f.doc.Text().String(); got != before {
		t.Fatalf("one ⌘Z left:\n%s", got)
	}
}

// Enter on a word typed in full (the server's suggestion would add
// nothing) starts a new line instead of accepting.
func TestSuggestEnterAfterAWholeWord(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{
		"go.mod":  "module example.com/fixture\n\ngo 1.26.0\n",
		"main.go": "package main\n\nfunc f() {\n\ts := Greeting\n}\n",
	})
	fake := lsptest.New()
	fake.Completion = func(_ context.Context, params *protocol.CompletionParams) (protocol.CompletionResult, error) {
		at := params.Position
		return &protocol.CompletionList{Items: []protocol.CompletionItem{{Label: "Greeting",
			TextEdit: &protocol.TextEdit{Range: protocol.Range{Start: protocol.Position{Line: at.Line, Character: at.Character - 8}, End: at}, NewText: "Greeting"}}}}, nil
	}
	d := launch(t, root, withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "a server that completes", func(s *State) bool { _, ok := s.serverCompletion(f); return ok })
	d.State().currentFile().doc.SetCursor(buffer.Pos{Line: 3, Col: len(f.doc.Line(3))}, false)
	d.Send(ctrlSpace)
	waitFor(t, d, "the server's answer", func(s *State) bool { return s.completion.answered })
	lines := f.doc.Lines()
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if f.doc.Lines() != lines+1 || d.State().completion.open {
		t.Fatalf("Enter after a whole word: %d lines (was %d), open %v", f.doc.Lines(), lines, d.State().completion.open)
	}
}

// A press on a suggestion's detail column (its type) accepts it, as a
// press on its name does.
func TestSuggestionDetailPressAccepts(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{
		"go.mod":  "module example.com/fixture\n\ngo 1.26.0\n",
		"main.go": "package main\n\nfunc f() {\n\ts := Gr\n}\n",
	})
	fake := lsptest.New() // its default item: Greeting, "untyped string"
	d := launch(t, root, withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "a server that completes", func(s *State) bool { _, ok := s.serverCompletion(f); return ok })
	d.State().currentFile().doc.SetCursor(buffer.Pos{Line: 3, Col: len(f.doc.Line(3))}, false)
	d.Send(ctrlSpace)
	waitFor(t, d, "the server's answer", func(s *State) bool { return s.completion.answered })
	r, ok := frameLayout(d).Rects[kit.DetailID(completionRowPrefix+"0")]
	if !ok {
		t.Fatal("the suggestion has no detail column")
	}
	clickXY(d, r.X+1, r.Y)
	if got := f.doc.Line(3); got != "\ts := Greeting" || d.State().completion.open {
		t.Fatalf("a press on the detail left %q (open %v)", got, d.State().completion.open)
	}
}
