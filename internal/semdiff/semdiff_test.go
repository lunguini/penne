package semdiff

import (
	"context"
	"math/rand"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/penne/internal/diff"
)

func compareText(lang, a, b string) Result {
	al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
	return Compare(context.Background(), lang, al, bl, diff.Lines(al, bl))
}

func TestAmbiguousChangesKeepTextDiff(t *testing.T) {
	tests := []struct{ name, lang, old, new string }{
		{"dedent and comment", "python", "if ok:\n    run()\n    grant() # old", "if ok:\n    run()\ngrant() # new"},
		{"tab indent", "python", "if ok:\n    run()\n    grant()", "if ok:\n    run()\n\tgrant()"},
		{"automatic semicolon", "javascript", "function f() { return /* old */ 1; }", "function f() { return /* new\n*/ 1; }"},
		{"regex", "javascript", "const r = / /;", "const r = /  /;"},
		{"jsx", "javascript", "const x = <p>{a} {b}</p>;", "const x = <p>{a}{b}</p>;"},
		{"character", "c", "int x = ' ';", "int x = '\t';"},
		{"heredoc", "php", "<?php\n$x = <<<A\n{$a} {$b}\nA;", "<?php\n$x = <<<A\n{$a}  {$b}\nA;"},
		{"command", "ruby", "x = `#{a} #{b}`", "x = `#{a}#{b}`"},
		{"attribute", "html", "<input value=\" \">", "<input value=\"  \">"},
		{"media query", "css", "@media screen and (color) {}", "@media screen and(color) {}"},
		{"calc", "css", "p { width: calc(100% - 2px); }", "p { width: calc(100%- 2px); }"},
		{"quoted key", "toml", "[\"my key\"]\na = 1", "[\"my  key\"]\na = 1"},
		{"embed", "go", "package p\n//go:embed a.txt\nvar data string", "package p\n//go:embed b.txt\nvar data string"},
		{"directive spacing", "go", "package p\n//go:noinline\nfunc f() {}", "package p\n// go:noinline\nfunc f() {}"},
		{"cgo preamble", "go", "package p\n/* int f(void) { return 1; } */\nimport \"C\"", "package p\n/* int f(void) { return 2; } */\nimport \"C\""},
		{"semicolon by line break", "javascript", "function f() { return a + b; }", "function f() { return a\n + b; }"},
		{"broken return", "go", "package p\nfunc f() { g(); h() }", "package p\nfunc f() { g()\n h() }"},
		{"jsx directive", "javascript", "/* @jsx h */\nf();", "/* @jsx g */\nf();"},
		{"doc test", "rust", "/// ```\n/// assert!(true);\n/// ```\nfn f() {}", "/// ```\n/// assert!(false);\n/// ```\nfn f() {}"},
		{"ssi", "html", "<!--#include virtual=\"a.html\" -->", "<!--#include virtual=\"b.html\" -->"},
		{"encoding", "python", "# -*- coding: latin-1 -*-\nx = 'é'", "# -*- coding: utf-8 -*-\nx = 'é'"},
		{"line splice", "c", "// comment \\\nint x;\nint y;", "// comment\nint x;\nint y;"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := compareText(tt.lang, tt.old, tt.new)
			for _, change := range got.Changes {
				if change.Formatting || change.Comments {
					t.Fatalf("unsafe label: %+v", change)
				}
			}
		})
	}
}

func TestDeepSyntaxUsesBoundedMemory(t *testing.T) {
	line := "x = " + strings.Repeat("(", 4000) + "1" + strings.Repeat(")", 4000)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got := compareText("python", line, line+" ")
	runtime.ReadMemStats(&after)
	if used := after.TotalAlloc - before.TotalAlloc; used > 64<<20 {
		t.Fatalf("deep syntax allocated %d MiB (result %v, %q)", used>>20, got.OK, got.Why)
	}
}

func TestCompareEqualAndFormatting(t *testing.T) {
	if got := compareText("go", "package p\nfunc f(){return 1}", "package p\nfunc f(){return 1}"); !got.OK || len(got.Changes) != 0 || got.Why != "" {
		t.Fatalf("equal: %+v", got)
	}
	got := compareText("go", "package p\nfunc f(){return 1}", "package p\nfunc f() { return 1 }")
	if !got.OK || len(got.Changes) != 1 || !got.Changes[0].Formatting {
		t.Fatalf("format: %+v", got)
	}
	if got.Changes[0].Symbol != "f" {
		t.Fatalf("change symbol = %q", got.Changes[0].Symbol)
	}
}

func TestFormattingRequiresSameTokensAndStructure(t *testing.T) {
	// False where whitespace can have meaning the tree does not show.
	tests := []struct {
		name, lang, a, b string
		format           bool
	}{
		{"go newline semicolon", "go", "package p\nfunc f(){ return\n1 }", "package p\nfunc f(){ return 1 }", false},
		{"python nesting", "python", "def f():\n    if ok:\n        run()", "def f():\n        if ok:\n    run()", false},
		{"javascript asi", "javascript", "function f(){ return\nvalue }", "function f(){ return value }", false},
		{"string text", "javascript", "const x = " + string(rune(96)) + "a b" + string(rune(96)), "const x = " + string(rune(96)) + "a  b" + string(rune(96)), false},
		{"tsx text", "tsx", "const x = <div>hello world</div>", "const x = <div>hello  world</div>", false},
		{"tsx spacing", "tsx", "const x=<div id=\"x\">hello</div>", "const x = <div id = \"x\">hello</div>", false},
		{"javascript spacing", "javascript", "function f(){return 1}", "function f() { return 1 }", true},
		{"rust spacing", "rust", "fn f(){let x=1;}", "fn f() { let x = 1; }", false},
		{"java spacing", "java", "class A{int f(){return 1;}}", "class A { int f() { return 1; } }", true},
		{"c spacing", "c", "int f(){return 1;}", "int f() { return 1; }", false},
		{"cpp spacing", "cpp", "int f(){return 1;}", "int f() { return 1; }", false},
		{"go wrapping", "go", "package p\nfunc f() int { return g(1, 2) }", "package p\nfunc f() int {\n\treturn g(1,\n\t\t2)\n}", true},
		{"csharp spacing", "c_sharp", "class A{int F(){return 1;}}", "class A { int F() { return 1; } }", true},
		{"ruby spacing", "ruby", "def f(x)\nx+1\nend", "def f(x)\n  x + 1\nend", false},
		{"php spacing", "php", "<?php function f(){return 1;}", "<?php function f() { return 1; }", false},
		{"swift spacing", "swift", "func f()->Int{return 1}", "func f() -> Int { return 1 }", false},
		{"kotlin spacing", "kotlin", "fun f():Int{return 1}", "fun f(): Int { return 1 }", false},
		{"typescript spacing", "typescript", "function f(x:number){return x+1}", "function f(x: number) { return x + 1 }", true},
		{"python spacing", "python", "def f():\n    return 1", "def f():\n    return   1", false},
		{"json spacing", "json", "{\"a\":[1,2]}", "{\n  \"a\": [1, 2]\n}", true},
		{"toml spacing", "toml", "[x]\na=1", "[x]\na = 1", false},
		{"html text whitespace", "html", "<p><b>x</b></p>", "<p>\n  <b>x</b>\n</p>", false},
		{"html attribute spacing", "html", "<p id=\"x\">x</p>", "<p id = \"x\">x</p>", false},
		{"css spacing", "css", "a{color:red}", "a { color : red }", false},
		{"json string whitespace", "json", "{\"x\":\"a b\"}", "{\"x\":\"a  b\"}", false},
		{"toml string whitespace", "toml", "x=\"a b\"", "x=\"a  b\"", false},
		{"css string whitespace", "css", "a{x:\"a b\"}", "a{x:\"a  b\"}", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := compareText(tt.lang, tt.a, tt.b)
			if !got.OK {
				t.Fatalf("Compare failed: %+v", got)
			}
			if len(got.Changes) == 0 || got.Changes[0].Formatting != tt.format {
				t.Fatalf("Formatting = %v, want %v; changes=%+v", len(got.Changes) > 0 && got.Changes[0].Formatting, tt.format, got.Changes)
			}
		})
	}
}

func TestTokenEditsAreNotFormattingAcrossLanguages(t *testing.T) {
	tests := []struct {
		lang, old, new string
	}{
		{"go", "package p\nvar x = 1", "package p\nvar x = 2"},
		{"javascript", "const x = 1", "const x = 2"},
		{"typescript", "const x: number = 1", "const x: number = 2"},
		{"tsx", "const x = <div>{1}</div>", "const x = <div>{2}</div>"},
		{"python", "x = 1", "x = 2"},
		{"rust", "const X: i32 = 1;", "const X: i32 = 2;"},
		{"java", "class A { int x = 1; }", "class A { int x = 2; }"},
		{"c", "int x = 1;", "int x = 2;"},
		{"cpp", "int x = 1;", "int x = 2;"},
		{"c_sharp", "class A { int x = 1; }", "class A { int x = 2; }"},
		{"ruby", "x = 1", "x = 2"},
		{"php", "<?php $x = 1;", "<?php $x = 2;"},
		{"swift", "let x = 1", "let x = 2"},
		{"kotlin", "val x = 1", "val x = 2"},
		{"json", "{\"x\":1}", "{\"x\":2}"},
		{"toml", "x=1", "x=2"},
		{"html", "<p>one</p>", "<p>two</p>"},
		{"css", "a{color:red}", "a{color:blue}"},
	}
	for _, tt := range tests {
		t.Run(tt.lang, func(t *testing.T) {
			got := compareText(tt.lang, tt.old, tt.new)
			if !got.OK {
				t.Fatalf("Compare: %+v", got)
			}
			if len(got.Changes) == 0 || got.Changes[0].Formatting {
				t.Fatalf("token edit was formatting: %+v", got.Changes)
			}
		})
	}
}

func TestMarksPairsCommentsAndSymbols(t *testing.T) {
	old := "package p\nfunc f() {\n\treturn 1 // old\n}"
	new := "package p\nfunc f() {\n    return 2 // new\n}"
	got := compareText("go", old, new)
	if !got.OK || len(got.Changes) != 1 || got.Changes[0].Formatting || got.Changes[0].Comments {
		t.Fatalf("comment/change: %+v", got)
	}
	if got.Changes[0].Symbol != "f" {
		t.Fatalf("symbol = %q", got.Changes[0].Symbol)
	}
	if len(got.Pairs) != 1 || got.Pairs[2] != 2 {
		t.Fatalf("pairs = %v", got.Pairs)
	}
	if ranges := got.Marks[1][2]; len(ranges) == 0 {
		t.Fatalf("new line marks missing: %v", got.Marks[1])
	}
	for side := range got.Marks {
		for line, ranges := range got.Marks[side] {
			text := strings.Split([]string{old, new}[side], "\n")[line]
			for _, r := range ranges {
				if r[0] < 0 || r[1] > len(text) || r[0] >= r[1] || !runeBoundary(text, r[0]) || !runeBoundary(text, r[1]) {
					t.Fatalf("bad range side %d line %d: %v in %q", side, line, r, text)
				}
			}
		}
	}
}

func TestMultilineTokensAndUnicodeMarks(t *testing.T) {
	old := "package p\n/* start\nold text\nsame text\nend */\nvar café = \"🙂\""
	new := "package p\n/* start\nnew text\nsame text\nend */\nvar café = \"🙃\""
	got := compareText("go", old, new)
	if !got.OK {
		t.Fatalf("Compare: %+v", got)
	}
	if len(got.Changes) != 2 || !got.Changes[0].Comments || got.Changes[0].Formatting {
		t.Fatalf("comment change: %+v", got.Changes)
	}
	if len(got.Marks[0]) != 2 || len(got.Marks[0][2]) != 1 {
		t.Fatalf("multi-line comment marks should touch only the differing line: %v", got.Marks[0])
	}
	if len(got.Marks[0][5]) != 1 || len(got.Marks[1][5]) != 1 {
		t.Fatalf("unicode literal marks: old=%v new=%v", got.Marks[0][5], got.Marks[1][5])
	}
}

func TestCommentsAndRenames(t *testing.T) {
	comments := compareText("go", "package p\nfunc f(){ return 1 // old\n}", "package p\nfunc f(){ return 1 // new\n}")
	if !comments.OK || len(comments.Changes) != 1 || !comments.Changes[0].Comments || comments.Changes[0].Formatting {
		t.Fatalf("comments: %+v", comments)
	}
	rename := compareText("go", "package p\nfunc oldName() int { return 1 }\nfunc use(){ oldName() }", "package p\nfunc newName() int { return 1 }\nfunc use(){ newName() }")
	if !rename.OK || len(rename.Renames) != 1 || rename.Renames[0].From != "oldName" || rename.Renames[0].To != "newName" || rename.Renames[0].Count < 2 {
		t.Fatalf("renames: %+v", rename.Renames)
	}
	declared := compareText("go", "package p\nfunc oldName() int { return 1 }", "package p\nfunc newName() int { return 1 }")
	if len(declared.Renames) != 1 || declared.Renames[0].Count != 1 {
		t.Fatalf("declared symbol rename: %+v", declared.Renames)
	}
	reused := compareText("go", "package p\nfunc oldName() {}\nfunc use(){ oldName() }", "package p\nfunc newName() {}\nfunc oldName() {}")
	if len(reused.Renames) != 0 {
		t.Fatalf("rename despite old identifier still present: %+v", reused.Renames)
	}
	conflict := compareText("go", "package p\nfunc f(){ oldName(); oldName() }", "package p\nfunc f(){ newName(); otherName() }")
	if len(conflict.Renames) != 0 {
		t.Fatalf("inconsistent rename: %+v", conflict.Renames)
	}
}

func TestUnsupportedAndInvalidOps(t *testing.T) {
	for _, lang := range []string{"markdown", "yaml", "make", "plain", "csv", "diff", "gitcommit"} {
		if got := compareText(lang, "a", "b"); got.Why != "language not supported" || got.OK {
			t.Errorf("%s: %+v", lang, got)
		}
	}
	got := Compare(context.Background(), "go", []string{"a"}, []string{"b"}, []diff.Op{{Kind: diff.Equal, A0: 0, A1: 1, B0: 0, B1: 1}})
	if got.Why != "does not parse" || got.OK {
		t.Fatalf("invalid ops: %+v", got)
	}
}

func TestErrorRegionOnlyGetsWordMarks(t *testing.T) {
	got := compareText("go", "package p\nfunc f() {\n  return 1\n}", "package p\nfunc f() {\n  return (\n}")
	if !got.OK || len(got.Changes) != 1 || got.Changes[0].Formatting || got.Changes[0].Comments || got.Changes[0].Symbol != "" || len(got.Pairs) != 0 || len(got.Moves) != 0 || len(got.Renames) != 0 || len(got.Symbols) != 0 {
		t.Fatalf("error region labeled: %+v", got)
	}
	malformed := strings.Repeat("func ( { return ( }\\n", 100)
	if bad := compareText("go", malformed, malformed+"x"); bad.Why != "does not parse" || bad.OK {
		t.Fatalf("whole-file parse errors: %+v", bad)
	}
}

func TestLimitsAndCancellation(t *testing.T) {
	large := strings.Repeat("x", maxBytes+1)
	got := Compare(context.Background(), "go", []string{large}, []string{"x"}, nil)
	if got.Why != "too large" {
		t.Fatalf("size limit: %+v", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got = Compare(ctx, "go", []string{"package p"}, []string{"package p"}, []diff.Op{{Kind: diff.Equal, A0: 0, A1: 1, B0: 0, B1: 1}})
	if got.OK || got.Why != "" || len(got.Changes) != 0 {
		t.Fatalf("cancelled: %+v", got)
	}
}

func TestParseTimeoutStopsEarly(t *testing.T) {
	oldTimeout := parseTimeout
	parseTimeout = time.Microsecond
	defer func() { parseTimeout = oldTimeout }()
	source := "package p\nvar x = []int{" + strings.Repeat("1,", 20_000) + "1}"
	lines := strings.Split(source, "\n")
	got := Compare(context.Background(), "go", lines, []string{"package p", "var x = []int{}"}, diff.Lines(lines, []string{"package p", "var x = []int{}"}))
	if got.OK || got.Why != "does not parse" {
		t.Fatalf("timeout result: %+v", got)
	}
}

func TestWholeFileChanges(t *testing.T) {
	add := Compare(context.Background(), "go", nil, []string{"package p", "func f() {}"}, diff.Lines(nil, []string{"package p", "func f() {}"}))
	if !add.OK || len(add.Changes) != 1 || len(add.Symbols) == 0 || add.Symbols[0].What != Added {
		t.Fatalf("add: %+v", add)
	}
	del := Compare(context.Background(), "go", []string{"package p", "func f() {}"}, nil, diff.Lines([]string{"package p", "func f() {}"}, nil))
	if !del.OK || len(del.Changes) != 1 || len(del.Symbols) == 0 || del.Symbols[0].What != Removed {
		t.Fatalf("delete: %+v", del)
	}
}

func TestSymbolFormattingAndOverloads(t *testing.T) {
	formatted := compareText("go", "package p\nfunc f(){return 1}", "package p\nfunc f() { return 1 }")
	if len(formatted.Symbols) != 1 || formatted.Symbols[0].What != Reformatted {
		t.Fatalf("formatted symbol: %+v", formatted.Symbols)
	}
	old := "class A {\n int f(int x) { return 1; }\n int f(String x) { return 2; }\n}"
	new := "class A {\n int f(int x) { return 1; }\n int f(String x) { return 3; }\n}"
	overloads := compareText("java", old, new)
	if !overloads.OK || len(overloads.Symbols) != 1 || overloads.Symbols[0].What != Modified || overloads.Symbols[0].Kind != "method" {
		t.Fatalf("overloads: %+v", overloads.Symbols)
	}
}

func TestSymbolsAndMoves(t *testing.T) {
	old := "package p\nfunc first() {\n x := 1\n _ = x\n}\nfunc second() {}"
	new := "package p\nfunc second() {}\nfunc first() {\n x := 1\n _ = x\n}"
	got := compareText("go", old, new)
	if !got.OK || len(got.Moves) != 1 || got.Moves[0].Name != "second" || got.Moves[0].Edited {
		t.Fatalf("symbol move: %+v", got)
	}
	if len(got.Changes) < 2 || len(got.Changes[0].From) == 0 || len(got.Changes[len(got.Changes)-1].To) == 0 {
		hasFrom, hasTo := false, false
		for _, change := range got.Changes {
			hasFrom = hasFrom || len(change.From) > 0
			hasTo = hasTo || len(change.To) > 0
		}
		if !hasFrom || !hasTo {
			t.Fatalf("move links: %+v", got.Changes)
		}
	}
	foundMoved := false
	for _, symbol := range got.Symbols {
		foundMoved = foundMoved || symbol.Name == "second" && symbol.What == Moved
	}
	if !foundMoved {
		t.Fatalf("moved symbol missing: %+v", got.Symbols)
	}

	commentsOld := "package p\nfunc f() {\n x := 0\n _ = 1\n _ = 2\n _ = 3\n y := 4\n z := 5\n w := 6\n q := 7\n r := 8\n _ = x\n _ = y\n _ = z\n _ = w\n _ = q\n _ = r\n}"
	commentsNew := "package p\nfunc f() {\n x := 0\n y := 4\n z := 5\n w := 6\n q := 7\n r := 8\n _ = 1\n _ = 2\n _ = 3\n _ = x\n _ = y\n _ = z\n _ = w\n _ = q\n _ = r\n}"
	run := compareText("go", commentsOld, commentsNew)
	if !run.OK || len(run.Moves) != 1 || run.Moves[0].Name != "" {
		t.Fatalf("line run move: %+v", run)
	}
	copy := compareText("go", commentsOld, "package p\nfunc f() {\n x := 0\n _ = 1\n _ = 2\n _ = 3\n y := 4\n z := 5\n w := 6\n q := 7\n r := 8\n _ = 1\n _ = 2\n _ = 3\n _ = x\n _ = y\n _ = z\n _ = w\n _ = q\n _ = r\n}")
	if len(copy.Moves) != 0 {
		t.Fatalf("copy reported as move: %+v", copy.Moves)
	}

	editedOld := "package p\nfunc first() int { return 1 }\nfunc second() int { return 2 }"
	editedNew := "package p\nfunc second() int { return 2 }\nfunc first() int { return 3 }"
	edited := compareText("go", editedOld, editedNew)
	foundEdited := false
	for _, move := range edited.Moves {
		foundEdited = foundEdited || move.Name == "first" && move.Edited
	}
	if !foundEdited {
		t.Fatalf("edited move missing: %+v", edited.Moves)
	}
}

func TestNestedSymbolOnlyReportsChangedChild(t *testing.T) {
	old := "def outer():\n    def inner():\n        return 1\n    return inner()"
	new := "def outer():\n    def inner():\n        return 2\n    return inner()"
	got := compareText("python", old, new)
	if !got.OK {
		t.Fatalf("Compare: %+v", got)
	}
	if len(got.Symbols) != 1 || got.Symbols[0].Name != "outer.inner" || got.Symbols[0].What != Modified {
		t.Fatalf("symbols: %+v", got.Symbols)
	}
}

func TestGoTypesMethodsAndFields(t *testing.T) {
	old := "package p\ntype T struct { X int }\nfunc (t *T) M() int { return 1 }"
	new := "package p\ntype T struct { X string }\nfunc (t *T) M() int { return 2 }"
	got := compareText("go", old, new)
	if !got.OK {
		t.Fatalf("Compare: %+v", got)
	}
	foundType, foundMethod, foundField := false, false, false
	for _, symbol := range got.Symbols {
		foundType = foundType || symbol.Kind == "type" && symbol.Name == "T" && symbol.What == Modified
		foundMethod = foundMethod || symbol.Kind == "method" && strings.HasSuffix(symbol.Name, ".M") && symbol.What == Modified
		foundField = foundField || symbol.Name == "X"
	}
	if !foundType || !foundMethod || foundField {
		t.Fatalf("symbols: %+v", got.Symbols)
	}
}

func TestRandomGoRelayoutAndTokenEdits(t *testing.T) {
	tokens := []string{"func", "f", "(", "x", "int", ")", "int", "{", "y", ":=", "x", "+", "1", ";", "return", "y", "}"}
	base := "package p\n" + strings.Join(tokens, " ")
	for seed := int64(0); seed < 40; seed++ {
		random := rand.New(rand.NewSource(seed))
		var body strings.Builder
		for i, token := range tokens {
			body.WriteString(token)
			if i+1 == len(tokens) {
				continue
			}
			left, right := token[len(token)-1], tokens[i+1][0]
			spaces := random.Intn(4)
			if isWordByte(left) && isWordByte(right) && spaces == 0 {
				spaces = 1
			}
			body.WriteString(strings.Repeat(" ", spaces))
		}
		relayout := "package p\n" + body.String()
		got := compareText("go", base, relayout)
		if !got.OK || len(got.Changes) == 0 || !got.Changes[0].Formatting {
			t.Fatalf("seed %d relayout: %+v", seed, got)
		}
	}
	edited := compareText("go", base, strings.Replace(base, "+ 1", "+ 2", 1))
	if len(edited.Changes) == 0 || edited.Changes[0].Formatting {
		t.Fatalf("token edit classified as formatting: %+v", edited.Changes)
	}
}

func isWordByte(b byte) bool {
	return b == '_' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9'
}

func TestLargeTokenLimitAndActiveCancellation(t *testing.T) {
	numbers := strings.Repeat("1,", maxTokens/2+20) + "1}"
	source := "package p\nvar x = []int{" + numbers
	oldLines := strings.Split(source, "\n")
	newLines := []string{"package p", "var x = []int{}"}
	var got Result
	func() {
		oldTimeout := parseTimeout
		parseTimeout = 10 * time.Second
		defer func() { parseTimeout = oldTimeout }()
		got = Compare(context.Background(), "go", oldLines, newLines, diff.Lines(oldLines, newLines))
	}()
	if got.Why != "too large" {
		t.Fatalf("token limit: %s", got.Why)
	}

	cancelSource := "package p\nvar x = []int{" + strings.Repeat("1,", 30_000) + "1}"
	cancelLines := strings.Split(cancelSource, "\n")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	start := time.Now()
	cancelled := Compare(ctx, "go", cancelLines, []string{"package p", "var x = []int{}"}, diff.Lines(cancelLines, []string{"package p", "var x = []int{}"}))
	if cancelled.OK || cancelled.Why != "" {
		t.Fatalf("active cancellation: %+v", cancelled)
	}
	if time.Since(start) > 2*parseTimeout {
		t.Fatalf("cancellation took too long: %s", time.Since(start))
	}
}

func BenchmarkCompare3kGo100(b *testing.B) {
	oldLines := make([]string, 3001)
	newLines := make([]string, 3001)
	oldLines[0], newLines[0] = "package p", "package p"
	for i := 0; i < 3000; i++ {
		oldLines[i+1] = "func F" + strconv.Itoa(i) + "() int { return " + strconv.Itoa(i) + " }"
		value := i
		if i < 100 {
			value += 5000
		}
		newLines[i+1] = "func F" + strconv.Itoa(i) + "() int { return " + strconv.Itoa(value) + " }"
	}
	ops := diff.Lines(oldLines, newLines)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		result := Compare(context.Background(), "go", oldLines, newLines, ops)
		if !result.OK {
			b.Fatalf("Compare: %+v", result)
		}
	}
}

func FuzzCompare(f *testing.F) {
	f.Add("package p\nfunc f(){return 1}", "package p\nfunc f() { return 1 }")
	f.Add("", "x")
	f.Fuzz(func(t *testing.T, a, b string) {
		if len(a) > 2048 || len(b) > 2048 {
			t.Skip()
		}
		al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
		got := Compare(context.Background(), "go", al, bl, diff.Lines(al, bl))
		if got.Why != "" || !got.OK {
			return
		}
		expected, valid := changesFromOps(testBudget(), al, bl, diff.Lines(al, bl))
		if !valid || len(got.Changes) != len(expected) {
			t.Fatalf("changes do not match ops: got=%+v want=%+v", got.Changes, expected)
		}
		for i := range expected {
			if got.Changes[i].A0 != expected[i].A0 || got.Changes[i].A1 != expected[i].A1 || got.Changes[i].B0 != expected[i].B0 || got.Changes[i].B1 != expected[i].B1 {
				t.Fatalf("change %d mismatch: got=%+v want=%+v", i, got.Changes[i], expected[i])
			}
		}
		lastA, lastB := -1, -1
		keys := make([]int, 0, len(got.Pairs))
		for aLine := range got.Pairs {
			keys = append(keys, aLine)
		}
		sort.Ints(keys)
		for _, aLine := range keys {
			bLine := got.Pairs[aLine]
			if aLine <= lastA || bLine <= lastB {
				t.Fatalf("pairs not monotonic: %v", got.Pairs)
			}
			lastA, lastB = aLine, bLine
		}
		for side, lines := range [][]string{al, bl} {
			for line, ranges := range got.Marks[side] {
				if line < 0 || line >= len(lines) {
					t.Fatalf("mark line out of bounds: %d", line)
				}
				for _, r := range ranges {
					if r[0] < 0 || r[0] >= r[1] || r[1] > len(lines[line]) || !runeBoundary(lines[line], r[0]) || !runeBoundary(lines[line], r[1]) {
						t.Fatalf("invalid range %v in %q", r, lines[line])
					}
				}
			}
		}
	})
}

// A function that moved past one that was edited: the move is a move though
// the line diff matches their closing brackets, and the edit is compared
// with what it was.
func TestMoveBesideAnEdit(t *testing.T) {
	a := strings.Split("package a\n\nfunc Load(limit int) int {\n\tif limit > 3 {\n\t\treturn limit\n\t}\n\treturn limit + 1\n}\n\nfunc gap() {}\n\nfunc gap2() {}\n\nfunc gap3() {}\n\nfunc gap4() {}\n\nfunc gap5() {}\n\nfunc Moved(a, b int) int {\n\tc := a + b\n\td := c * 2\n\tprintln(d)\n\treturn d\n}\n", "\n")
	b := strings.Split("package a\n\nfunc Moved(a, b int) int {\n\tc := a + b\n\td := c * 2\n\tprintln(d)\n\treturn d\n}\n\nfunc Load(maxItems int) int {\n\tif maxItems > 3 {\n\t\treturn maxItems\n\t}\n\treturn maxItems + 1\n}\n\nfunc gap() {}\n\nfunc gap2() {}\n\nfunc gap3() {}\n\nfunc gap4() {}\n\nfunc gap5() {}\n", "\n")
	r := Compare(context.Background(), "go", a, b, diff.Tidy(a, diff.Lines(a, b)))
	if len(r.Moves) != 1 || r.Moves[0].Name != "Moved" || r.Moves[0].Edited {
		t.Fatalf("moves %+v of %+v", r.Moves, r.Changes)
	}
	if len(r.Renames) != 1 || r.Renames[0].From != "limit" || r.Renames[0].To != "maxItems" {
		t.Fatalf("renames %+v", r.Renames)
	}
	if got := r.Pairs[2]; got != 9 {
		t.Fatalf("Load is beside line %d: %+v", got, r.Pairs)
	}
	for line := r.Moves[0].B0; line < r.Moves[0].B1; line++ {
		if marks, ok := r.Marks[1][line]; !ok || len(marks) > 0 {
			t.Fatalf("moved line %d is marked %v", line, marks)
		}
	}
}

func TestEditedCommentsPair(t *testing.T) {
	a := strings.Split("package a\n\n// Load reads the file.\nfunc Load(a int) {}\n", "\n")
	b := strings.Split("package a\n\n// New one\nvar n = 1\n\n// Load reads the whole file.\nfunc Load(b int) {}\n", "\n")
	r := Compare(context.Background(), "go", a, b, diff.Lines(a, b))
	if r.Pairs[2] != 5 || r.Pairs[3] != 6 {
		t.Fatalf("pairs %+v", r.Pairs)
	}
}

func TestMovesRequireMatchingScopeAndWholeLines(t *testing.T) {
	goGap := "const a = 1\nconst b = 2\nconst c = 3\nconst d = 4\n"
	jsGap := "function a() { return 1; }\nfunction b() { return 2; }\nfunction c() { return 3; }\n"
	pyGap := "a = 1\nb = 2\nc = 3\nd = 4\n"
	for _, tc := range []struct {
		name, lang, old, new string
	}{
		{"different function name", "go",
			"package p\nfunc Old(x int) int { return 42 }\n" + goGap,
			"package p\n" + goGap + "func fresh(x int) int { return 42 }\n"},
		{"different constant name", "go",
			"package p\nconst Timeout = 30\n" + goGap,
			"package p\n" + goGap + "const Retries = 30\n"},
		{"changed adjacent statement", "javascript",
			"var value = 1; doOld();\n" + jsGap,
			jsGap + "var value = 1; doNew();\n"},
		{"removed export", "javascript",
			"export function f() {\n return f1(1, 2);\n}\n" + jsGap,
			jsGap + "function f() {\n return f1(1, 2);\n}\n"},
		{"changed declaration modifier", "javascript",
			"const value = make(1);\n" + jsGap,
			jsGap + "let value = make(1);\n"},
		{"left an enclosing block", "python",
			"if False:\n    print(1)\n    print(2)\n    print(3)\n    pass\n" + pyGap,
			"if False:\n    pass\n" + pyGap + "print(1)\nprint(2)\nprint(3)\n"},
		{"identical text in a different scope", "python",
			"if False:\n    print(1)\n    print(2)\n    print(3)\n    pass\n" + pyGap + "if True:\n    pass\n",
			"if False:\n    pass\n" + pyGap + "if True:\n    pass\n    print(1)\n    print(2)\n    print(3)\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := strings.Split(tc.old, "\n"), strings.Split(tc.new, "\n")
			got := Compare(context.Background(), tc.lang, a, b, diff.Tidy(a, diff.Lines(a, b)))
			// The unchanged lines between may be what the line diff moved.
			between := func(name string) bool { return len(name) == 1 && strings.Contains(tc.new, name+" = ") }
			if !got.OK {
				t.Fatalf("not compared: %+v", got)
			}
			for _, move := range got.Moves {
				if !between(move.Name) || move.Edited {
					t.Fatalf("unproven move: %+v", got)
				}
			}
			for _, symbol := range got.Symbols {
				if symbol.What == Moved && !between(symbol.Name) {
					t.Fatalf("unproven moved symbol: %+v", symbol)
				}
			}
		})
	}
}

func TestRenamesRequireMatchedDeclarationAndReferences(t *testing.T) {
	for _, tc := range []struct {
		name, old, new string
	}{
		{"imported calls",
			"package p\nimport \"example.com/data\"\nfunc f() int { return data.Apples() + data.Apples() }",
			"package p\nimport \"example.com/data\"\nfunc f() int { return data.Pears() + data.Pears() }"},
		{"unbound names",
			"package p\nfunc f() int { return apples + apples }",
			"package p\nfunc f() int { return pears + pears }"},
		{"different declaration body",
			"package p\nfunc check(x int) bool { return x > 1 }",
			"package p\nfunc deny(x int) bool { return x < 1 }"},
		{"different bindings",
			"package p\nfunc f(old int) int { return old + 1 }\nfunc g(old int) int { return old + 2 }",
			"package p\nfunc f(new int) int { return new + 1 }\nfunc g(new int) int { return new + 2 }"},
		{"unrelated declaration and call",
			"package p\nfunc first() {}\nfunc f() { data.first() }",
			"package p\nfunc second() {}\nfunc f() { data.second() }"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := compareText("go", tc.old, tc.new)
			if !got.OK || len(got.Renames) != 0 {
				t.Fatalf("unproven rename: %+v", got)
			}
			for _, symbol := range got.Symbols {
				if symbol.What == Renamed {
					t.Fatalf("unproven renamed symbol: %+v", symbol)
				}
			}
		})
	}
}

func TestChangedWhitespaceInSymbolIsNotReformatted(t *testing.T) {
	got := compareText("javascript", "function f() { return / /; }", "function f() { return /  /; }")
	if !got.OK || len(got.Symbols) != 1 || got.Symbols[0].What != Modified {
		t.Fatalf("symbol: %+v", got)
	}
}

func testBudget() *workBudget {
	return &workBudget{ctx: context.Background(), left: maxCompareWork, nodes: maxNodes}
}

// Slow machines (and the race detector) are not what these test.
func init() { compareTimeout, parseTimeout = 30*time.Second, 30*time.Second }
