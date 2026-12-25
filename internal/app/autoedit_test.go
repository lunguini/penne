package app

import (
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/syntax"
)

// codeAt opens name holding text with the caret at line, col; suggestions
// wait to be asked, so typing is not met by a popup.
func codeAt(t *testing.T, name, text string, line, col int) *flatest.Driver[State] {
	t.Helper()
	d := launch(t, restoreRoot(t, map[string]string{name: text}))
	openAll(t, d, name)
	s := d.State()
	s.settings.cfg.Editor.Suggest = config.SuggestAsked
	f := s.currentFile()
	if !f.ready() {
		t.Fatalf("%s did not open", name)
	}
	f.doc.SetCursor(buffer.Pos{Line: line, Col: col}, false)
	return d
}

func bufferText(d *flatest.Driver[State]) string { return d.State().currentFile().doc.Text().String() }

func caretShould(t *testing.T, d *flatest.Driver[State], line, col int) {
	t.Helper()
	if got := d.State().currentFile().doc.Cursor(); got != (buffer.Pos{Line: line, Col: col}) {
		t.Fatalf("caret = %v, want %d:%d in %q", got, line, col, bufferText(d))
	}
}

func TestTypingClosesPairsAndTypesOverThem(t *testing.T) {
	t.Parallel()
	d := codeAt(t, "main.go", "package main\n\nfunc f() {\n\t\n}\n", 3, 1)
	typeText(d, `fmt.Println("hi`)
	if got := d.State().currentFile().doc.Line(3); got != "\tfmt.Println(\"hi\")" {
		t.Fatalf("while typing the line is %q, want both closers", got)
	}
	caretShould(t, d, 3, len("\tfmt.Println(\"hi"))
	typeText(d, `")`) // the closer the editor wrote is typed over, twice
	if got := d.State().currentFile().doc.Line(3); got != "\tfmt.Println(\"hi\")" {
		t.Fatalf("typing the closers gives %q, want them once", got)
	}
	caretShould(t, d, 3, len("\tfmt.Println(\"hi\")"))
	// One undo takes the whole typed line, the pairs with it.
	d.Send(cmdKey('z'))
	if got := d.State().currentFile().doc.Line(3); got != "\t" {
		t.Fatalf("one undo leaves %q, want the line as it was", got)
	}
}

func TestTypingDoesNotCloseBeforeAWordOrAfterOne(t *testing.T) {
	t.Parallel()
	d := codeAt(t, "main.go", "package main\n\nvar a = foo\nvar b = don\n", 2, len("var a = "))
	typeText(d, "(")
	if got := d.State().currentFile().doc.Line(2); got != "var a = (foo" {
		t.Fatalf("a bracket before a word: %q", got)
	}
	d.State().currentFile().doc.SetCursor(buffer.Pos{Line: 3, Col: len("var b = don")}, false)
	typeText(d, "'")
	if got := d.State().currentFile().doc.Line(3); got != "var b = don'" {
		t.Fatalf("an apostrophe after a word: %q", got)
	}
}

func TestTypingQuotesStayOpenInCommentsAndStrings(t *testing.T) {
	t.Parallel()
	d := codeAt(t, "main.go", "package main\n\n// say \nvar s = \"a \"\nvar r = 1\n", 2, len("// say "))
	typeText(d, "'")
	if got := d.State().currentFile().doc.Line(2); got != "// say '" {
		t.Fatalf("a quote in a comment: %q", got)
	}
	typeText(d, "(") // brackets close there
	if got := d.State().currentFile().doc.Line(2); got != "// say '()" {
		t.Fatalf("a bracket in a comment: %q", got)
	}
	d.State().currentFile().doc.SetCursor(buffer.Pos{Line: 3, Col: len("var s = \"a ")}, false)
	typeText(d, "'")
	if got := d.State().currentFile().doc.Line(3); got != "var s = \"a '\"" {
		t.Fatalf("a single quote inside a string: %q", got)
	}
	d.State().currentFile().doc.SetCursor(buffer.Pos{Line: 4, Col: len("var r = 1")}, false)
	typeText(d, " + '")
	if got := d.State().currentFile().doc.Line(4); got != "var r = 1 + ''" {
		t.Fatalf("a single quote in code: %q", got)
	}
}

func TestBackspaceBetweenAnEmptyPairTakesBoth(t *testing.T) {
	t.Parallel()
	d := codeAt(t, "main.go", "package main\n\nvar a = f()\nvar b = f(x)\n", 2, len("var a = f("))
	d.Send(key(flatte.KeyBackspace))
	if got := d.State().currentFile().doc.Line(2); got != "var a = f" {
		t.Fatalf("backspace in an empty pair: %q", got)
	}
	d.State().currentFile().doc.SetCursor(buffer.Pos{Line: 3, Col: len("var b = f(x")}, false)
	d.Send(key(flatte.KeyBackspace))
	if got := d.State().currentFile().doc.Line(3); got != "var b = f()" {
		t.Fatalf("backspace in a pair with something in it: %q", got)
	}
	d.Send(key(flatte.KeyBackspace))
	if got := d.State().currentFile().doc.Line(3); got != "var b = f" {
		t.Fatalf("backspace in the pair that is empty now: %q", got)
	}
}

func TestAutoCloseCanBeTurnedOff(t *testing.T) {
	t.Parallel()
	d := codeAt(t, "main.go", "package main\n\nvar a = \n", 2, len("var a = "))
	d.State().settings.cfg.Editor.NoAutoClose = true
	typeText(d, `f("x`)
	if got := d.State().currentFile().doc.Line(2); got != `var a = f("x` {
		t.Fatalf("with auto-close off: %q", got)
	}
}

func TestAutoCloseAtEveryCaretAndOverSelections(t *testing.T) {
	t.Parallel()
	d := codeAt(t, "main.go", "package main\n\nvar a = \nvar b = \n", 2, len("var a = "))
	d.State().currentFile().doc.AddCursor(buffer.Pos{Line: 3, Col: len("var b = ")})
	typeText(d, "[")
	if got := bufferText(d); got != "package main\n\nvar a = []\nvar b = []\n" && got != "package main\n\nvar a = []\nvar b = []" {
		t.Fatalf("two carets: %q", got)
	}
	d.State().currentFile().doc.Select(buffer.Pos{Line: 2, Col: len("var a = [")}, buffer.Pos{Line: 2, Col: len("var a = []")})
	typeText(d, "(")
	if got := d.State().currentFile().doc.Line(2); got != "var a = [(])" {
		t.Fatalf("a selection typed over with an opener is wrapped: %q", got)
	}
}

func TestEnterIndentsAfterAnOpenerAndSplitsAPair(t *testing.T) {
	t.Parallel()
	d := codeAt(t, "main.go", "package main\n\nfunc f() {\n\tif x {}\n\tg(\n}\n", 3, len("\tif x {"))
	d.Send(key(flatte.KeyEnter))
	if got, want := bufferText(d), "package main\n\nfunc f() {\n\tif x {\n\t\t\n\t}\n\tg(\n}\n"; got != want && got+"\n" != want {
		t.Fatalf("Enter between braces: %q", got)
	}
	caretShould(t, d, 4, 2)
	typeText(d, "y()")
	d.State().currentFile().doc.SetCursor(buffer.Pos{Line: 6, Col: len("\tg(")}, false)
	d.Send(key(flatte.KeyEnter))
	if got := d.State().currentFile().doc.Line(7); got != "\t\t" {
		t.Fatalf("Enter after an opener at a line's end indents: %q", got)
	}
	d.Send(key(flatte.KeyEnter)) // a line with only blanks keeps them
	if got := d.State().currentFile().doc.Line(8); got != "\t\t" {
		t.Fatalf("Enter on an indented line keeps its indent: %q", got)
	}
}

func TestEnterIgnoresAnOpenerInACommentAndIndentsLabelsAndPython(t *testing.T) {
	t.Parallel()
	d := codeAt(t, "main.go", "package main\n\nfunc f() {\n\tswitch x {\n\tcase 1:\n\t\tg() // {\n\t}\n}\n", 4, len("\tcase 1:"))
	d.Send(key(flatte.KeyEnter))
	if got := d.State().currentFile().doc.Line(5); got != "\t\t" {
		t.Fatalf("Enter after a case label: %q", got)
	}
	d.State().currentFile().doc.SetCursor(buffer.Pos{Line: 6, Col: len("\t\tg() // {")}, false)
	d.Send(key(flatte.KeyEnter))
	if got := d.State().currentFile().doc.Line(7); got != "\t\t" {
		t.Fatalf("Enter after a brace in a comment must only keep the indent: %q", got)
	}

	py := codeAt(t, "m.py", "def f(x):\n    if x:\n        pass\n", 1, len("    if x:"))
	py.Send(key(flatte.KeyEnter))
	if got := py.State().currentFile().doc.Line(2); got != "        " {
		t.Fatalf("Enter after a colon in Python: %q (the file indents by four spaces)", got)
	}
}

func TestSmartIndentCanBeTurnedOff(t *testing.T) {
	t.Parallel()
	d := codeAt(t, "main.go", "package main\n\nfunc f() {\n}\n", 2, len("func f() {"))
	d.State().settings.cfg.Editor.NoSmartIndent = true
	d.Send(key(flatte.KeyEnter))
	if got := d.State().currentFile().doc.Line(3); got != "" {
		t.Fatalf("with smart indent off Enter only keeps the indent, got %q", got)
	}
}

func TestClosingBraceOnABlankLineGoesBackToItsOpener(t *testing.T) {
	t.Parallel()
	d := codeAt(t, "main.go", "package main\n\nfunc f() {\n\tif x {\n\t\ty()\n\t\t\n}\n", 5, 2)
	d.State().settings.cfg.Editor.NoAutoClose = true
	typeText(d, "}")
	if got := d.State().currentFile().doc.Line(5); got != "\t}" {
		t.Fatalf("a closing brace on a blank line: %q, want it under its if", got)
	}
	caretShould(t, d, 5, 2)
	typeText(d, "\n}")
	if got := d.State().currentFile().doc.Line(6); got != "}" {
		t.Fatalf("the next brace: %q, want it at the function's indent", got)
	}
}

func TestPasteKeepsRelativeIndentation(t *testing.T) {
	t.Parallel()
	d := codeAt(t, "main.go", "package main\n\nfunc f() {\n\tif x {\n\t\t\n\t}\n}\n", 4, 2)
	d.Send(flatte.PasteEvent{Text: "\t\tfor i := range n {\n\t\t\tg(i)\n\t\t}\n"})
	want := "package main\n\nfunc f() {\n\tif x {\n\t\tfor i := range n {\n\t\t\tg(i)\n\t\t}\n\t\t\n\t}\n}\n"
	if got := bufferText(d) + "\n"; got != want {
		t.Fatalf("a block pasted at its own depth:\n%q\nwant\n%q", got, want)
	}
	// A block copied at a deeper level moves up to where it lands.
	d2 := codeAt(t, "main.go", "package main\n\nfunc f() {\n\t\n}\n", 3, 1)
	d2.Send(flatte.PasteEvent{Text: "\t\t\ta()\n\t\t\tif b {\n\t\t\t\tc()\n\t\t\t}\n"})
	if got, want := bufferText(d2)+"\n", "package main\n\nfunc f() {\n\ta()\n\tif b {\n\t\tc()\n\t}\n\t\n}\n"; got != want {
		t.Fatalf("a deeper block pasted shallower:\n%q\nwant\n%q", got, want)
	}
	// One undo takes the paste.
	d2.Send(cmdKey('z'))
	if got := bufferText(d2); strings.Contains(got, "a()") {
		t.Fatalf("undo left the paste: %q", got)
	}
}

func TestPasteOnABlankLineTakesTheDepthOfTheCodeAbove(t *testing.T) {
	t.Parallel()
	d := codeAt(t, "main.go", "package main\n\nfunc f() {\n\tif x {\n\n\t}\n}\n", 4, 0)
	d.Send(flatte.PasteEvent{Text: "a()\nb()\n"})
	if got, want := bufferText(d)+"\n", "package main\n\nfunc f() {\n\tif x {\n\t\ta()\n\t\tb()\n\t\t\n\t}\n}\n"; got != want {
		t.Fatalf("after an opener:\n%q\nwant\n%q", got, want)
	}
}

func TestPasteMidLineAndSingleLinesAreLeftAlone(t *testing.T) {
	t.Parallel()
	d := codeAt(t, "main.go", "package main\n\nvar a = \n", 2, len("var a = "))
	d.Send(flatte.PasteEvent{Text: "f(\n\t\tx,\n\t)"})
	if got, want := bufferText(d), "package main\n\nvar a = f(\n\t\tx,\n\t)"; got != want {
		t.Fatalf("a paste after code on its line:\n%q\nwant\n%q", got, want)
	}
}

func TestPasteInProseKeepsItsIndentation(t *testing.T) {
	t.Parallel()
	d := codeAt(t, "notes.txt", "a\n  b\n", 0, 1)
	d.Send(flatte.PasteEvent{Text: "\t\tx\n\t\ty\n"})
	if got, want := bufferText(d), "a\t\tx\n\t\ty\n\n  b"; got != want {
		t.Fatalf("plain text is pasted as it is: %q, want %q", got, want)
	}
}

func TestTypingAtDecisions(t *testing.T) {
	t.Parallel()
	goPairs := syntax.PairsFor("go")
	code := func() string { return "" }
	for _, c := range []struct {
		name          string
		r             rune
		before, after string
		in            string
		want          typed
	}{
		{"a bracket at the line's end", '(', "f", "", "", typedPair},
		{"a bracket before a blank", '(', "f", " x", "", typedPair},
		{"a bracket before a closer", '[', "f(", ")", "", typedPair},
		{"a bracket before a word", '(', "f", "x", "", typedPlain},
		{"a quote after a word", '\'', "don", "", "", typedPlain},
		{"a quote after a backslash", '"', `a \`, "", "", typedPlain},
		{"a quote after itself", '"', `x = "`, "", "", typedPlain},
		{"a quote in a string", '\'', `x = "a `, `"`, syntax.InString, typedPlain},
		{"a quote in a comment", '\'', "// ", "", syntax.InComment, typedPlain},
		{"a quote in code", '"', "x = ", "", "", typedPair},
		{"a bracket closes in a string", '(', `"a `, ` b"`, syntax.InString, typedPair},
		{"a closer over its own", ')', "f(a", ")", "", typedOver},
		{"a closer with its opener closed already", ')', "f(a)", ")", "", typedPlain},
		{"a closer over a nested one", ')', "f(g(a)", ")", "", typedOver},
		{"a quote closing its string", '"', `x = "a`, `"`, "", typedOver},
		{"a quote opening where one follows", '"', `x = "a" + `, `"`, "", typedPlain},
		{"a letter", 'a', "f", "", "", typedPlain},
	} {
		in := code
		if c.in != "" {
			in = func() string { return c.in }
		}
		if got, _ := typingAt(goPairs, c.r, c.before, c.after, in); got != c.want {
			t.Errorf("%s: typingAt(%q after %q before %q) = %v, want %v", c.name, c.r, c.before, c.after, got, c.want)
		}
	}
}

func TestReindentPaste(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, text, target string
		first              bool
		want               string
	}{
		{"a block from its own depth to another", "\t\ta()\n\t\t\tb()\n\t\tc()", "\t", false, "a()\n\t\tb()\n\tc()"},
		{"a block copied mid-line keeps its first line", "f(\n\t\tx,\n\t)", "\t", false, "f(\n\t\tx,\n\t)"},
		{"a block copied mid-line takes the landing depth", "f(\n\t\t\tx,\n\t\t)", "\t", false, "f(\n\t\tx,\n\t)"},
		{"at a line's start the first line takes the depth too", "a()\nb()", "\t\t", true, "\t\ta()\n\t\tb()"},
		{"blank lines stay empty", "\ta()\n\n\tb()", "", false, "a()\n\nb()"},
		{"a trailing line break leaves the depth for what follows", "\ta()\n\tb()\n", "\t", false, "a()\n\tb()\n\t"},
		{"one line is left alone", "  x", "\t", false, "  x"},
		{"mixed tabs and spaces keep what differs", "\t\ta\n\t  b", "", false, "\ta\n  b"},
	} {
		if got := reindentPaste(c.text, c.target, c.first); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

func TestFileIndentUnit(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, lang, text, want string }{
		{"tabs", "", "a\n\tb\n\t\tc", "\t"},
		{"two spaces", "", "a\n  b\n    c", "  "},
		{"four spaces", "", "a\n    b\n        c", "    "},
		{"nothing indented", "", "a\nb", ""},
		{"a deeper first indent is the step", "", "a\n      b", "      "},
		{"blank lines do not count", "", "a\n\n  \n  b", "  "},
		{"nor a block comment's", "typescript", "/**\n * a\n */\nf\n/* b\n    c */\ng", ""},
		{"nor a line comment's", "python", "a\n   # b\ndef f():\n    c", "    "},
		{"nor a tag's comment", "vue", "<!--\n   a\n-->\n<template>\n  <p>\n</template>", "  "},
		{"a comment closed on its line", "typescript", "/* a */\nf {\n  b\n}", "  "},
		{"wrapped lines", "typescript", "const a = b +\n    c\nd(e,\n  f)\ng\n    .h()", ""},
		{"attributes lined up", "vue", "<a>\n  <b c=\"d\"\n     e=\"f\">\n  <b c=\"d\"\n     e=\"f\">\n</a>", "  "},
		{"an arrow's body set in further", "typescript", "a = () =>\n    b\nc = () =>\n    d\nif {\n  e\n}", "  "},
		{"most lines", "typescript", "a {\n  b {\n    c\n  }\n}\nd {\n    e\n}", "  "},
		{"one stray tab", "typescript", "a {\n  b\n  c\n\td\n}", "  "},
		{"JSON by one", "json", "{\n \"a\": 1\n}", " "},
	} {
		if got := fileIndentUnit(buffer.FromString(c.text), c.lang); got != c.want {
			t.Errorf("%s: unit %q, want %q", c.name, got, c.want)
		}
	}
}

// TestEnterAfterOpenersAndComments walks Enter through what the line says
// (a comment mark, a bracket, a string holding either) and through what only
// the tree can tell (the lines of a raw string, a block comment): the
// indentation follows the code, not the text.
func TestEnterAfterOpenersAndComments(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, text string
		line       int
		want       string // the new line's text, after the break
	}{
		{"after a block opener", "package p\n\nfunc f() {\n", 2, "\t"},
		{"after a trailing comment on an opener", "package p\n\nfunc f() { // go\n", 2, "\t"},
		{"after a comment holding an opener", "package p\n\nfunc f() {\n\tx := 1 // {\n", 3, "\t"},
		{"after a string holding a comment mark", "package p\n\nfunc f() {\n\tx := \"// {\"\n", 3, "\t"},
		{"in a raw string, the opener is text", "package p\n\nvar s = `\nfunc f() {\n`\n", 3, ""},
		{"in a block comment, the opener is text", "package p\n\n/*\nfunc f() {\n*/\n", 3, ""},
	} {
		d := codeAt(t, "main.go", c.text, c.line, len(strings.Split(c.text, "\n")[c.line]))
		d.Send(key(flatte.KeyEnter))
		if got := d.State().currentFile().doc.Line(c.line + 1); got != c.want {
			t.Errorf("%s: the new line is %q, want %q in %q", c.name, got, c.want, bufferText(d))
		}
	}
}

// Two carets, one inside a word and one at a line's end: a quote closes at
// both or at neither, so typing the whole of it leaves none behind.
func TestQuotesAtCaretsThatDiffer(t *testing.T) {
	t.Parallel()
	d := templating(t, "main.go", "package main\n\ntype item struct {\n\tPrice int x\n\tCount int \n}\n", 4)
	s := d.State()
	v := s.currentFile().doc
	v.SetCursor(buffer.Pos{Line: 3, Col: 11}, false)
	v.AddCursor(buffer.Pos{Line: 4, Col: 11})
	typeText(d, "`json:\"a\"`")
	if got := fileText(s); !strings.Contains(got, "\tPrice int `json:\"a\"`x\n\tCount int `json:\"a\"`\n") {
		t.Errorf("typed:\n%s", got)
	}
}
