package diff

import (
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestWordsMarksTheChangedTokens(t *testing.T) {
	cases := []struct {
		a, b   string
		ra, rb [][2]int
	}{
		{"return x + 1", "return x + 2", [][2]int{{11, 12}}, [][2]int{{11, 12}}},
		{"foo(a, b)", "foo(a, b, c)", nil, [][2]int{{8, 11}}},
		{"if ready {", "if !ready {", nil, [][2]int{{3, 4}}},
		{"name := s.file.path", "name := s.diff.path", [][2]int{{10, 14}}, [][2]int{{10, 14}}},
		{"f(xs []int) int", "f(xs []int, n int) int", nil, [][2]int{{10, 17}}},
		{"same", "same", nil, nil},
		{"", "new", nil, [][2]int{{0, 3}}},
		// Multi-byte text keeps byte ranges on rune boundaries.
		{"x := \"héllo\"", "x := \"hello\"", [][2]int{{6, 12}}, [][2]int{{6, 11}}},
	}
	for _, c := range cases {
		ra, rb, ok := Words(c.a, c.b)
		if !ok || !slices.Equal(ra, c.ra) || !slices.Equal(rb, c.rb) {
			t.Errorf("Words(%q, %q) = %v %v %v, want %v %v", c.a, c.b, ra, rb, ok, c.ra, c.rb)
		}
	}
}

// Lines that share almost nothing get no word marks: the whole line is
// the change, and marking every token would only be noise.
func TestWordsGivesUpOnUnrelatedLines(t *testing.T) {
	if _, _, ok := Words("for i := range items {", "return errors.New(msg)"); ok {
		t.Fatal("unrelated lines got word marks")
	}
}

// Past LongWords two lines get no word marks whatever they share: the
// whole line is the change. Just under it they are compared as before.
func TestWordsGivesUpOnLongLines(t *testing.T) {
	t.Parallel()
	unit := "x := f(1) "
	for _, size := range []int{LongWords, 1 << 20, 6 << 20} {
		a := strings.Repeat(unit, size/len(unit)+1)
		if ra, rb, ok := Words(a, a+"y := 2"); ok || ra != nil || rb != nil {
			t.Fatalf("%d bytes: marks %v %v, ok %v", len(a), ra, rb, ok)
		}
	}
	a := strings.Repeat(unit, (LongWords-len(unit))/len(unit))
	b := a + "y := 2"
	if ra, rb, ok := Words(a, b); !ok || ra != nil || len(rb) != 1 || rb[0] != [2]int{len(a), len(b)} {
		t.Fatalf("under the length: %v %v %v", ra, rb, ok)
	}
}

// Comparing very long lines looks at none of them: the work does not grow
// with the line.
func TestLongLinesCostNothingToCompare(t *testing.T) {
	// Not parallel: it counts what the process allocates.
	unit := "x := f(1) "
	a := strings.Repeat(unit, 6<<20/len(unit))
	b := a + "y := 2"
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range 10 {
		Words(a, b)
	}
	runtime.ReadMemStats(&after)
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 64<<10 {
		t.Errorf("comparing two 6 MB lines ten times allocated %d bytes", allocated)
	}
}

func TestPairsMatchRemovedAndAddedLinesInOrder(t *testing.T) {
	a := lines("1\nold a\nold b\n4")
	b := lines("1\nnew a\n4")
	got := Pairs(Lines(a, b))
	if len(got) != 1 || got[1] != 1 {
		t.Fatalf("Pairs = %v, want map[1:1]", got)
	}
}

func TestUnfoldOpensChosenFolds(t *testing.T) {
	a := lines("1\n2\n3\n4\n5\n6\n7\n8\n9\nx")
	b := lines("1\n2\n3\n4\n5\n6\n7\n8\n9\ny")
	rows := Rows(Lines(a, b), 1, true)
	if rows[0].Kind != Fold || rows[0].N != 8 {
		t.Fatalf("rows %+v", rows)
	}
	open := Unfold(rows, func(r Row) bool { return r.A == 0 })
	if len(open) != len(rows)+7 || open[0] != (Row{Kind: Same, A: 0, B: 0}) || open[7] != (Row{Kind: Same, A: 7, B: 7}) {
		t.Fatalf("unfolded %+v", open)
	}
	if kept := Unfold(rows, func(Row) bool { return false }); !slices.Equal(kept, rows) {
		t.Fatalf("Unfold with nothing open changed the rows: %+v", kept)
	}
}
