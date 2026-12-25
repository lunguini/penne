package symbols

import (
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/buffer"
)

const stepGo = "package p\n" +
	"\n" +
	"// add sums.\n" +
	"func add(a, b int) int {\n" +
	"\tx := a + b\n" +
	"\treturn x\n" +
	"}\n"

func pos(line, col int) buffer.Pos { return buffer.Pos{Line: line, Col: col} }

func span(fromLine, fromCol, toLine, toCol int) Span {
	return Span{From: pos(fromLine, fromCol), To: pos(toLine, toCol)}
}

// Extend selection steps from the caret's word out through its syntax
// nodes, the line, the block and the function to the file, and shrink
// walks back through the largest selection each one holds.
func TestSelectionStepsFollowTheSyntaxTree(t *testing.T) {
	t.Parallel()
	caret := span(4, 8, 4, 8) // the + of "x := a + b"
	want := []Span{
		span(4, 6, 4, 11), // a + b
		span(4, 1, 4, 11), // x := a + b
		span(4, 0, 4, 11), // the line, its indentation too
		span(3, 23, 6, 1), // { … }
		span(3, 0, 6, 1),  // func add(a, b int) int { … }
		span(2, 0, 6, 1),  // … with the comment above it
		span(0, 0, 7, 0),  // the file, its last break
	}
	r := caret
	for i, w := range want {
		next, ok := Next("go", stepGo, r)
		if !ok || next != w {
			t.Fatalf("step %d from %+v = %+v, %v, want %+v", i+1, r, next, ok, w)
		}
		r = next
	}
	if _, ok := Next("go", stepGo, r); ok {
		t.Fatal("a step past the whole file")
	}
	// Back down: each holds the one before it. (What the braces hold is a
	// step of its own on the way down: on the way up the line's indentation
	// came first.)
	down := []Span{span(2, 0, 6, 1), span(3, 0, 6, 1), span(3, 23, 6, 1), span(4, 1, 6, 0), span(4, 1, 4, 11), span(4, 6, 4, 11), span(4, 6, 4, 7)}
	r = want[len(want)-1]
	for i, w := range down {
		prev, ok := Prev("go", stepGo, r)
		if !ok || prev != w {
			t.Fatalf("shrink %d from %+v = %+v, %v, want %+v", i+1, r, prev, ok, w)
		}
		r = prev
	}
	if _, ok := Prev("go", stepGo, r); ok {
		t.Fatal("a selection inside the word a")
	}
	// A word: the identifier a, then the expression.
	if next, ok := Next("go", stepGo, span(4, 6, 4, 6)); !ok || next != span(4, 6, 4, 7) {
		t.Fatalf("from a: %+v %v", next, ok)
	}
	// A parameter: a, then what holds it in the signature.
	if next, ok := Next("go", stepGo, span(3, 9, 3, 9)); !ok || next != span(3, 9, 3, 10) {
		t.Fatalf("from the parameter a: %+v %v", next, ok)
	}
	if next, ok := Next("go", stepGo, span(3, 9, 3, 10)); !ok || next.From.Line != 3 || next.To.Col <= 10 {
		t.Fatalf("from the parameter a onward: %+v %v", next, ok)
	}
}

// Without a tree (plain text, or a file too large to parse) the steps are
// the word, the line's content, the line, its paragraph and the file.
func TestSelectionStepsWithoutATree(t *testing.T) {
	t.Parallel()
	text := "alpha beta\n\ngamma delta\nlast"
	want := []Span{
		span(2, 6, 2, 11), // delta
		span(2, 0, 2, 11), // gamma delta
		span(2, 0, 3, 4),  // the paragraph
		span(0, 0, 3, 4),  // the file
	}
	r := span(2, 8, 2, 8)
	for i, w := range want {
		next, ok := Next("plain", text, r)
		if !ok || next != w {
			t.Fatalf("step %d from %+v = %+v, %v, want %+v", i+1, r, next, ok, w)
		}
		r = next
	}
	// Back down: the file to its last paragraph (the largest run of
	// lines), that to the line with its break, that to its content, and
	// that to its first word (the one at its start, wherever the caret
	// came from).
	down := []Span{span(2, 0, 3, 4), span(2, 0, 3, 0), span(2, 0, 2, 11), span(2, 0, 2, 5)}
	r = want[len(want)-1]
	for i, w := range down {
		prev, ok := Prev("plain", text, r)
		if !ok || prev != w {
			t.Fatalf("shrink %d from %+v = %+v, %v, want %+v", i+1, r, prev, ok, w)
		}
		r = prev
	}
	if _, ok := Prev("plain", text, r); ok {
		t.Fatal("a selection inside a word")
	}
	// A caret not on a word goes to the line's content first.
	if next, ok := Next("plain", "alpha - beta", span(0, 6, 0, 6)); !ok || next != span(0, 0, 0, 12) {
		t.Fatalf("from a dash: %+v %v", next, ok)
	}
	// A file too large to parse keeps the text's steps.
	big := strings.Repeat("x := 1\n", 300_000)
	if next, ok := Next("go", big, span(5, 0, 5, 0)); !ok || next != span(5, 0, 5, 1) {
		t.Fatalf("a huge file: %+v %v", next, ok)
	}
}

// A selection made by hand, not by these steps, still finds the node and
// the line around it.
func TestSelectionStepsFromAnySelection(t *testing.T) {
	t.Parallel()
	// Half of the declaration: the declaration, then on.
	if next, ok := Next("go", stepGo, span(4, 1, 4, 5)); !ok || next != span(4, 1, 4, 11) {
		t.Fatalf("from half a declaration: %+v %v", next, ok)
	}
	// Shrink the function to its body, the body to what it holds, that to
	// its largest statement.
	if prev, ok := Prev("go", stepGo, span(3, 0, 6, 1)); !ok || prev != span(3, 23, 6, 1) {
		t.Fatalf("function shrinks to its body %+v %v", prev, ok)
	}
	if prev, ok := Prev("go", stepGo, span(3, 23, 6, 1)); !ok || prev != span(4, 1, 6, 0) {
		t.Fatalf("block shrinks to what it holds %+v %v", prev, ok)
	}
	if prev, ok := Prev("go", stepGo, span(4, 1, 6, 0)); !ok || prev != span(4, 1, 4, 11) {
		t.Fatalf("the statements shrink to the largest %+v %v", prev, ok)
	}
}

const statementGo = "package p\n" +
	"\n" +
	"// add sums.\n" +
	"func add(a, b int) int {\n" +
	"\t// a and b\n" +
	"\tx := a + b\n" +
	"\treturn x\n" +
	"}\n" +
	"\n" +
	"func other() {}\n"

// Move Statement finds the statement the caret is in, and its neighbour at
// the same level; a doc comment travels with what it describes.
func TestMoveStatement(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		at     Span
		up     bool
		block  [2]int
		other  [2]int
		status Move
	}{
		{"down from a statement", span(5, 1, 5, 1), false, [2]int{5, 5}, [2]int{6, 6}, MoveSwap},
		{"up from the last statement", span(6, 3, 6, 3), true, [2]int{6, 6}, [2]int{5, 5}, MoveSwap},
		{"the last in its block", span(6, 3, 6, 3), false, [2]int{}, [2]int{}, MoveNone},
		{"up from a statement with its comment", span(5, 1, 5, 1), true, [2]int{}, [2]int{}, MoveNone}, // the first, comment and all
		{"a declaration down, its doc comment with it", span(3, 1, 3, 1), false, [2]int{2, 7}, [2]int{9, 9}, MoveSwap},
		{"the first declaration stays under the package clause", span(3, 1, 3, 1), true, [2]int{}, [2]int{}, MoveNone},
		{"its last line, after the brace", span(7, 1, 7, 1), false, [2]int{2, 7}, [2]int{9, 9}, MoveSwap},
		{"two statements selected", span(5, 1, 6, 4), false, [2]int{4, 6}, [2]int{}, MoveNone},
		{"a blank line", span(1, 0, 1, 0), false, [2]int{}, [2]int{}, MoveByLines},
	} {
		st, how := MoveStatement("go", statementGo, tc.at, tc.up)
		if how != tc.status || how == MoveSwap && (st.Block != tc.block || st.Other != tc.other) {
			t.Errorf("%s: %+v, %v, want block %v other %v %v", tc.name, st, how, tc.block, tc.other, tc.status)
		}
	}
	// A statement over several lines moves whole; its last line's token is
	// no statement of its own.
	two := "func f() {\n\tx :=\n\t\t1\n\treturn x\n}\n"
	if st, how := MoveStatement("go", two, span(2, 2, 2, 2), true); how != MoveNone {
		t.Errorf("a two-line statement, the first in its block, up: %+v %v", st, how)
	}
	if st, how := MoveStatement("go", two, span(2, 2, 2, 2), false); how != MoveSwap || st.Block != [2]int{1, 2} || st.Other != [2]int{3, 3} {
		t.Errorf("a two-line statement down: %+v %v", st, how)
	}
	if st, how := MoveStatement("go", two, span(1, 2, 1, 2), false); how != MoveSwap || st.Block != [2]int{1, 2} {
		t.Errorf("from its first line: %+v %v", st, how)
	}
	// An import line moves on its own, inside its group.
	imports := "package p\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n"
	if st, how := MoveStatement("go", imports, span(4, 2, 4, 2), true); how != MoveSwap || st.Block != [2]int{4, 4} || st.Other != [2]int{3, 3} {
		t.Errorf("an import line up: %+v %v", st, how)
	}
	// A statement sharing its line with another: the line moves.
	if _, how := MoveStatement("javascript", "a(); b();\n", span(0, 5, 0, 5), true); how != MoveByLines {
		t.Errorf("two statements on a line: %v", how)
	}
	if _, how := MoveStatement("plain", "alpha\nbeta\n", span(0, 1, 0, 1), true); how != MoveByLines {
		t.Errorf("plain text: %v, want lines", how)
	}
}

// A caret at a name's end extends to that name first, as one within it or at
// its start does, and then outward from it.
func TestSelectionStepsFromANamesEnd(t *testing.T) {
	t.Parallel()
	const vue = "<script setup lang=\"ts\">\nconst a = f(b.c%s, 1)\n</script>\n<template>\n  <p :key=\"%s\" class=\"%s\">{{ %s }} %s</p>\n</template>\n"
	in := func(script, key, class, mustache, text string) string {
		return strings.NewReplacer("a = f(b.c%s", "a = f(b.c"+script, ":key=\"%s", ":key=\""+key, "class=\"%s", "class=\""+class, "{{ %s", "{{ "+mustache, "}} %s", "}} "+text).Replace(vue)
	}
	for _, tc := range []struct {
		name, lang, text string // | is the caret
		want             []string
	}{
		{"Go, an argument", "go", "package p\n\nfunc g() { f(b.c|, 1) }\n", []string{"c", "b.c", "(b.c, 1)", "f(b.c, 1)"}},
		{"Go, a start", "go", "package p\n\nfunc g() { f(|b.c, 1) }\n", []string{"b", "b.c", "(b.c, 1)", "f(b.c, 1)"}},
		{"Go, between two", "go", "package p\n\nfunc g() { f(b|.c, 1) }\n", []string{"b", "b.c", "(b.c, 1)"}},
		{"Go, a line's end", "go", "package p\n\nfunc g() {\n\treturn a + bc|\n}\n", []string{"bc", "a + bc", "return a + bc"}},
		{"Go, a string", "go", "package p\n\nvar s = f(\"one two|\")\n", []string{"two", "one two", "\"one two\"", "(\"one two\")"}},
		{"Go, letters of two bytes", "go", "package p\n\nvar s = f(é.çé|)\n", []string{"çé", "é.çé"}},
		{"TypeScript", "typescript", "const a = f(b.c|, 1)\n", []string{"c", "b.c", "(b.c, 1)", "f(b.c, 1)"}},
		{"TypeScript, a short text after it", "typescript", "const a = name|`x`\n", []string{"name", "name`x`"}},
		{"Vue's script", "vue", in("|", "", "", "", ""), []string{"c", "b.c", "(b.c, 1)", "f(b.c, 1)"}},
		{"a binding", "vue", in("", "f(b.c|, 1)", "", "", ""), []string{"c", "b.c", "(b.c, 1)", "f(b.c, 1)", "\"f(b.c, 1)\""}},
		{"a class", "vue", in("", "", "one two|", "", ""), []string{"two", "one two", "\"one two\""}},
		{"a mustache", "vue", in("", "", "", "b|.c + 1", ""), []string{"b", "b.c", "b.c + 1"}},
		{"text", "vue", in("", "", "", "x", "some text|"), []string{"text"}},
		{"no tree", "", "one two|, three\n", []string{"two", "one two, three"}},
	} {
		at := strings.Index(tc.text, "|")
		source := tc.text[:at] + tc.text[at+1:]
		text := buffer.FromString(source)
		caret := pos(strings.Count(source[:at], "\n"), at-strings.LastIndex(source[:at], "\n")-1)
		st := NewStepper(tc.lang, source)
		r := Span{From: caret, To: caret}
		var got []string
		for range tc.want {
			next, ok := st.Next(r)
			if !ok {
				break
			}
			r = next
			got = append(got, text.Slice(r.From, r.To))
		}
		st.Close()
		if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
