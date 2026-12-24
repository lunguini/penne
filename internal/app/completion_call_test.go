package app

import (
	"context"
	"strings"
	"testing"

	"go.lsp.dev/protocol"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// What each server sends for a function, and what accepting it writes.
func TestCompletedCall(t *testing.T) {
	t.Parallel()
	snippet := func(text string) completionItem {
		it := completionItem{kind: kindMethod, server: true}
		it.edit.text, it.stops = parseSnippet(text)
		return it
	}
	plain := func(text string) completionItem {
		return completionItem{kind: kindFunction, server: true, edit: textEdit{text: text}}
	}
	for _, c := range []struct {
		name          string
		it            completionItem
		lang          string
		before, after string
		signature     string
		want          string // "|" at the caret
	}{
		{"gopls, parameters", snippet("Total(${1:})"), "go", "c.", "", "", "Total(|)"},
		{"gopls, none", snippet("Len()"), "go", "c.", "", "", "Len()|"},
		{"gopls, a function value", plain("Total"), "go", "x = ", "", "", "Total|"},
		{"gopls, a call already there", snippet("Total(${1:})"), "go", "c.", "(1)", "", "Total|(1)"},
		{"rust-analyzer, parameters", snippet("total(${1:discount}, ${2:by})$0"), "rust", "c.", "", "", "total(|)"},
		{"rust-analyzer, none", snippet("len()$0"), "rust", "c.", "", "", "len()|"},
		{"rust-analyzer, more than a call", snippet("collect::<${1:_}>()$0"), "rust", "c.", "", "", "collect::<_|>()"},
		{"typescript, unknown", plain("total"), "typescript", "c.", "", "", "total(|)"},
		{"typescript, none", plain("total"), "typescript", "c.", ";", "(method) Cart.total(): number", "total()|;"},
		{"typescript, parameters", plain("total"), "typescript", "const a = ", "", "function total(d: number): number", "total(|)"},
		{"typescript, a call already there", plain("total"), "typescript", "c.", "(2)", "", "total|(2)"},
		{"typescript, an import", plain("total"), "typescript", "import { ", " } from 'x'", "", "total| } from 'x'"},
		{"typescript, a callback", plain("total"), "typescript", "xs.map(", ")", "", "total|)"},
		{"typescript, a component", plain("Total"), "tsx", "return <", "", "", "Total|"},
		{"pyright, none", plain("total"), "python", "c.", "", "(method) def total(self) -> int", "total()|"},
		{"pyright, parameters", plain("total"), "python", "c.", "", "(method) def total(discount: int) -> int", "total(|)"},
		{"pyright, a decorator", plain("cached"), "python", "@", "", "", "cached|"},
		{"pyright, an import", plain("total"), "python", "from cart import ", "", "", "total|"},
		{"another server's plain name", plain("total"), "lua", "c.", "", "", "total|"},
	} {
		text, stops, inside := completedCall(c.it, c.lang, c.before, c.after, c.signature)
		at := len(text)
		for _, st := range stops {
			if st.n == 1 {
				at = st.to
			}
		}
		if got := text[:at] + "|" + text[at:] + c.after; got != c.want && got != c.want+c.after {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		if between := strings.Contains(c.want, "(|)"); between != inside {
			t.Errorf("%s: inside %v", c.name, inside)
		}
	}
}

// What an item's details and documentation begin with is its signature,
// fenced or plain (pyright's).
func TestCompletionPanelSignature(t *testing.T) {
	t.Parallel()
	for _, it := range []completionItem{
		{detail: "function size(): number"},
		{doc: "```python\n(function) def size() -> int\n```\nIts size.", md: true},
		{doc: "(function) def size() -> int\n\nIts size."},
	} {
		if p := completionPanelOf(context.Background(), it); !takesNothing(p.signature, "size") {
			t.Errorf("%+v: signature %q", it, p.signature)
		}
	}
}

// accept types word at the end of line, waits for suggestion and accepts
// it.
func accept(t *testing.T, d *flatest.Driver[State], line int, word, suggestion string) {
	t.Helper()
	f := d.State().currentFile()
	f.doc.SetCursor(buffer.Pos{Line: line, Col: len(f.doc.Line(line))}, false)
	typeText(d, word)
	d.Send(flatte.MenuEvent{ID: mSuggest})
	waitFor(t, d, "the suggestion "+suggestion, func(s *State) bool {
		c := &s.completion
		return c.open && c.answered && !c.pending && c.cursor < len(c.hits) && c.items[c.hits[c.cursor].Index].label == suggestion
	})
	d.Send(key(flatte.KeyEnter))
}

// With gopls: a method with parameters gets its parentheses, the caret
// between them and its parameters shown; typing the ")" steps out. One
// without gets them whole, and a call already there keeps its own.
func TestCompletingACallWithGopls(t *testing.T) {
	t.Parallel()
	d, f := goplsMain(t, "package main\n\ntype cart struct{}\n\nfunc (cart) Total(discount int) int { return 0 }\nfunc (cart) Size() int { return 0 }\n\nfunc main() {\n\tvar c cart\n\t_ = c\n\t_ = c\n|}\n")
	s := d.State()
	accept(t, d, 9, ".Tot", "Total")
	if got := f.doc.Line(9); got != "\t_ = c.Total()" || f.doc.Cursor().Col != len("\t_ = c.Total(") {
		t.Fatalf("accepted %q, caret %v", got, f.doc.Cursor())
	}
	waitFor(t, d, "the parameters", func(s *State) bool { return s.docInfo.open && !s.docInfo.pending })
	if frame := frameText(d.Frame()); !strings.Contains(frame, "Total(discount int) int") {
		t.Fatalf("the parameters are not shown:\n%s", frame)
	}
	typeText(d, "5)")
	if got := f.doc.Line(9); got != "\t_ = c.Total(5)" || s.snippet != nil {
		t.Fatalf("typed %q (session %v)", got, s.snippet != nil)
	}
	accept(t, d, 10, ".Siz", "Size")
	if got := f.doc.Line(10); got != "\t_ = c.Size()" || f.doc.Cursor().Col != len(got) || s.docInfo.open {
		t.Fatalf("accepted %q, caret %v, parameters %v", got, f.doc.Cursor(), s.docInfo.open)
	}
}

// A server with no signature help says nothing about it.
func TestCompletingACallAtSeveralCarets(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Completion = func(context.Context, *protocol.CompletionParams) (protocol.CompletionResult, error) {
		return &protocol.CompletionList{Items: []protocol.CompletionItem{
			{Label: "greet", Kind: protocol.CompletionItemKindFunction, InsertText: protocol.NewOptional("greet(${1:})"), InsertTextFormat: protocol.InsertTextFormatSnippet},
		}}, nil
	}
	d := launch(t, restoreRoot(t, map[string]string{"go.mod": "module m\n", "main.go": "package main\n\ngre\ngre\n"}), withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "a server that completes", func(s *State) bool { _, ok := s.serverCompletion(f); return ok })
	v := d.State().currentFile().doc
	v.SetCursor(buffer.Pos{Line: 2, Col: 3}, false)
	v.AddCursor(buffer.Pos{Line: 3, Col: 3})
	d.Send(flatte.MenuEvent{ID: mSuggest})
	waitFor(t, d, "the suggestion", func(s *State) bool { return len(s.completion.hits) > 0 })
	d.Send(key(flatte.KeyEnter))
	typeText(d, "x")
	d.Settle()
	if f.doc.Line(2) != "greet(x)" || f.doc.Line(3) != "greet(x)" || d.State().notice != "" {
		t.Fatalf("%q, %q, notice %q", f.doc.Line(2), f.doc.Line(3), d.State().notice)
	}
}
