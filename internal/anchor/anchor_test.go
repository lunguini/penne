package anchor

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func lines(s string) []string { return strings.Split(s, "\n") }

const repeated = `package a

func one() error {
	if err := f(); err != nil {
		return err
	}
	return nil
}

func two() error {
	if err := f(); err != nil {
		return err
	}
	return nil
}`

func TestFind(t *testing.T) {
	t.Parallel()
	text := lines(repeated)
	edit := func(f func([]string) []string) []string { return f(slices.Clone(text)) }
	for _, c := range []struct {
		name    string
		line, n int
		now     []string
		want    Span
	}{
		{"unchanged", 4, 1, text, Span{Here, 4, 1}},
		{"lines above it", 4, 1, edit(func(l []string) []string { return slices.Insert(l, 1, "import x", "") }), Span{Here, 6, 1}},
		{"lines below it", 4, 1, edit(func(l []string) []string { return append(l, "// end") }), Span{Here, 4, 1}},
		{"removed, its twin stays", 4, 1, edit(func(l []string) []string { return slices.Delete(l, 3, 6) }), Span{Gone, 3, 0}},
		{"its function removed, its twin stays", 4, 1, edit(func(l []string) []string { return slices.Delete(l, 2, 9) }), Span{Gone, 2, 0}},
		{"rewritten in place", 4, 1, edit(func(l []string) []string { l[4] = "\t\treturn wrap(err)"; return l }), Span{Changed, 4, 1}},
		{"rewritten longer", 3, 3, edit(func(l []string) []string { return slices.Replace(l, 3, 6, "a", "b", "c", "d") }), Span{Changed, 3, 4}},
		{"rewritten, and lines above", 9, 1, edit(func(l []string) []string { l[9] = "func three() error {"; return slices.Insert(l, 1, "import x") }), Span{Changed, 10, 1}},
		{"rewritten, and lines above, with a twin", 6, 1, edit(func(l []string) []string { l[6] = "\treturn done()"; return slices.Insert(l, 1, "import x") }), Span{Gone, 0, 0}},
		{"moved whole", 2, 1, edit(func(l []string) []string {
			fn := slices.Clone(l[2:9])
			return append(append(slices.Delete(l, 2, 9), ""), fn...)
		}), Span{Here, 9, 1}},
		{"nothing left", 4, 1, nil, Span{Gone, 0, 0}},
	} {
		p := Read(text).At(c.line, c.n)
		got, next := Read(c.now).Find(p)
		if got != c.want && (got.State != Gone || c.want.State != Gone) { // where it was is only about
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
		if got.State == Here {
			if again, _ := Read(c.now).Find(next); again != got {
				t.Errorf("%s: then %+v", c.name, again)
			}
		} else if next != p {
			t.Errorf("%s: the place was lost", c.name)
		}
	}
}

// Text around a place may change a little at a time, on both sides, until
// nothing is as it was: each step is followed.
func TestFindFollowsSmallSteps(t *testing.T) {
	t.Parallel()
	text := lines(repeated)
	p := Read(text).At(4, 1)
	at := 4
	for i := range 6 {
		text = slices.Insert(slices.Clone(text), 1, fmt.Sprint("// ", i))
		at++
		var got Span
		if got, p = Read(text).Find(p); got != (Span{Here, at, 1}) {
			t.Fatalf("step %d above: %+v, want line %d", i, got, at)
		}
		text = append(slices.Clone(text), fmt.Sprint("// ", i))
		if got, p = Read(text).Find(p); got.Line != at {
			t.Fatalf("step %d below: %+v", i, got)
		}
	}
}

// Changes on both sides at once leave only what is near to tell twins
// apart; when it does not, the place is given up rather than guessed.
func TestFindNeverGuessesBetweenTwins(t *testing.T) {
	t.Parallel()
	block := []string{"a", "b", "x()", "c", "d"}
	text := slices.Concat([]string{"top"}, block, block, block, block, []string{"end"})
	p := Read(text).At(8, 1)
	now := slices.Concat([]string{"new", "top"}, block, block, block, block, []string{"end", "new"})
	if got, _ := Read(now).Find(p); got.State == Here {
		t.Fatalf("guessed %+v", got)
	}
}

func BenchmarkFind(b *testing.B) {
	var text []string
	for i := range 100_000 {
		text = append(text, fmt.Sprint("line ", i%5000))
	}
	p := Read(text).At(50_000, 3)
	now := Read(slices.Concat([]string{"x"}, text, []string{"y"}))
	b.Run("moved", func(b *testing.B) {
		for b.Loop() {
			now.Find(p)
		}
	})
	b.Run("read", func(b *testing.B) {
		for b.Loop() {
			Read(text)
		}
	})
}
