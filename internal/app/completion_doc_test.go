package app

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"go.lsp.dev/protocol"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// The selected suggestion's details show beside the list once the
// selection rests: resolved through the server (completionItem/resolve),
// its documentation drawn as Markdown. Moving on asks for the next one's;
// a selection that does not rest asks for nothing.
func TestCompletionSidePanelResolves(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{
		"go.mod":  "module example.com/fixture\n\ngo 1.26.0\n",
		"main.go": "package main\n\nfunc f() {\n\ts := Gr\n}\n",
	})
	fake := lsptest.New()
	fake.Completion = func(context.Context, *protocol.CompletionParams) (protocol.CompletionResult, error) {
		return &protocol.CompletionList{Items: []protocol.CompletionItem{
			{Label: "Greeting", Kind: protocol.CompletionItemKindConstant, SortText: protocol.NewOptional("1")},
			{Label: "Grow", Kind: protocol.CompletionItemKindFunction, SortText: protocol.NewOptional("2"), Detail: protocol.NewOptional("func(n int)"),
				Documentation: protocol.String("Grow grows the buffer.")},
			{Label: "Graph", Kind: protocol.CompletionItemKindStruct, SortText: protocol.NewOptional("3")},
		}}, nil
	}
	var resolved atomic.Int32
	fake.ResolveCompletion = func(_ context.Context, item *protocol.CompletionItem) (*protocol.CompletionItem, error) {
		resolved.Add(1)
		out := *item
		if item.Label == "Greeting" {
			out.Detail = protocol.NewOptional("const Greeting untyped string")
			out.Documentation = &protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: "Greeting is **said** first.\n\n```go\nfmt.Println(Greeting)\n```"}
		}
		return &out, nil
	}
	d := launch(t, root, withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "a server that completes", func(s *State) bool { _, ok := s.serverCompletion(f); return ok })
	d.State().currentFile().doc.SetCursor(buffer.Pos{Line: 3, Col: len(f.doc.Line(3))}, false)
	d.Send(ctrlSpace)
	waitFor(t, d, "the server's answer", func(s *State) bool { return s.completion.answered })
	s := d.State()
	if s.completion.panel.ready || strings.Contains(frameText(d.Frame()), "said first") {
		t.Fatal("the panel showed before the selection rested")
	}
	d.Advance(completionDocDelay)
	waitFor(t, d, "Greeting's details", func(s *State) bool { return s.completion.panel.ready })
	if !completionPanelShown(d) {
		t.Fatal("no panel laid out")
	}
	frame := frameText(d.Frame())
	for _, want := range []string{"const Greeting untyped string", "Greeting is said first.", "fmt.Println(Greeting)"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("the panel lacks %q:\n%s", want, frame)
		}
	}
	// ↓ twice, quickly: only the item the selection rests on is asked.
	asked := resolved.Load()
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyDown))
	d.Settle()
	if s.completion.panel.ready {
		t.Fatal("the last item's panel stayed for the next")
	}
	d.Advance(completionDocDelay)
	waitFor(t, d, "Graph's details", func(s *State) bool { return s.completion.panel.ready })
	if n := resolved.Load() - asked; n != 1 {
		t.Fatalf("resolved %d items for one rest", n)
	}
	// Graph has nothing to say: no panel.
	if strings.Contains(frameText(d.Frame()), "said first") || completionPanelShown(d) {
		t.Fatalf("a panel for nothing:\n%s", frameText(d.Frame()))
	}
	// Back on Grow: the list's own detail and documentation, as plain text.
	d.Send(key(flatte.KeyUp))
	d.Advance(completionDocDelay)
	waitFor(t, d, "Grow's details", func(s *State) bool { return s.completion.panel.ready })
	if frame := frameText(d.Frame()); !strings.Contains(frame, "Grow grows the buffer.") || !strings.Contains(frame, "func(n int)") {
		t.Fatalf("Grow's panel:\n%s", frame)
	}
	// Esc closes both.
	d.Send(key(flatte.KeyEscape))
	d.Settle()
	if completionPanelShown(d) {
		t.Fatal("the panel outlived the list")
	}
}

// completionPanelShown reports the side panel in the last frame.
func completionPanelShown(d *flatest.Driver[State]) bool {
	d.Frame()
	_, ok := d.State().rects[idCompletionDoc]
	return ok
}

// A preview's code is never cut: lines too long for the panel break at a
// space, the rest indented past the line's own indentation; tabs count
// as the columns they take.
func TestCompletionPanelWrapsCode(t *testing.T) {
	t.Parallel()
	doc := docTextOf("```go\nif err := os.Remove(p); err != nil {\n\treturn err\n}\n```", true).doc
	doc = expandCodeTabs(doc, 4)
	if w := codeWidth(doc); w != len("if err := os.Remove(p); err != nil {") {
		t.Fatalf("code width %d", w)
	}
	got := wrapCode(doc, 24, 4).Blocks[0].Lines
	want := []string{"if err := os.Remove(p);", "    err != nil {", "    return err", "}"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("wrapped %q, want %q", got, want)
	}
	if doc.Blocks[0].Lines[0] != "if err := os.Remove(p); err != nil {" {
		t.Fatal("wrapping changed the panel's own text")
	}
	// A word longer than the room is cut where the room ends.
	got = wrapCode(docTextOf("```\naaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n```", true).doc, 12, 2).Blocks[0].Lines
	if strings.Join(got, "|") != "aaaaaaaaaaaa|  aaaaaaaaaa|  aaaaaaaa" {
		t.Fatalf("long word: %q", got)
	}
}
