package app

import (
	"context"
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"go.lsp.dev/protocol"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/lsp/lsptest"
)

// madeFrom is text with the replacements formatWithin gives.
func madeFrom(t *testing.T, before, formatted string, ranges ...lineBlock) (string, error) {
	t.Helper()
	text := buffer.FromString(before)
	reps, err := formatWithin(context.Background(), text, buffer.FromString(formatted), ranges)
	for _, r := range slices.Backward(reps) {
		text, _ = text.Replace(r.From, r.To, r.Text)
	}
	return text.String(), err
}

func TestFormatWithinTheSelection(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, before, formatted, want string
		at                            lineBlock
		err                           error
	}{
		{"some of the changed lines", "a\n  b\n  c\nd", "a\n\tb\n\tc\nd", "a\n\tb\n  c\nd", lineBlock{0, 2}, nil},
		{"none of them", "a\n  b\nc", "a\n\tb\nc", "a\n  b\nc", lineBlock{2, 3}, nil},
		{"a blank line goes", "a\n\n\nb\n\n\nc", "a\n\nb\n\nc", "a\n\nb\n\n\nc", lineBlock{0, 4}, nil},
		{"one line becomes two", "if a {b}\nc", "if a {\n\tb\n}\nc", "if a {\n\tb\n}\nc", lineBlock{0, 1}, nil},
		{"the last lines go", "a\n\n\n", "a\n", "a\n", lineBlock{0, 4}, nil},
		{"half of a sorted list", "import \"b\"\nimport \"a\"\nx", "import \"a\"\nimport \"b\"\nx", "import \"b\"\nimport \"a\"\nx", lineBlock{0, 1}, errWholeOnly},
		{"all of a sorted list", "import \"b\"\nimport \"a\"\nx", "import \"a\"\nimport \"b\"\nx", "import \"a\"\nimport \"b\"\nx", lineBlock{0, 2}, nil},
	} {
		got, err := madeFrom(t, tc.before, tc.formatted, tc.at)
		if got != tc.want || !errors.Is(err, tc.err) {
			t.Errorf("%s: %q, %v; want %q, %v", tc.name, got, err, tc.want, tc.err)
		}
	}
}

// Whatever spaces and breaks a format moves: all of the file selected is the
// format, and the lines outside a selection stay as they are.
func TestFormatWithinKeepsTheRest(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(3, 4))
	for range 2000 {
		var before, formatted []string
		for range 1 + rng.IntN(8) {
			word := string(rune('a' + rng.IntN(4)))
			switch rng.IntN(5) {
			case 0:
				before = append(before, "  "+word+"é")
				formatted = append(formatted, "\t"+word+"é")
			case 1:
				before = append(before, "", "")
				formatted = append(formatted, "")
			case 2:
				before = append(before, word+" {"+word+"}")
				formatted = append(formatted, word+" {", "\t"+word, "}")
			default:
				before = append(before, word)
				formatted = append(formatted, word)
			}
		}
		b, f := strings.Join(before, "\n"), strings.Join(formatted, "\n")
		if got, err := madeFrom(t, b, f, lineBlock{0, len(before)}); got != f || err != nil {
			t.Fatalf("%q as %q gave %q, %v", b, f, got, err)
		}
		from := rng.IntN(len(before))
		end := from + 1 + rng.IntN(len(before)-from)
		got, err := madeFrom(t, b, f, lineBlock{from, end})
		if err != nil {
			continue
		}
		lines := strings.Split(got, "\n")
		if !slices.Equal(lines[:from], before[:from]) || !slices.Equal(lines[len(lines)-(len(before)-end):], before[end:]) {
			t.Fatalf("%q as %q, lines %d to %d, gave %q", b, f, from, end, got)
		}
	}
}

// ⌥⌘L with a selection asks for its lines alone, keeps the selection on its
// text and is one undo step.
func TestReformatSelection(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Formats = true
	var asked *protocol.DocumentRangeFormattingParams
	fake.RangeFormatting = func(_ context.Context, params *protocol.DocumentRangeFormattingParams) ([]protocol.TextEdit, error) {
		asked = params
		return []protocol.TextEdit{protoEdit(4, 0, 4, 1, "    ")}, nil
	}
	d := launch(t, languageFixture(t), withLanguageServer(fake))
	openMain(t, d)
	waitFor(t, d, "the server", func(s *State) bool { return s.offersFor(s.currentFile().openFile).RangeFormatting })
	s := d.State()
	s.settings.cfg.Keymap.Preset = "intellij"
	s.resolveKeys()
	f := s.currentFile()
	f.doc.SetCursor(buffer.Pos{Line: 5, Col: 0}, false)
	f.doc.SetCursor(buffer.Pos{Line: 4, Col: 1}, true) // upwards
	d.Send(cmdKey('l', flatte.ModAlt))
	waitFor(t, d, "the formatted line", func(*State) bool { return strings.HasPrefix(f.doc.Line(4), "    return") })
	if want := appRange(4, 0, 4, uint32(len("\treturn Greeting + \", \" + name"))); asked.Range != want {
		t.Fatalf("asked for %+v, want %+v", asked.Range, want)
	}
	if n := len(fake.Messages(protocol.MethodTextDocumentFormatting)); n != 0 {
		t.Fatal("the whole file was asked for too")
	}
	if a, c := f.doc.Anchor(), f.doc.Cursor(); a != (buffer.Pos{Line: 5}) || c.Line != 4 || c.Col > 4 {
		t.Fatalf("the selection is now from %+v to %+v", a, c)
	}
	d.Send(cmdKey('z'))
	if got := f.doc.Line(4); got != "\treturn Greeting + \", \" + name" {
		t.Fatalf("undo: %q", got)
	}
}

// gopls formats whole files only: the selected lines still are the only ones
// that change, twice in a row.
func TestReformatSelectionGopls(t *testing.T) {
	t.Parallel()
	d, f := goplsMain(t, "package main\n\nfunc a( ) {\n|  println( 1 )\n    println(2 )|\n  println( 3 )\n}\n\nfunc main() { a( ) }\n")
	for range 2 {
		d.Send(cmdKey('l', flatte.ModAlt))
		waitFor(t, d, "the format", func(*State) bool { return f.doc.Line(4) == "\tprintln(2)" })
		d.Settle()
	}
	want := "package main\n\nfunc a( ) {\n\tprintln(1)\n\tprintln(2)\n  println( 3 )\n}\n\nfunc main() { a( ) }"
	if got := strings.TrimSuffix(f.doc.Text().String(), "\n"); got != want {
		t.Fatalf("got\n%s", got)
	}
	waitFor(t, d, "word of nothing to do", func(s *State) bool { return s.notice == "Already formatted" })
}

// A whole document for an answer changes what differs, so the caret stays on
// its text.
func TestWholeDocumentFormat(t *testing.T) {
	t.Parallel()
	fake := lsptest.New()
	fake.Formats = true
	fake.Formatting = func(context.Context, *protocol.DocumentFormattingParams) ([]protocol.TextEdit, error) {
		return []protocol.TextEdit{protoEdit(0, 0, 6, 0, "package main\n\nconst Greeting = \"hello\"\n\nfunc greet(name string) string {\n\treturn Greeting + name\n}\n")}, nil
	}
	d := launch(t, languageFixture(t), withLanguageServer(fake))
	f := openMain(t, d)
	waitFor(t, d, "the language server", func(s *State) bool { return f.lspVersion > 0 })
	view := d.State().currentFile().doc
	view.SetCursor(buffer.Pos{Line: 3, Col: 7}, false)
	d.Send(flatte.MenuEvent{ID: mReformat})
	waitFor(t, d, "the format", func(*State) bool { return f.doc.Line(5) == "\treturn Greeting + name" })
	if got := view.Cursor(); got != (buffer.Pos{Line: 4, Col: 7}) {
		t.Fatalf("the caret went to %+v", got)
	}
}
