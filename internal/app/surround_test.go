package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/symbols"
)

func openSurroundWithForTest(t *testing.T, d *flatest.Driver[State]) {
	t.Helper()
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 't', Mod: flatte.ModAlt | flatte.ModSuper})
	d.Settle()
	if !d.State().quickFix.open {
		t.Fatal("Surround With did not open")
	}
}

func TestSurroundWithWalkSelectionAndSnippet(t *testing.T) {
	t.Parallel()
	d := templating(t, "main.go", "package main\n\nfunc f() {\n\twork()\n}\n", 3)
	s := d.State()
	f := s.currentFile()
	f.doc.Select(buffer.Pos{Line: 3, Col: 1}, buffer.Pos{Line: 3, Col: 7})
	openSurroundWithForTest(t, d)
	if frame := frameText(d.Frame()); !strings.Contains(frame, "SURROUND WITH") || !strings.Contains(frame, "if…") {
		t.Fatalf("the picker did not show its caption and first template:\n%s", frame)
	}
	clickTarget(t, d, quickFixRowPrefix+"0")
	d.Settle()
	if got, want := fileText(s), "package main\n\nfunc f() {\n\tif condition {\n\t\twork()\n\t}\n}\n"; got != want {
		t.Fatalf("surrounded:\n%q\nwant\n%q", got, want)
	}
	if got := f.doc.SelectedText(); got != "condition" {
		t.Fatalf("first template stop is %q", got)
	}
	typeText(d, "ready")
	d.Send(key(flatte.KeyTab))
	d.Settle()
	if got := f.doc.Line(3); got != "\tif ready {" {
		t.Fatalf("snippet edit = %q", got)
	}
	d.Send(cmdKey('z'))
	d.Settle()
	if got := f.doc.Line(3); got != "\tif condition {" {
		t.Fatalf("undoing stop edit = %q", got)
	}
	d.Send(cmdKey('z'))
	d.Settle()
	if got := fileText(s); got != "package main\n\nfunc f() {\n\twork()\n}\n" {
		t.Fatalf("one undo did not remove the surround:\n%q", got)
	}
}

func TestSurroundWithCurrentLineAndLanguageTemplates(t *testing.T) {
	t.Parallel()
	d := templating(t, "main.go", "package main\n\nfunc f() {\n\twork()\n}\n", 3)
	s := d.State()
	openSurroundWithForTest(t, d)
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if got, want := fileText(s), "package main\n\nfunc f() {\n\tif condition {\n\t\twork()\n\t}\n}\n"; got != want {
		t.Fatalf("current line surround:\n%q\nwant\n%q", got, want)
	}
	for lang, want := range map[string][]string{
		"go":         {"if…", "if err != nil", "for…", "func…", "block {}"},
		"javascript": {"if…", "try / catch", "for…", "function…"},
		"python":     {"if…", "try / except", "with…", "for…"},
		"rust":       {"if…", "loop", "block {}"},
		"html":       {"HTML/XML tag"},
	} {
		var got []string
		for _, template := range s.surroundTemplates(lang) {
			got = append(got, template.label)
		}
		for _, label := range want {
			if !slices.Contains(got, label) {
				t.Errorf("%s templates omit %q: %v", lang, label, got)
			}
		}
	}
}

func TestSurroundIndentUsesCachedSyntaxTreeForBlankLine(t *testing.T) {
	t.Parallel()
	d := templating(t, "main.go", "package main\nfunc f() {\n\n}\n", 2)
	s := d.State()
	f := s.currentFile()
	f.structure.tab = f.doc.Tabs().Width()
	f.structure.setParsed(symbols.Inspect(f.lang, f.doc.Text().String(), f.structure.tab), f.doc.Version())
	openSurroundWithForTest(t, d)
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if got, want := fileText(s), "package main\nfunc f() {\n\tif condition {\n\t\t\n\t}\n}\n"; got != want {
		t.Fatalf("syntax-indented surround:\n%q\nwant\n%q", got, want)
	}
}

func TestTypingQuoteOrBracketWrapsSelection(t *testing.T) {
	t.Parallel()
	d := templating(t, "main.go", "package main\n\nfunc f() {\n\tcall()\n}\n", 3)
	s := d.State()
	f := s.currentFile()
	f.doc.Select(buffer.Pos{Line: 3, Col: 1}, buffer.Pos{Line: 3, Col: 7})
	d.Send(char('"'))
	d.Settle()
	if got, want := fileText(s), "package main\n\nfunc f() {\n\t\"call()\"\n}\n"; got != want {
		t.Fatalf("quoted selection:\n%q\nwant\n%q", got, want)
	}
	d.Send(cmdKey('z'))
	d.Settle()
	if got := f.doc.Line(3); got != "\tcall()" {
		t.Fatalf("undo after wrapping: %q", got)
	}
	f.doc.Select(buffer.Pos{Line: 3, Col: 1}, buffer.Pos{Line: 3, Col: 7})
	d.Send(char('('))
	d.Settle()
	if got := f.doc.Line(3); got != "\t(call())" {
		t.Fatalf("parenthesized selection: %q", got)
	}
}
