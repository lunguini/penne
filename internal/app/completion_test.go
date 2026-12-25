package app

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"go.lsp.dev/protocol"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/symbols"
)

var ctrlSpace = flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: ' ', Mod: flatte.ModCtrl}

// suggesting opens main.go (package main, import "fmt", fmt.Println…)
// with a new last line holding typed.
func suggesting(t *testing.T, typed string, cfg func(*config.Editor)) *flatest.Driver[State] {
	t.Helper()
	d, _ := editing(t, "cmd/demo/main.go")
	d.State().settings.cfg.Editor.Suggest = config.SuggestAsked // the tests ask, unless cfg says otherwise
	if cfg != nil {
		cfg(&d.State().settings.cfg.Editor)
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModSuper})
	d.Send(key(flatte.KeyEnter))
	typeText(d, typed)
	d.Settle()
	return d
}

func lastLine(s *State) string {
	d := s.currentFile().doc
	return d.Line(d.Lines() - 1)
}

func suggested(s *State) []string {
	var out []string
	for _, h := range s.completion.hits {
		out = append(out, s.completion.items[h.Index].label)
	}
	return out
}

// ⌃Space suggests the file's words; typing filters them; Tab puts the
// chosen one in, and one ⌘Z takes it out again.
func TestSuggestWordsFilterAcceptUndo(t *testing.T) {
	t.Parallel()
	d := suggesting(t, "Pr", nil)
	s := d.State()
	if s.completion.open {
		t.Fatal("open before it was asked (suggestions show when asked)")
	}
	d.Send(ctrlSpace)
	d.Settle()
	got := suggested(s)
	if len(got) == 0 || got[0] != "Println" || !slices.Contains(got, "import") {
		t.Fatalf("suggested %v", got)
	}
	if !strings.Contains(frameText(d.Frame()), "Println") {
		t.Fatalf("no popup:\n%s", frameText(d.Frame()))
	}
	typeText(d, "i")
	d.Settle()
	if got := suggested(s); !slices.Equal(got, []string{"Println"}) {
		t.Fatalf("typing did not filter: %v", got)
	}
	d.Send(key(flatte.KeyTab))
	d.Settle()
	if got := lastLine(s); got != "Println" || s.completion.open {
		t.Fatalf("after Tab: %q, open %v", got, s.completion.open)
	}
	d.Send(cmdKey('z'))
	d.Settle()
	if got := lastLine(s); got != "Pri" {
		t.Fatalf("one ⌘Z left %q", got)
	}
}

// The menu item runs the same command, and the words source leaves out
// the word at the cursor, words of one letter and numbers.
func TestSuggestFromTheMenu(t *testing.T) {
	t.Parallel()
	d := suggesting(t, "zq 12345 x ", nil)
	d.Send(flatte.MenuEvent{ID: mSuggest})
	d.Settle()
	got := suggested(d.State())
	if !slices.Contains(got, "zq") || slices.Contains(got, "x") || slices.Contains(got, "12345") || !slices.Contains(got, "fmt") {
		t.Fatalf("suggested %v", got)
	}
	typeText(d, "qqzz")
	d.Send(ctrlSpace)
	d.Settle()
	if got := suggested(d.State()); slices.Contains(got, "qqzz") {
		t.Fatalf("the word at the cursor is suggested: %v", got)
	}
}

// Enter accepts by default, as Tab does; with Tab alone set, Enter starts
// a new line and closes the list.
func TestSuggestEnter(t *testing.T) {
	t.Parallel()
	d := suggesting(t, "Pr", nil)
	s := d.State()
	d.Send(ctrlSpace)
	d.Settle()
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.completion.open || lastLine(s) != "Println" {
		t.Fatalf("Enter: open %v, last line %q", s.completion.open, lastLine(s))
	}

	d = suggesting(t, "Pr", func(e *config.Editor) { e.SuggestAccept = config.SuggestAcceptTab })
	s = d.State()
	d.Send(ctrlSpace)
	d.Settle()
	lines := s.currentFile().doc.Lines()
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.completion.open || s.currentFile().doc.Lines() != lines+1 || lastLine(s) != "" {
		t.Fatalf("Enter with Tab alone: open %v, last line %q", s.completion.open, lastLine(s))
	}
}

// ↓ and ⌃N move down, ↑ and ⌃P up; Esc closes, and the cursor leaving
// the word closes it too.
func TestSuggestMoveAndClose(t *testing.T) {
	t.Parallel()
	d := suggesting(t, "", nil)
	s := d.State()
	d.Send(ctrlSpace)
	d.Settle()
	if len(s.completion.hits) < 3 {
		t.Fatalf("suggested %v", suggested(s))
	}
	d.Send(key(flatte.KeyDown))
	d.Send(modKey('n', flatte.ModCtrl))
	if s.completion.cursor != 2 {
		t.Fatalf("cursor %d after ↓ ⌃N", s.completion.cursor)
	}
	d.Send(modKey('p', flatte.ModCtrl))
	d.Send(key(flatte.KeyUp))
	d.Send(key(flatte.KeyUp))
	if s.completion.cursor != 0 || s.quick.open {
		t.Fatalf("cursor %d after ⌃P ↑ ↑ (launcher open %v)", s.completion.cursor, s.quick.open)
	}
	d.Send(key(flatte.KeyEscape))
	if s.completion.open || s.focused() != PaneEditor {
		t.Fatal("Esc did not close only the list")
	}
	typeText(d, "fm")
	d.Send(ctrlSpace)
	d.Settle()
	if !s.completion.open {
		t.Fatal("not open")
	}
	typeText(d, " ")
	if s.completion.open {
		t.Fatal("open after the cursor left the word")
	}
}

// With suggestions as you type, a letter opens the list; Esc keeps it
// closed for the rest of that word.
func TestSuggestAsYouType(t *testing.T) {
	t.Parallel()
	d := suggesting(t, "", func(e *config.Editor) { e.Suggest = "" })
	s := d.State()
	typeText(d, "1")
	d.Settle()
	if s.completion.open {
		t.Fatal("a number opened it")
	}
	typeText(d, " P")
	d.Settle()
	if !s.completion.open || !slices.Contains(suggested(s), "Println") {
		t.Fatalf("typing P: open %v, %v", s.completion.open, suggested(s))
	}
	d.Send(key(flatte.KeyEscape))
	typeText(d, "r")
	d.Settle()
	if s.completion.open {
		t.Fatal("reopened on the word Esc closed it on")
	}
	typeText(d, " f")
	d.Settle()
	if !s.completion.open {
		t.Fatal("a new word did not open it")
	}
}

// An answer for a request the popup is no longer waiting for is
// dropped: closed since, or asked again at another word.
func TestSuggestDropsStaleAnswers(t *testing.T) {
	t.Parallel()
	d := suggesting(t, "Pr", nil)
	s := d.State()
	d.Send(ctrlSpace)
	typeText(d, " ") // leaves the word before the answer lands
	d.Settle()
	if s.completion.open || len(s.completion.items) > 0 {
		t.Fatalf("a closed list took its answer: %v", suggested(s))
	}
	typeText(d, "fm")
	d.Send(ctrlSpace)
	seq := s.completion.seq
	d.Send(key(flatte.KeyEscape))
	typeText(d, " im")
	d.Send(ctrlSpace)
	d.Settle()
	if got := suggested(s); s.completion.seq == seq || len(got) == 0 || got[0] != "import" || slices.Contains(got, "fmt") {
		t.Fatalf("suggested %v", got)
	}
	// And the fold itself drops an older request's answer.
	s.completionAnswered(seq, completionAnswer{list: completionList{items: []completionItem{{label: "stale"}}}}, nil, flatte.Effects[State]{})
	if slices.Contains(suggested(s), "stale") {
		t.Fatal("an older answer was taken")
	}
}

func TestSuggestTimeoutLetsNextLetterAskAgain(t *testing.T) {
	t.Parallel()
	d := suggesting(t, "Pr", func(e *config.Editor) { e.Suggest = "" })
	s := d.State()
	c := &s.completion
	c.pending, c.answered = true, false
	c.items, c.hits = nil, nil
	c.seq++
	seq := c.seq
	s.completionAnswered(seq, completionAnswer{}, context.DeadlineExceeded, flatte.Effects[State]{})

	typeText(d, "i")
	d.Settle()
	if c.seq <= seq || !c.open {
		t.Fatalf("after timeout and next letter: seq=%d (was %d), open=%v", c.seq, seq, c.open)
	}
}

// Accepting at several cursors puts the word in at each whose word
// before it is the one typed, as one undo step; extra edits come along.
func TestSuggestAtEveryCursor(t *testing.T) {
	t.Parallel()
	d := suggesting(t, "Pr Pr xPr", nil)
	s := d.State()
	v := s.currentFile().doc
	last := v.Lines() - 1
	v.SetCursor(buffer.Pos{Line: last, Col: 9}, false)
	v.AddCursor(buffer.Pos{Line: last, Col: 2})
	v.AddCursor(buffer.Pos{Line: last, Col: 5}) // the primary
	d.Send(ctrlSpace)
	d.Settle()
	if len(s.completion.hits) == 0 {
		t.Fatal("nothing suggested")
	}
	s.completion.items[s.completion.hits[0].Index].extra = []textEdit{{from: buffer.Pos{}, to: buffer.Pos{}, text: "// top\n"}}
	d.Send(key(flatte.KeyTab))
	if got := lastLine(s); got != "Println Println xPr" || v.Line(0) != "// top" {
		t.Fatalf("accepted at the cursors: %q (first line %q)", got, v.Line(0))
	}
	d.Send(cmdKey('z'))
	if got := lastLine(s); got != "Pr Pr xPr" || v.Line(0) == "// top" {
		t.Fatalf("one ⌘Z left %q", got)
	}
}

// Project definitions join the words, with their kinds.
func TestWordsSourceKinds(t *testing.T) {
	t.Parallel()
	text := buffer.FromString("alpha beta\nalp")
	req := completionRequest{text: text, pos: buffer.Pos{Line: 1, Col: 3}, manual: true}
	l, err := completeWords(context.Background(), req, nil, nil, nil)
	if err != nil || len(l.items) != 1 || l.items[0].label != "alpha" || l.items[0].kind != kindText ||
		l.items[0].edit != (textEdit{from: buffer.Pos{Line: 1}, to: req.pos, text: "alpha"}) {
		t.Fatalf("%+v %v", l, err)
	}
	other := buffer.FromString("alpine")
	defs := map[string]indexedSymbolFile{"a.go": {symbols: []symbols.Symbol{{Name: "alphaFunc", Kind: symbols.KindFunction}, {Name: "alpha", Kind: symbols.KindStruct}}}}
	l, _ = completeWords(context.Background(), req, []buffer.Text{other}, defs, nil)
	var got []string
	for _, it := range l.items {
		got = append(got, it.label+":"+strconv.Itoa(int(it.kind)))
	}
	want := []string{"alpha:" + strconv.Itoa(int(kindType)), "alpine:0", "alphaFunc:" + strconv.Itoa(int(kindFunction))}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	// More words than the cap: the list is incomplete.
	var many strings.Builder
	for i := range completionCap + 5 {
		many.WriteString("w" + strconv.Itoa(i) + "x ")
	}
	l, _ = completeWords(context.Background(), completionRequest{text: buffer.FromString(many.String() + "\nw"), pos: buffer.Pos{Line: 1, Col: 1}}, nil, nil, nil)
	if !l.incomplete || len(l.items) != completionCap {
		t.Fatalf("incomplete %v with %d items", l.incomplete, len(l.items))
	}
}

// In prose (Markdown here) typing does not open suggestions, so Enter
// after a word starts a new line; ⌃Space still asks.
func TestSuggestNotAsYouTypeInProse(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	s := d.State()
	d.Send(flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModSuper})
	d.Send(key(flatte.KeyEnter))
	typeText(d, "Pe")
	d.Settle()
	if s.completion.open {
		t.Fatal("typing in Markdown opened suggestions")
	}
	d.Send(ctrlSpace)
	d.Settle()
	if !s.completion.open {
		t.Fatal("⌃Space did not ask in Markdown")
	}
}

// What a word's first characters were answered with is asked again when the
// word grew before the answer came: a server has nothing after a quote, or
// says it has more.
func TestSuggestAsksAgainWhenTypingRanAhead(t *testing.T) {
	t.Parallel()
	for name, first := range map[string]protocol.CompletionList{
		"nothing yet":  {},
		"other names":  {Items: []protocol.CompletionItem{{Label: "Zebra"}}},
		"some of them": {IsIncomplete: true, Items: []protocol.CompletionItem{{Label: "Grey"}, {Label: "Gravel"}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := lsptest.New()
			fake.CompletionTriggers = []string{`"`}
			var mu sync.Mutex
			asked := 0
			fake.Completion = func(context.Context, *protocol.CompletionParams) (protocol.CompletionResult, error) {
				mu.Lock()
				defer mu.Unlock()
				asked++
				if asked == 1 {
					return &first, nil
				}
				return &protocol.CompletionList{Items: []protocol.CompletionItem{{Label: "Greeting"}}}, nil
			}
			d := launch(t, languageFixture(t), withLanguageServer(fake))
			f := openMain(t, d)
			waitFor(t, d, "a server that completes", func(s *State) bool { return s.completingService(f) != nil })
			s := d.State()
			s.currentFile().doc.SetCursor(buffer.Pos{Line: f.doc.Lines() - 1, Col: len(f.doc.Line(f.doc.Lines() - 1))}, false)
			d.Send(key(flatte.KeyEnter))
			typeText(d, `"Gree`) // at once: nothing has been answered
			waitFor(t, d, "the suggestion", func(s *State) bool { return slices.Equal(suggested(s), []string{"Greeting"}) })
			typeText(d, "x") // nothing for it: asked once more, then closed
			waitFor(t, d, "the popup to close", func(s *State) bool { return !s.completion.open })
			d.Settle()
			mu.Lock()
			defer mu.Unlock()
			if asked > 3 {
				t.Fatalf("asked %d times", asked)
			}
		})
	}
}
