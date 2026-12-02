package editor

import (
	"math/rand"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/buffer"
)

func texts(t buffer.Text, ms []Match) []string {
	var out []string
	for _, m := range ms {
		out = append(out, t.Slice(m.From, m.To))
	}
	return out
}

func TestSearchOptions(t *testing.T) {
	text := buffer.FromString("Foo foo food\nfoo.bar FOO\nx")
	cases := []struct {
		q    string
		o    SearchOptions
		want string
	}{
		{"foo", SearchOptions{}, "Foo,foo,foo,foo,FOO"},
		{"foo", SearchOptions{Case: true}, "foo,foo,foo"},
		{"foo", SearchOptions{Word: true}, "Foo,foo,foo,FOO"},
		{"foo.", SearchOptions{}, "foo."},                               // literal dot
		{"fo+.", SearchOptions{Regex: true}, "Foo ,foo ,food,foo.,FOO"}, // regex dot
		{"x*", SearchOptions{Regex: true}, "x"},                         // empty matches skipped
		{"", SearchOptions{}, ""},
	}
	for _, c := range cases {
		s, err := NewSearcher(c.q, c.o)
		if err != nil {
			t.Fatalf("%q: %v", c.q, err)
		}
		ms, _ := s.FindAll(text, 100)
		if got := strings.Join(texts(text, ms), ","); got != c.want {
			t.Errorf("%q %+v = %q, want %q", c.q, c.o, got, c.want)
		}
	}
	if _, err := NewSearcher("(", SearchOptions{Regex: true}); err == nil {
		t.Error("invalid regex accepted")
	}
	if _, err := NewSearcher("(", SearchOptions{}); err != nil {
		t.Error("literal ( rejected")
	}
}

func TestFindAllLimitAndAt(t *testing.T) {
	text := buffer.FromString(strings.Repeat("ab ", 10))
	s, _ := NewSearcher("ab", SearchOptions{})
	ms, truncated := s.FindAll(text, 4)
	if len(ms) != 4 || !truncated {
		t.Fatalf("limit: %d truncated=%v", len(ms), truncated)
	}
	if i := At(ms, buffer.Pos{Col: 4}); i != 2 {
		t.Errorf("At(col 4) = %d, want 2", i)
	}
	if i := At(ms, buffer.Pos{Col: 99}); i != 0 {
		t.Errorf("At past the end = %d, want 0 (wrap)", i)
	}
	if At(nil, buffer.Pos{}) != -1 {
		t.Error("At with no matches")
	}
}

func TestReplaceAllWithRegexGroups(t *testing.T) {
	d := doc("get(a)\nset(b) get(c)")
	s, _ := NewSearcher(`(get|set)\((\w)\)`, SearchOptions{Regex: true, Case: true})
	ms, _ := s.FindAll(d.Text(), 100)
	var reps []string
	for _, m := range ms {
		reps = append(reps, s.Replacement(d.Text(), m, "$2.$1()"))
	}
	d.ReplaceRanges(ms, reps, false)
	if got := d.Text().String(); got != "a.get()\nb.set() c.get()" {
		t.Fatalf("replace all: %q", got)
	}
	if d.Multi() || d.Cursor() != (buffer.Pos{Col: len("a.get()")}) {
		t.Fatalf("cursor after replace all: %v multi=%v", d.Cursor(), d.Multi())
	}
	d.Undo()
	if d.Text().String() != "get(a)\nset(b) get(c)" {
		t.Fatal("replace all is not one undo step")
	}
	// A literal search inserts the replacement as typed.
	lit, _ := NewSearcher("a", SearchOptions{})
	if got := lit.Replacement(d.Text(), Match{}, "$1"); got != "$1" {
		t.Fatalf("literal replacement = %q", got)
	}
}

func TestSeedQuery(t *testing.T) {
	d := doc("one two\nthree")
	if d.SeedQuery() != "" {
		t.Fatal("seed without a selection")
	}
	d.SelectWord(buffer.Pos{Col: 5})
	if d.SeedQuery() != "two" {
		t.Fatalf("seed = %q", d.SeedQuery())
	}
	d.SelectAll()
	if d.SeedQuery() != "" {
		t.Fatal("multi-line selection seeded the query")
	}
}

// Update after any edit must equal searching the new text from scratch.
func TestSearchUpdateMatchesFullSearch(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	inserts := []string{"a", "ab", "b", "\n", "ab\nab", "x", "aab\n", "\n\n"}
	for _, q := range []struct {
		query string
		o     SearchOptions
	}{{"ab", SearchOptions{}}, {"a+b", SearchOptions{Regex: true}}, {"ab", SearchOptions{Word: true}}} {
		srch, err := NewSearcher(q.query, q.o)
		if err != nil {
			t.Fatal(err)
		}
		for _, limit := range []int{1000, 1, 3, 5} {
			core := New(buffer.FromString("ab x ab\nb a\n\nabab"))
			d := core.View(UnshownView)
			ms, trunc := srch.FindAll(d.Text(), limit)
			for round := range 400 {
				line := r.Intn(d.Lines())
				col := r.Intn(len(d.Line(line)) + 1)
				d.SetCursor(buffer.Pos{Line: line, Col: col}, false)
				if r.Intn(3) == 0 {
					l2 := r.Intn(d.Lines())
					d.SetCursor(buffer.Pos{Line: l2, Col: r.Intn(len(d.Line(l2)) + 1)}, true)
				}
				if r.Intn(4) == 0 {
					d.AddCursorVertical(1 + r.Intn(2))
				}
				var e Edit
				before := d.Text().LinesRange(nil, 0, d.Lines())
				sels, _ := d.Sels()
				op := r.Intn(5)
				switch op {
				case 4:
					all, _ := srch.FindAll(d.Text(), 100000)
					if len(all) == 0 {
						continue
					}
					reps := make([]string, len(all))
					for i := range reps {
						reps[i] = inserts[r.Intn(len(inserts))]
					}
					e = d.ReplaceRanges(all, reps, false)
				case 0:
					var ok bool
					if e, ok = d.Backspace(); !ok {
						continue
					}
				case 1:
					var ok bool
					if e, ok = d.Delete(); !ok {
						continue
					}
				default:
					e = d.Insert(inserts[r.Intn(len(inserts))])
				}
				got, gotTrunc := srch.Update(ms, trunc, d.Text(), e, limit)
				want, wantTrunc := srch.FindAll(d.Text(), limit)
				if !matchesEqual(got, want) || gotTrunc != wantTrunc {
					t.Fatalf("%q limit %d round %d op %d sels %v before %q after %+v:\ntext %q\ngot  %v\nwant %v", q.query, limit, round, op, sels, before, e, d.Text().LinesRange(nil, 0, d.Lines()), got, want)
				}
				ms, trunc = got, gotTrunc
			}
		}
	}
}

func TestSearchUpdateRespectsTheLimit(t *testing.T) {
	srch, _ := NewSearcher("a", SearchOptions{})
	core := New(buffer.FromString("aaa\naaa"))
	d := core.View(UnshownView)
	ms, trunc := srch.FindAll(d.Text(), 7) // 6: complete
	if trunc {
		t.Fatal("setup truncated")
	}
	d.SetCursor(buffer.Pos{Line: 0, Col: 0}, false)
	e := d.Insert("aa") // 8 now: over the limit
	got, trunc := srch.Update(ms, trunc, d.Text(), e, 7)
	want, wantTrunc := srch.FindAll(d.Text(), 7)
	if !matchesEqual(got, want) || trunc != wantTrunc {
		t.Fatalf("got %v %v, want %v %v", got, trunc, want, wantTrunc)
	}
}

func matchesEqual(a, b []Match) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].From != b[i].From || a[i].To != b[i].To {
			return false
		}
	}
	return true
}

// The literal fast path must agree exactly with the regular expression it
// stands in for, including case folding, word boundaries, and lines with
// non-ASCII text (where it defers to the regexp).
func TestLiteralFastPathMatchesRegexp(t *testing.T) {
	r := rand.New(rand.NewSource(11))
	alpha := []rune("aAbB_ .-1KkKſsSé")
	ascii := []rune("aAbB_ .-1Kk")
	rnd := func(n int) string {
		set := alpha
		if r.Intn(2) == 0 {
			set = ascii
		}
		var b strings.Builder
		for range n {
			b.WriteRune(set[r.Intn(len(set))])
		}
		return b.String()
	}
	for range 20000 {
		q := rnd(1 + r.Intn(3))
		o := SearchOptions{Case: r.Intn(2) == 0, Word: r.Intn(2) == 0}
		fast, err := NewSearcher(q, o)
		if err != nil {
			t.Fatal(err)
		}
		slow := *fast
		slow.lit = "" // force the regexp
		text := buffer.FromString(rnd(r.Intn(12)) + "\n" + rnd(r.Intn(12)))
		got, _ := fast.FindAll(text, 100)
		want, _ := slow.FindAll(text, 100)
		if !matchesEqual(got, want) {
			t.Fatalf("q=%q %+v text=%q\nfast %v\nslow %v", q, o, text.LinesRange(nil, 0, 2), got, want)
		}
	}
}

func BenchmarkFindAll100k(b *testing.B) {
	lines := make([]string, 100_000)
	for i := range lines {
		lines[i] = "\treturn strconv.Itoa(x * " + strings.Repeat("7", i%5+1) + "), nil // handler"
	}
	text := buffer.New(lines)
	for _, c := range []struct {
		name string
		o    SearchOptions
	}{{"literal", SearchOptions{}}, {"literal-case", SearchOptions{Case: true}}, {"word", SearchOptions{Word: true}}, {"regex", SearchOptions{Regex: true}}} {
		s, _ := NewSearcher("handler", c.o)
		b.Run(c.name, func(b *testing.B) {
			for b.Loop() {
				s.FindAll(text, 10_000)
			}
		})
	}
}
