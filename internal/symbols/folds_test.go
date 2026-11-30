package symbols

import (
	"slices"
	"testing"
)

const foldFixture = `package fixture

import (
	"fmt"
	"os"
)

// A doc comment
// on two lines.
type Store struct {
	Value int
}

func (s *Store) Get() int {
	if s.Value > 0 {
		return s.Value
	}
	return 0
}

const (
	A = 1
	B = 2
)

var names = []string{
	"a",
	"b",
}

/* a block
   comment */
func main() {
	fmt.Println(os.Args, A, B, names)
}
`

// foldAt is the fold starting at line, and whether there is one.
func foldAt(folds []Fold, line int) (Fold, bool) {
	for _, f := range folds {
		if f.Start == line {
			return f, true
		}
	}
	return Fold{}, false
}

func TestInspectGoFolds(t *testing.T) {
	t.Parallel()
	got := Inspect("fixture.go", "go", foldFixture)
	if len(got.Symbols) == 0 {
		t.Fatal("Inspect returned no symbols")
	}
	for _, want := range []struct {
		name       string
		start, end int
	}{
		{"import group", 2, 5},
		{"doc comment run", 7, 8},
		{"struct type", 9, 11},
		{"method", 13, 18},
		{"if block", 14, 16},
		{"const group", 20, 23},
		{"composite literal", 25, 28},
		{"block comment", 30, 31},
		{"function", 32, 34},
	} {
		f, ok := foldAt(got.Folds, want.start)
		if !ok {
			t.Fatalf("%s: no fold starts at line %d: %+v", want.name, want.start, got.Folds)
		}
		if f.End != want.end {
			t.Fatalf("%s: fold %d-%d, want %d-%d", want.name, f.Start, f.End, want.start, want.end)
		}
	}
	if f, ok := foldAt(got.Folds, 12); ok { // the blank line between methods
		t.Fatalf("unexpected fold at line 12: %+v", f)
	}
	// Every fold hides at least one line, and no two share a start.
	for i, f := range got.Folds {
		if f.End <= f.Start {
			t.Fatalf("fold %d hides nothing: %+v", i, f)
		}
		if i > 0 && got.Folds[i-1].Start == f.Start {
			t.Fatalf("two folds start at line %d: %+v", f.Start, got.Folds[i-1:i+1])
		}
	}
}

func TestInspectFoldsOtherLanguages(t *testing.T) {
	t.Parallel()
	py := Inspect("fixture.py", "python", "def f(x):\n    if x:\n        return 1\n    return 2\n\nclass C:\n    pass\n")
	if _, ok := foldAt(py.Folds, 0); !ok {
		t.Fatalf("no fold for the Python function: %+v", py.Folds)
	}
	if _, ok := foldAt(py.Folds, 1); !ok {
		t.Fatalf("no fold for the Python if body: %+v", py.Folds)
	}
	js := Inspect("fixture.js", "javascript", "function f() {\n  return 1;\n}\n")
	if _, ok := foldAt(js.Folds, 0); !ok {
		t.Fatalf("no fold for the JavaScript function: %+v", js.Folds)
	}
}

func TestInspectHasNoFoldsForPlainTextAndHugeFiles(t *testing.T) {
	t.Parallel()
	if got := Inspect("notes.txt", "plain", "hello\nworld\n"); len(got.Folds) != 0 || len(got.Symbols) != 0 {
		t.Fatalf("plain text folds %+v symbols %+v", got.Folds, got.Symbols)
	}
	big := "package x\n" + string(make([]byte, MaxBytes))
	if got := Inspect("big.go", "go", big); len(got.Folds) != 0 {
		t.Fatalf("huge file folds %+v", got.Folds)
	}
}

func TestExtractStillReturnsSymbols(t *testing.T) {
	t.Parallel()
	got := Extract("fixture.go", foldFixture)
	if !slices.ContainsFunc(got, func(s Symbol) bool { return s.Name == "Store" && s.Kind == "struct" }) {
		t.Fatalf("Extract lost the struct: %+v", got)
	}
}
