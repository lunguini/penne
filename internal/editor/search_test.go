package editor

import (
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
	d.ReplaceRanges(ms, reps)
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
