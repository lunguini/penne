package buffer

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// model is the obvious implementation Text must agree with.
type model []string

func (m model) replace(from, to Pos, s string) (model, Pos) {
	src := strings.Join(m, "\n")
	off := func(p Pos) int {
		o := 0
		for i := range p.Line {
			o += len(m[i]) + 1
		}
		return o + p.Col
	}
	a, b := off(from), off(to)
	out := src[:a] + s + src[b:]
	end := strings.Split(src[:a]+s, "\n")
	return strings.Split(out, "\n"), Pos{Line: len(end) - 1, Col: len(end[len(end)-1])}
}

func lines(t Text) []string { return t.LinesRange(nil, 0, t.Lines()) }

func checkInvariants(t *testing.T, x Text) {
	t.Helper()
	n, b := 0, 0
	for i, c := range x.chunks {
		if len(c) == 0 || len(c) > chunkMax {
			t.Fatalf("chunk %d has %d lines", i, len(c))
		}
		if x.starts[i] != n {
			t.Fatalf("starts[%d] = %d, want %d", i, x.starts[i], n)
		}
		n += len(c)
		for _, l := range c {
			b += len(l)
		}
	}
	if n != x.lines || b != x.bytes {
		t.Fatalf("lines/bytes = %d/%d, counted %d/%d", x.lines, x.bytes, n, b)
	}
}

func TestBasics(t *testing.T) {
	var zero Text
	if zero.Lines() != 1 || zero.Line(0) != "" || zero.String() != "" || zero.Len() != 0 {
		t.Fatal("zero Text is not one empty line")
	}
	x := FromString("ab\ncd\nef")
	if x.Lines() != 3 || x.Line(1) != "cd" || x.Line(5) != "" || x.Line(-1) != "" || x.Len() != 6 {
		t.Fatalf("FromString: %q", lines(x))
	}
	if got := x.Slice(Pos{2, 1}, Pos{0, 1}); got != "b\ncd\ne" {
		t.Fatalf("Slice reversed = %q", got)
	}
	if got := x.Clamp(Pos{9, 9}); got != (Pos{2, 2}) {
		t.Fatalf("Clamp = %v", got)
	}
	y, end := x.Replace(Pos{0, 1}, Pos{2, 1}, "X\nY")
	if y.String() != "aX\nYf" || end != (Pos{1, 1}) {
		t.Fatalf("Replace = %q end %v", y.String(), end)
	}
	if x.String() != "ab\ncd\nef" {
		t.Fatal("Replace mutated the original")
	}
	z, end := zero.Replace(Pos{}, Pos{}, "hi")
	if z.String() != "hi" || end != (Pos{0, 2}) {
		t.Fatalf("insert into zero = %q %v", z.String(), end)
	}
}

// TestRandomEditsMatchModel runs random replaces on texts big enough to
// span many chunks and compares every version with the model, and checks
// that old versions never change.
func TestRandomEditsMatchModel(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	pieces := []string{"", "a", "xyz", "\n", "a\nb", "\n\n\n", "世界", strings.Repeat("q\n", 700)}
	for round := range 6 {
		n := []int{1, 3, 600, 1500, 4000, 9000}[round]
		init := make([]string, n)
		for i := range init {
			init[i] = fmt.Sprintf("line %d", i)
		}
		x, m := New(init), model(init)
		var history []Text
		var models []model
		for step := range 400 {
			pos := func() Pos {
				l := rng.IntN(len(m))
				return Pos{l, rng.IntN(len(m[l]) + 1)}
			}
			from, to := pos(), pos()
			if to.Less(from) {
				from, to = to, from
			}
			s := pieces[rng.IntN(len(pieces))]
			var end, mend Pos
			history, models = append(history, x), append(models, m)
			x, end = x.Replace(from, to, s)
			m, mend = m.replace(from, to, s)
			if !reflect.DeepEqual(lines(x), []string(m)) {
				t.Fatalf("round %d step %d: text diverged from model", round, step)
			}
			if end != mend {
				t.Fatalf("round %d step %d: end %v, model %v", round, step, end, mend)
			}
			checkInvariants(t, x)
		}
		for i, h := range history {
			if !reflect.DeepEqual(lines(h), []string(models[i])) {
				t.Fatalf("round %d: version %d changed after later edits", round, i)
			}
		}
	}
}

func TestChunksStayBounded(t *testing.T) {
	big := make([]string, 50_000)
	x := New(big)
	for i := range 2000 {
		x, _ = x.Replace(Pos{Line: (i * 7919) % x.Lines()}, Pos{Line: (i * 7919) % x.Lines()}, "a\nb")
		x, _ = x.Replace(Pos{Line: (i * 104729) % x.Lines()}, Pos{Line: (i*104729)%x.Lines() + 1}, "")
	}
	checkInvariants(t, x)
	if c := len(x.chunks); c > 3*x.Lines()/chunkMin {
		t.Fatalf("%d chunks for %d lines: fragmenting", c, x.Lines())
	}
}

func benchText(n int) Text {
	ls := make([]string, n)
	for i := range ls {
		ls[i] = "\tfmt.Println(\"the quick brown fox jumps over the lazy dog\", i)"
	}
	return New(ls)
}

func benchTyping(b *testing.B, n int) {
	x := benchText(n)
	p := Pos{Line: n / 2, Col: 5}
	b.ReportAllocs()
	for b.Loop() {
		x, p = x.Replace(p, p, "x")
	}
}

func BenchmarkTypeChar10k(b *testing.B)  { benchTyping(b, 10_000) }
func BenchmarkTypeChar100k(b *testing.B) { benchTyping(b, 100_000) }
func BenchmarkTypeChar1M(b *testing.B)   { benchTyping(b, 1_000_000) }

func BenchmarkNewline100k(b *testing.B) {
	x := benchText(100_000)
	p := Pos{Line: 50_000, Col: 5}
	for b.Loop() {
		x, p = x.Replace(p, p, "\n")
	}
}

func BenchmarkVisibleLines100k(b *testing.B) {
	x := benchText(100_000)
	dst := make([]string, 0, 80)
	for b.Loop() {
		dst = x.LinesRange(dst[:0], 50_000, 50_080)
	}
}

// BenchmarkNaiveLineArray100k is the baseline Text replaces: copying a flat
// line slice per keystroke.
func BenchmarkNaiveLineArray100k(b *testing.B) {
	ls := lines(benchText(100_000))
	for b.Loop() {
		cp := append([]string(nil), ls...)
		cp[50_000] = cp[50_000][:5] + "x" + cp[50_000][5:]
		ls = cp
	}
}

func TestWithLines(t *testing.T) {
	for _, c := range [][2][]string{
		{{"a", "b", "c"}, {"a", "x", "y", "c"}}, {{"a", "b"}, {"a"}}, {{"a"}, {"a", "a"}},
		{{"a", "b"}, {"b"}}, {{"a", "a"}, {"a", "a"}}, {{""}, {"x"}}, {{"x", "y"}, nil},
	} {
		got := NewFile(c[0], false, true, make([]bool, len(c[0]))).WithLines(c[1])
		want := strings.Join(c[1], "\n")
		if got.String() != want {
			t.Errorf("%q with %q: %q", c[0], c[1], got.String())
		}
	}
}

// AlternateEndings gives back the lines NewFile was given, and nothing
// for a text whose endings are uniform.
func TestAlternateEndings(t *testing.T) {
	if got := New([]string{"a", "b"}).AlternateEndings(); got != nil {
		t.Fatalf("uniform text: %v", got)
	}
	want := []bool{false, true, false}
	if got := NewFile([]string{"a", "b", "c"}, true, true, want).AlternateEndings(); !slices.Equal(got, want) {
		t.Fatalf("mixed text: %v, want %v", got, want)
	}
}
