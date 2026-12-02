package app

import (
	"context"
	"reflect"
	"testing"

	"go.lsp.dev/protocol"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

func TestParseSnippetStops(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		snippet, text string
		stops         []tabStop
	}{
		{"Println($1)$0", "Println()", []tabStop{{1, 8, 8}, {0, 9, 9}}},
		{"Printf(${1:format}, ${2:a ...any})", "Printf(format, a ...any)", []tabStop{{1, 7, 13}, {2, 15, 23}}},
		// A repeated $1 shows the placeholder's text and is a place of the same stop.
		{"for ${1:i} := 0; $1 < ${2:n}; $1++ {\n\t$0\n}", "for i := 0; i < n; i++ {\n\t\n}",
			[]tabStop{{1, 4, 5}, {1, 12, 13}, {2, 16, 17}, {1, 19, 20}, {0, 26, 26}}},
		{"${1:outer ${2:inner}}", "outer inner", []tabStop{{2, 6, 11}, {1, 0, 11}}},
		{"${1|one,two|} ${3}", "one ", []tabStop{{1, 0, 3}, {3, 4, 4}}},
		{"${TM_FILENAME}x${NAME:dflt}$name", "xdflt", nil},
	} {
		text, stops := parseSnippet(tc.snippet)
		if text != tc.text || !reflect.DeepEqual(stops, tc.stops) {
			t.Errorf("parseSnippet(%q) = %q %v, want %q %v", tc.snippet, text, stops, tc.text, tc.stops)
		}
	}
}

// snippetServer accepts its one item, snippet, completing "Pr".
func snippetServer(t *testing.T, snippet string) (*flatest.Driver[State], *editor.View) {
	t.Helper()
	root := restoreRoot(t, map[string]string{
		"go.mod":  "module example.com/fixture\n\ngo 1.26.0\n",
		"main.go": "package main\n\nfunc f() {\n\tPr\n}\n",
	})
	fake := lsptest.New()
	fake.Completion = func(_ context.Context, params *protocol.CompletionParams) (protocol.CompletionResult, error) {
		at := params.Position
		return &protocol.CompletionList{Items: []protocol.CompletionItem{{
			Label: "Printf", Kind: protocol.CompletionItemKindFunction, InsertTextFormat: protocol.InsertTextFormatSnippet,
			TextEdit: &protocol.TextEdit{Range: protocol.Range{Start: protocol.Position{Line: at.Line, Character: at.Character - 2}, End: at}, NewText: snippet},
		}}}, nil
	}
	d := launch(t, root, withLanguageServer(fake))
	d.State().settings.cfg.Editor.Suggest = config.SuggestAsked // typing in a stop opens no list
	f := openMain(t, d)
	waitFor(t, d, "a server that completes", func(s *State) bool { _, ok := s.serverCompletion(f); return ok })
	d.State().currentFile().doc.SetCursor(buffer.Pos{Line: 3, Col: len(f.doc.Line(3))}, false)
	d.Send(ctrlSpace)
	waitFor(t, d, "the server's answer", func(s *State) bool { return s.completion.answered })
	d.Send(key(flatte.KeyTab)) // accept
	d.Settle()
	return d, d.State().currentFile().doc
}

// A snippet's first stop is selected; typing replaces it, Tab and ⇧Tab
// move between the stops, and the last ($0) ends the session. The
// insertion is one undo step.
func TestSnippetSessionWalk(t *testing.T) {
	t.Parallel()
	d, v := snippetServer(t, "Printf(${1:format}, ${2:a})$0")
	s, send := d.State(), d.Send
	if got := v.Line(3); got != "\tPrintf(format, a)" {
		t.Fatalf("inserted %q", got)
	}
	if s.snippet == nil || v.SelectedText() != "format" {
		t.Fatalf("session %v, selected %q", s.snippet != nil, v.SelectedText())
	}
	typeText(d, `"%d"`)
	send(key(flatte.KeyTab))
	if got := v.SelectedText(); got != "a" || v.Line(3) != "\tPrintf(\"%d\", a)" {
		t.Fatalf("second stop: selected %q in %q", got, v.Line(3))
	}
	send(flatte.KeyEvent{Key: flatte.KeyTab, Mod: flatte.ModShift})
	if got := v.SelectedText(); got != `"%d"` {
		t.Fatalf("⇧Tab back: selected %q (the first stop as typed)", got)
	}
	send(key(flatte.KeyTab))
	typeText(d, "n")
	send(key(flatte.KeyTab))
	if s.snippet != nil || v.Cursor() != (buffer.Pos{Line: 3, Col: len(v.Line(3))}) || v.Line(3) != "\tPrintf(\"%d\", n)" {
		t.Fatalf("at $0: session %v, cursor %v in %q", s.snippet != nil, v.Cursor(), v.Line(3))
	}
	send(key(flatte.KeyTab)) // the session is over: a tab
	if got := v.Line(3); got != "\tPrintf(\"%d\", n)\t" {
		t.Fatalf("Tab after the session: %q", got)
	}
	for range 4 { // the tab, n, "%d" typed, then the insertion
		send(cmdKey('z'))
	}
	if got := v.Line(3); got != "\tPr" {
		t.Fatalf("undo: %q", got)
	}
}

// A placeholder repeated is filled at every place at once; the stops
// Tab goes to next are marked; Esc, or the caret leaving the stop, ends
// the session.
func TestSnippetSessionLinkedAndEnds(t *testing.T) {
	t.Parallel()
	d, v := snippetServer(t, "for ${1:i} := 0; $1 < ${2:n}; $1++ {}")
	s, send := d.State(), d.Send
	if got := v.SelectedTexts(); !reflect.DeepEqual(got, []string{"i", "i", "i"}) {
		t.Fatalf("selected %q", got)
	}
	if places := s.paneView(s.pane).lineSelections(3, 4, false)[3].marks; !reflect.DeepEqual(places, [][2]int{{17, 18}}) {
		t.Fatalf("the other stops drawn at %v", places)
	}
	typeText(d, "k")
	if got := v.Line(3); got != "\tfor k := 0; k < n; k++ {}" {
		t.Fatalf("linked typing: %q", got)
	}
	send(key(flatte.KeyEscape))
	if s.snippet != nil || len(v.Marks()) != 0 {
		t.Fatal("Esc left the session")
	}

	d, v = snippetServer(t, "Printf(${1:format}, ${2:a})$0")
	s, send = d.State(), d.Send
	send(flatte.KeyEvent{Key: flatte.KeyUp})
	if s.snippet != nil {
		t.Fatal("the caret left the stop and the session stayed")
	}
	send(flatte.KeyEvent{Key: flatte.KeyDown})
	send(key(flatte.KeyTab))
	if got := v.Line(3); got != "\tPrintf(format\t, a)" { // back where it was: Tab types a tab
		t.Fatalf("Tab after the session ended: %q", got)
	}
}
