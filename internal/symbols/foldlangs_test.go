package symbols

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter/grammars"

	"github.com/lunguini/penne/internal/syntax"
)

// drawFolds is source with each line's number and, where a range starts,
// that of the last line it hides.
func drawFolds(source string, folds []Fold) string {
	ends := map[int]string{}
	for _, f := range folds {
		ends[f.Start] = fmt.Sprint(f.End + 1)
	}
	var b strings.Builder
	for i, line := range strings.Split(strings.TrimSuffix(source, "\n"), "\n") {
		b.WriteString(strings.TrimRight(fmt.Sprintf("%3d %3s | %s", i+1, ends[i], line), " ") + "\n")
	}
	return b.String()
}

// undrawn is the source drawFolds drew.
func undrawn(drawn string) string {
	var b strings.Builder
	for line := range strings.Lines(drawn) {
		_, text, _ := strings.Cut(line, "|")
		b.WriteString(strings.TrimPrefix(text, " "))
	}
	return b.String()
}

// TestFoldsOfEveryLanguage reads testdata/folds/<language>.txt: a sample as
// drawFolds draws it, so each says which lines have an arrow and what that
// hides. Every language with a fold query has one, and its query compiles.
func TestFoldsOfEveryLanguage(t *testing.T) {
	t.Parallel()
	samples, err := filepath.Glob("testdata/folds/*.txt")
	if err != nil || len(samples) == 0 {
		t.Fatal("no samples", err)
	}
	sampled := map[string]bool{}
	for _, path := range samples {
		lang := strings.TrimSuffix(filepath.Base(path), ".txt")
		sampled[lang] = true
		t.Run(lang, func(t *testing.T) {
			t.Parallel()
			if lang != syntax.PlainText && grammars.DetectLanguageByName(lang) == nil {
				t.Skip("its grammar is not in this build (scripts/grammars.sh)")
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			source := undrawn(string(want))
			for _, text := range []string{source, strings.ReplaceAll(source, "\n", "\r\n")} {
				got, wanted := strings.Split(drawFolds(source, Inspect(lang, text, 4).Folds), "\n"), strings.Split(string(want), "\n")
				if len(got) != len(wanted) {
					t.Fatalf("%d lines, want %d", len(got), len(wanted))
				}
				for i := range got {
					if got[i] != wanted[i] {
						t.Errorf("CRLF %v: %q, want %q", text != source, got[i], wanted[i])
					}
				}
			}
		})
	}
	for _, e := range grammars.AllLanguages() {
		source, ok := syntax.FoldQuery(e.Name)
		if !ok {
			continue
		}
		if _, err := compileFolds(source, e.Language()); err != nil {
			t.Errorf("%s's fold query: %v", e.Name, err)
		}
		if !sampled[e.Name] {
			t.Errorf("%s has a fold query and no sample in testdata/folds", e.Name)
		}
	}
	for _, lang := range []string{"haskell", "nginx"} {
		if _, ok := syntax.FoldQuery(lang); ok || grammars.DetectLanguageByName(lang) == nil || !sampled[lang] {
			t.Errorf("%s no longer stands for a language with a grammar and no fold query", lang)
		}
	}
}

func TestAFoldQueryThatDoesNotCompile(t *testing.T) {
	t.Parallel()
	entry := grammars.DetectLanguageByName("go")
	if q, err := compileFolds("(no_such_node) @fold", entry.Language()); q != nil || err == nil {
		t.Errorf("compiled: %v, %v", q, err)
	}
}

func TestIndentFolds(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		lang, source string
		tab          int
		want         string
	}{
		"nested, closers visible": {"", "a {\n  b {\n    c\n  }\n}\n", 4, "0-3 1-2"},
		"tabs beside spaces":      {"", "a\n\tb\n    c\n", 4, "0-2"},
		"at a narrow tab":         {"", "a\n\tb\n    c\n", 2, "0-2 1-2"},
		"blank lines at the end":  {"", "a\n  b\n\n\nc\n", 4, "0-3"},
		"offside":                 {"python", "a:\n  b\n\n\nc\n", 4, "0-1"},
		"blank lines in it":       {"python", "a:\n  b\n\n  c\n", 4, "0-3"},
		"at the file's end":       {"", "a\n  b\n\n\n", 4, "0-1"},
		"comments at the margin":  {"python", "a:\n  b\n# one\n  c\n# two\nd\n", 4, "0-3"},
		"a comment that belongs":  {"python", "a:\n  b\n  # one\nd\n", 4, "0-2"},
		"a comment starts none":   {"python", "# a\n  b\nc\n", 4, ""},
		"closers with a query":    {"go", "a {\n  b {\n    c\n  } else {\n    d\n  }\n}\n", 4, "0-6 1-2 3-5"},
		"a block comment":         {"go", "a {\n  b\n/* one\ntwo */\n  c\n}\n", 4, "0-5 2-3"},
		"one never closed":        {"go", "a {\n  /* one\n  b\n}\n/* two\ntwo */\nc\n", 4, "0-3 4-5"},
		"runs and regions":        {"go", "// a\n// b\nx\n// #region One\ny\n// #endregion\n", 4, "0-1 3-5"},
		"prose that says region":  {"", "region\na\nendregion\n", 4, ""},
		"nothing":                 {"", "", 4, ""},
		"only blank":              {"", "\n  \n\n", 4, ""},
	} {
		for _, source := range []string{tt.source, strings.ReplaceAll(tt.source, "\n", "\r\n")} {
			var got []string
			for _, f := range indentFolds(tt.lang, []byte(source), tt.tab) {
				got = append(got, fmt.Sprintf("%d-%d", f.Start, f.End))
			}
			if s := strings.Join(got, " "); s != tt.want {
				t.Errorf("%s: %s, want %s", name, s, tt.want)
			}
		}
	}
}

// TestFoldsWithoutATree: no grammar, a file too large for it, and a block
// of a component in a language that has none.
func TestFoldsWithoutATree(t *testing.T) {
	t.Parallel()
	wantFolds(t, Inspect("plain", "a\n  b\n", 4).Folds, [2]int{0, 1})
	wantFolds(t, Inspect("", "a\n  b\n", 4).Folds, [2]int{0, 1})
	big := "package x\n\nfunc f() {\n\ta()\n}\n" + strings.Repeat("// "+strings.Repeat("x", 1000)+"\n", MaxBytes/1000)
	got := Inspect("go", big, 4)
	wantFolds(t, got.Folds, [2]int{2, 4})
	if len(got.Symbols) != 0 {
		t.Error("a file past the limit was parsed")
	}
	wantFolds(t, Inspect("vue", "<script lang=\"no-such\">\na\n  b\n</script>\n", 4).Folds, [2]int{0, 3}, [2]int{1, 2})
}

// A range ends before a line that starts another going on past it: hiding
// "}).then(() => {" would leave the second's body without its beginning.
func TestFoldsKeepALineThatStartsAnother(t *testing.T) {
	t.Parallel()
	var folds []Fold
	for _, r := range [][2]int{{0, 2}, {2, 4}, {4, 5}, {5, 9}, {6, 9}} {
		folds = append(folds, Fold{Start: r[0], End: r[1]})
	}
	if got := fmt.Sprint(settled(folds)); got != "[{0 1} {2 3} {5 9} {6 9}]" {
		t.Errorf("settled: %s", got)
	}
	wantFolds(t, Inspect("javascript", "a(() => {\n  b\n}).then(() => {\n  c\n})\n", 4).Folds, [2]int{0, 1}, [2]int{2, 4})
}

// A branch folds alone: what comes after it in the same statement keeps its
// line, and its own arrow where it has more than one.
func TestFoldsOfABranch(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct{ lang, drawn string }{
		"no else":            {"go", "  1   5 | func f() {\n  2   4 | \tif x {\n  3     | \t\ta()\n  4     | \t}\n  5     | }\n"},
		"else on one line":   {"go", "  1   5 | func f() {\n  2   3 | \tif x {\n  3     | \t\ta()\n  4     | \t} else { b() }\n  5     | }\n"},
		"a long condition":   {"go", "  1   8 | func f() {\n  2   5 | \tif a(\n  3     | \t\tb,\n  4   5 | \t) {\n  5     | \t\tc()\n  6     | \t} else { d() }\n  7     | \te()\n  8     | }\n"},
		"a brace of its own": {"c", "  1  12 | int f()\n  2     | {\n  3   6 | \tif (x)\n  4     | \t{\n  5     | \t\ta();\n  6     | \t}\n  7  10 | \telse\n  8     | \t{\n  9     | \t\tb();\n 10     | \t}\n 11     | \tc();\n 12     | }\n"},
		"else if":            {"javascript", "  1   2 | if (x) {\n  2     |   a()\n  3   4 | } else if (y) {\n  4     |   b()\n  5   7 | } else {\n  6     |   c()\n  7     | }\n"},
		"a loop's else":      {"python", "  1   2 | for x in y:\n  2     |   a()\n  3     | # none\n  4   5 | else:\n  5     |   b()\n"},
		"a case's else":      {"ruby", "  1   6 | case x\n  2   3 | when 1\n  3     |   a\n  4   5 | else\n  5     |   b\n  6     | end\n"},
		"a guard's else":     {"swift", "  1   4 | guard let a = b\n  2     | else {\n  3     |   return\n  4     | }\n"},
		"do while":           {"javascript", "  1   3 | do {\n  2     |   a()\n  3     | } while (x)\n"},
	} {
		source := undrawn(tt.drawn)
		if got := drawFolds(source, Inspect(tt.lang, source, 4).Folds); got != tt.drawn {
			t.Errorf("%s:\n%s\nwant\n%s", name, got, tt.drawn)
		}
	}
}

// TestFoldsOfHalfTypedCode opens a bracket, a quote or a comment in the
// middle of a file: every other function keeps its arrows and what they
// hide, and none comes.
func TestFoldsOfHalfTypedCode(t *testing.T) {
	t.Parallel()
	script := []string{"if (x) {", "y(", "const s = \"abc", "a[", "for (;;) {", "const s = `abc", "foo(() => {", "/* note", "}", "const x = {"}
	for lang, tt := range map[string]struct {
		before string // the line typed before
		typed  []string
	}{
		"go":         {"\tswitch a {", []string{"if x {", "y(", "s := \"abc", "a[", "for {", "s := `abc", "foo(func() {", "/* note", "}", "x := T{"}},
		"typescript": {"  try {", script},
		"python":     {"    for x in a:", []string{"if x:", "y(", "s = \"abc", "a[", "x = {", "for x in", "def f(", "else:", "class A(", "x = ("}},
		"vue":        {"  if (id > 6) {", script},
	} {
		lines := strings.Split(longSource(lang, 300), "\n")
		var at []int
		for i, l := range lines {
			if l == tt.before {
				at = append(at, i)
			}
		}
		place := at[len(at)/2]
		top, end := place, place
		for ; lines[top] != ""; top-- {
		}
		for ; lines[end] != ""; end++ {
		}
		good := foldEnds(Inspect(lang, strings.Join(lines, "\n"), 4).Folds)
		indent := tt.before[:len(tt.before)-len(strings.TrimLeft(tt.before, " \t"))]
		for _, typed := range tt.typed {
			text := slices.Insert(slices.Clone(lines), place, indent+typed)
			got := foldEnds(Inspect(lang, strings.Join(text, "\n"), 4).Folds)
			for i := range lines {
				if i >= top && i < end && lang != "vue" || lang == "vue" && (i == 0 || i >= top && i < end) {
					continue // the function typed in
				}
				now, want := i, good[i]
				if i >= place {
					now++
				}
				if want > place {
					want++
				}
				if got[now] != want {
					t.Errorf("%s, %q typed on line %d: line %d (%s) folds to %d, want %d", lang, typed, place+1, now+1, lines[i], got[now]+1, want+1)
				}
			}
		}
	}

	// What is typed folds by its indentation.
	wantFolds(t, Inspect("go", "package a\n\nfunc a() {\n\tif x {\n\t\ty(\n", 4).Folds, [2]int{2, 4}, [2]int{3, 4})
	wantFolds(t, Inspect("python", "def a(x):\n    if x:\n        y(\n", 4).Folds, [2]int{0, 2}, [2]int{1, 2})
}

// foldEnds is the last line each range hides, by its first.
func foldEnds(folds []Fold) map[int]int {
	ends := map[int]int{}
	for _, f := range folds {
		ends[f.Start] = f.End
	}
	return ends
}
