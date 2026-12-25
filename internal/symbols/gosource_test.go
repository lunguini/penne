package symbols

import (
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/buffer"
)

// The zero values a function gives back beside its error, whatever its
// results are and however broken the line being typed is.
func TestGoZeros(t *testing.T) {
	t.Parallel()
	const types = "package p\n\nimport \"a.b/far\"\n\ntype point struct{ x int }\ntype level int\ntype also level\ntype shape interface{ Area() int }\ntype names []string\ntype pair[K any] struct{ k K }\n\n"
	kinds := map[string]string{"a.b/far.Box": KindStruct, "a.b/far.Doer": KindInterface, ".Other": KindStruct}
	for _, c := range []struct{ code, want string }{
		{"func f() { | }", ""},
		{"func f() error { | }", "ERR"},
		{"func f() (string, error) { | }", `"", ERR`},
		{"func f() (error, int) { | }", "ERR, 0"},
		{"func f() (a, b int, ok bool, err error) { | }", "0, 0, false, ERR"},
		{"func f() (error, error) { | }", "nil, ERR"},
		{"func f() (*point, []int, map[string]int, chan int, func(), any, error) { | }", "nil, nil, nil, nil, nil, nil, ERR"},
		{"func f() (point, level, also, shape, names, [2]int, error) { | }", "point{}, 0, 0, nil, nil, [2]int{}, ERR"},
		{"func f() (pair[int], error) { | }", "pair[int]{}, ERR"},
		{"func f() (far.Box, far.Doer, far.What, Other, error) { | }", "far.Box{}, nil, *new(far.What), Other{}, ERR"},
		{"func f() (time.Time, time.Duration, context.Context, error) { | }", "time.Time{}, 0, nil, ERR"},
		{"func f[T any]() (T, error) { | }", "*new(T), ERR"},
		{"func (p *pair[K]) f() (K, error) { | }", "*new(K), ERR"},
		{"func f() (struct{ a int }, error) { | }", "struct{a int}{}, ERR"},
		{"func f() int { | }", "0"},
		{"func f() int { g(func() (bool, error) { | }) }", "false, ERR"},
		{"func f() (bool, error) { g(func() {}); | }", "false, ERR"},
		{"func f() (bool, error) {\n\tx, err := g()\n\t|iferr\n\treturn x.\n}\n\nfunc h() {}", "false, ERR"},
		{"func f() (bool, error) {\n\tx, err := g()\n\tiferr|\n", "false, ERR"},
	} {
		before, after, _ := strings.Cut(types+c.code, "|")
		at := buffer.Pos{Line: strings.Count(before, "\n"), Col: len(before) - strings.LastIndex(before, "\n") - 1}
		zeros, failed, ok := GoZeros(before+after, at, func(from, name string) string { return kinds[from+"."+name] })
		if failed >= 0 {
			zeros[failed] = "ERR"
		}
		if got := strings.Join(zeros, ", "); !ok || got != c.want {
			t.Errorf("%s: %q (%v), want %q", c.code, got, ok, c.want)
		}
	}
	if _, _, ok := GoZeros("package p\n\nvar x = 1\n", buffer.Pos{Line: 2, Col: 4}, nil); ok {
		t.Error("results outside a function")
	}
}

func TestGoMethods(t *testing.T) {
	t.Parallel()
	got := GoMethods("package p\n\ntype L interface{ A(); B() }\n\nfunc (l *T[K]) C() {}\n\nvar x interface{ D() }\n\nfunc E() {}\n\nfunc (T) F() { x. }\n")
	want := map[buffer.Pos]GoMethod{{Line: 2, Col: 18}: {"L.A", true}, {Line: 2, Col: 23}: {"L.B", true}, {Line: 4, Col: 15}: {"T.C", false}, {Line: 6, Col: 17}: {"interface.D", true}, {Line: 10, Col: 9}: {"T.F", false}}
	if len(got) != len(want) {
		t.Errorf("got %v", got)
	}
	for at, name := range want {
		if got[at] != name {
			t.Errorf("at %v is %v, want %v", at, got[at], name)
		}
	}
}

func TestGoNameAt(t *testing.T) {
	t.Parallel()
	const head = "package p\n\nimport (\n\t\"a.b/shop\"\n\tother \"a.b/far\"\n)\n\ntype cart struct{ size int }\n\nfunc (c cart) total() int { return c.size }\n\n"
	here := func(line, col int) GoName { return GoName{Here: true, Declared: buffer.Pos{Line: line, Col: col}} }
	for _, c := range []struct {
		code string
		want GoName
		ok   bool
	}{
		{"func f(size int) { g(|size) }", here(11, 7), true},
		{"func f() { near := 1; g(near|) }", here(11, 11), true},
		{"func f(c cart) { c.tot|al() }", here(9, 14), true},
		{"func f(c |cart) {}", here(7, 5), true},
		{"func f() { |far() }", GoName{}, true},
		{"func f() { shop.|New() }", GoName{From: "a.b/shop"}, true},
		{"func f() { other.|New() }", GoName{From: "a.b/far"}, true},
		{"func f() { |shop.New() }", GoName{}, false},
		{"func f() { shop.New().|Close() }", GoName{Member: true}, true},
		{"func f(b box) { b.|Close() }", GoName{Member: true}, true},
		{"var x = shop.Cart{|Price: 1}", GoName{Member: true}, true},
		{"func f() { |len(x) }", GoName{}, false},
		{"func f() { x := far(\n\t|near(x)\n}\n", GoName{}, true},
		{"func f() {}|", GoName{}, false},
	} {
		before, after, _ := strings.Cut(head+c.code, "|")
		got, ok := GoNameAt(before+after, buffer.Pos{Line: strings.Count(before, "\n"), Col: len(before) - strings.LastIndex(before, "\n") - 1})
		got.Name = ""
		if ok != c.ok || ok && got != c.want {
			t.Errorf("%s: %+v (%v), want %+v", c.code, got, ok, c.want)
		}
	}
}
