package diff

import (
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

func split(s string) []string { return strings.Split(s, "\n") }

func TestTidyDissolvesAccidentalMatches(t *testing.T) {
	// A block moved away, a list spelled out: the "}" between is neither's.
	a := split("gap\nfunc f() {\n1\n2\n3\n}\nx\ny\nz\nw\nend")
	b := split("gap\nvar {\n9\n}\nend")
	want := []Op{
		{Kind: Equal, A0: 0, A1: 1, B0: 0, B1: 1},
		{Kind: Delete, A0: 1, A1: 10, B0: 1, B1: 1},
		{Kind: Insert, A0: 10, A1: 10, B0: 1, B1: 4},
		{Kind: Equal, A0: 10, A1: 11, B0: 4, B1: 5},
	}
	if got := Tidy(a, Lines(a, b)); !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
	// Two edits either side of a "}" stay apart.
	a, b = split("a\n}\nb"), split("A\n}\nB")
	if got := Tidy(a, Lines(a, b)); !reflect.DeepEqual(got, Lines(a, b)) {
		t.Fatalf("%+v", got)
	}
	// So do matches at the ends, and of anything that says something.
	a, b = split("}\nx\ny\nz\nfoo\nq\n}"), split("}\nfoo\n}")
	if got := Tidy(a, Lines(a, b)); !reflect.DeepEqual(got, Lines(a, b)) {
		t.Fatalf("%+v", got)
	}
	if got := Tidy(nil, nil); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}

// Whatever the sides, the script still takes one to the other.
func TestTidyIsAScript(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	words := []string{"}", "", "{", "a", "b", "c"}
	for range 3000 {
		side := func() (s []string) {
			for range r.Intn(25) {
				s = append(s, words[r.Intn(len(words))])
			}
			return s
		}
		a, b := side(), side()
		ai, bi, last := 0, 0, Kind(255)
		for _, op := range Tidy(a, Lines(a, b)) {
			if op.A0 != ai || op.B0 != bi || op.Kind == last || last == Insert && op.Kind == Delete {
				t.Fatalf("%q %q: %+v after %d %d", a, b, op, ai, bi)
			}
			if op.Kind == Equal && !reflect.DeepEqual(a[op.A0:op.A1], b[op.B0:op.B1]) {
				t.Fatalf("%q %q: %+v is not equal", a, b, op)
			}
			ai, bi, last = op.A1, op.B1, op.Kind
		}
		if ai != len(a) || bi != len(b) {
			t.Fatalf("%q %q: ends at %d %d", a, b, ai, bi)
		}
	}
}
