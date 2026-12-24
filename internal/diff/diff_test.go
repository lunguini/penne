package diff

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
)

func lines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// apply rebuilds b from a and the script, checking the script's shape:
// ranges are contiguous, in order, and cover both sides exactly.
func apply(t *testing.T, a, b []string, ops []Op) []string {
	t.Helper()
	var out []string
	ai, bi := 0, 0
	for i, op := range ops {
		if op.A0 != ai || op.B0 != bi {
			t.Fatalf("op %d %+v: not contiguous (a at %d, b at %d)", i, op, ai, bi)
		}
		if op.A1-op.A0 == 0 && op.B1-op.B0 == 0 {
			t.Fatalf("op %d %+v: empty", i, op)
		}
		switch op.Kind {
		case Equal:
			if op.A1-op.A0 != op.B1-op.B0 {
				t.Fatalf("op %d %+v: equal ranges differ in length", i, op)
			}
			for k := range op.A1 - op.A0 {
				if a[op.A0+k] != b[op.B0+k] {
					t.Fatalf("op %d %+v: lines differ at %d", i, op, k)
				}
			}
			out = append(out, a[op.A0:op.A1]...)
		case Delete:
			if op.B1 != op.B0 {
				t.Fatalf("op %d %+v: delete spans b", i, op)
			}
		case Insert:
			if op.A1 != op.A0 {
				t.Fatalf("op %d %+v: insert spans a", i, op)
			}
			out = append(out, b[op.B0:op.B1]...)
		}
		if i > 0 && ops[i-1].Kind == op.Kind {
			t.Fatalf("op %d %+v: same kind as the previous op (not merged)", i, op)
		}
		if i > 0 && ops[i-1].Kind == Insert && op.Kind == Delete {
			t.Fatalf("op %d: a delete follows an insert (deletes come first)", i)
		}
		ai, bi = op.A1, op.B1
	}
	if ai != len(a) || bi != len(b) {
		t.Fatalf("script ends at a %d/%d, b %d/%d", ai, len(a), bi, len(b))
	}
	return out
}

// checkLineDiff checks the expected script and its reconstruction invariants.
func checkLineDiff(t *testing.T, before, after string, want []Op) {
	t.Helper()
	a, b := lines(before), lines(after)
	got := Lines(a, b)
	apply(t, a, b, got)
	if !slices.Equal(got, want) {
		t.Fatalf("Lines = %+v, want %+v", got, want)
	}
}

func changed(ops []Op) (del, ins int) {
	for _, op := range ops {
		switch op.Kind {
		case Delete:
			del += op.A1 - op.A0
		case Insert:
			ins += op.B1 - op.B0
		}
	}
	return del, ins
}

func TestLinesBasics(t *testing.T) {
	cases := []struct {
		name, a, b string
		want       []Op
	}{
		{"both empty", "", "", nil},
		{"same", "x\ny", "x\ny", []Op{{Equal, 0, 2, 0, 2}}},
		{"all new", "", "x\ny", []Op{{Insert, 0, 0, 0, 2}}},
		{"all gone", "x\ny", "", []Op{{Delete, 0, 2, 0, 0}}},
		{"replace middle", "a\nb\nc", "a\nB\nc", []Op{{Equal, 0, 1, 0, 1}, {Delete, 1, 2, 1, 1}, {Insert, 2, 2, 1, 2}, {Equal, 2, 3, 2, 3}}},
		{"insert at end", "a", "a\nb", []Op{{Equal, 0, 1, 0, 1}, {Insert, 1, 1, 1, 2}}},
		{"delete at start", "a\nb", "b", []Op{{Delete, 0, 1, 0, 0}, {Equal, 1, 2, 0, 1}}},
		{"nothing shared", "a\nb", "c\nd", []Op{{Delete, 0, 2, 0, 0}, {Insert, 2, 2, 0, 2}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			checkLineDiff(t, c.a, c.b, c.want)
		})
	}
}

// The histogram anchors on rare lines, so a new function inserted between
// two others reads as one insertion, not as braces matched across them.
func TestLinesAnchorsOnRareLines(t *testing.T) {
	checkLineDiff(t,
		"func one() {\n\treturn 1\n}\n\nfunc three() {\n\treturn 3\n}",
		"func one() {\n\treturn 1\n}\n\nfunc two() {\n\treturn 2\n}\n\nfunc three() {\n\treturn 3\n}",
		[]Op{{Equal, 0, 4, 0, 4}, {Insert, 4, 4, 4, 8}, {Equal, 4, 7, 8, 11}},
	)
}

// Lines that occur only as noise (blank lines, braces) everywhere still
// diff: the fallback finds what they share.
// A long run the sides share anchors by the rarest line in it, though it
// begins with a blank line: rated by that, it lost to a stray line met once,
// and all of it showed as removed and added.
func TestLinesAnchorsOnARunThatBeginsWithACommonLine(t *testing.T) {
	run := []string{"", "func one() {", "	return 1", "}", "", "func two() {", "	return 2", "}", ""}
	a := slices.Concat([]string{"head", "x := 1", "stray", "y := 2"}, run, []string{"tail a"})
	b := slices.Concat([]string{"other"}, run, []string{"more", "stray", "tail b"})
	kept := 0
	for _, op := range Lines(a, b) {
		if op.Kind == Equal && op.A1-op.A0 > kept {
			kept = op.A1 - op.A0
		}
	}
	if kept < len(run) {
		t.Errorf("the longest unchanged run is %d lines, want at least the %d shared: %v", kept, len(run), Lines(a, b))
	}
}

func TestLinesOnlyCommonLines(t *testing.T) {
	var a, b []string
	for i := range 200 {
		a = append(a, "}")
		if i%3 == 0 {
			b = append(b, "")
		}
		b = append(b, "}")
	}
	ops := Lines(a, b)
	apply(t, a, b, ops)
	if del, ins := changed(ops); del != 0 || ins != 67 {
		t.Fatalf("changed = -%d +%d, want -0 +67", del, ins)
	}
}

func TestLinesRandomScriptsAreValid(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	alphabet := []string{"a", "b", "c", "d", "", "}", "x"}
	for n := range 2000 {
		a := make([]string, r.IntN(30))
		for i := range a {
			a[i] = alphabet[r.IntN(len(alphabet))]
		}
		b := slices.Clone(a)
		for range r.IntN(6) {
			switch i := r.IntN(len(b) + 1); r.IntN(3) {
			case 0:
				b = slices.Insert(b, i, alphabet[r.IntN(len(alphabet))])
			case 1:
				if i < len(b) {
					b = slices.Delete(b, i, i+1)
				}
			case 2:
				if i < len(b) {
					b[i] = fmt.Sprint("new", n)
				}
			}
		}
		ops := Lines(a, b)
		if got := apply(t, a, b, ops); !slices.Equal(got, b) {
			t.Fatalf("case %d: rebuilt %q, want %q", n, got, b)
		}
	}
}

// Small edits to a big file stay fast however the file repeats itself:
// a moved block and many identical lines are the slow cases for a naive
// histogram.
func TestLinesLargeInputsAreFast(t *testing.T) {
	var a []string
	for i := range 100_000 {
		switch i % 4 {
		case 0:
			a = append(a, "")
		case 1:
			a = append(a, "}")
		default:
			a = append(a, fmt.Sprintf("line %d", i))
		}
	}
	b := slices.Clone(a)
	moved := slices.Clone(b[10_000:30_000])
	b = slices.Delete(b, 10_000, 30_000)
	b = slices.Insert(b, 60_000, moved...)
	b[90_000] = "changed"
	start := time.Now()
	ops := Lines(a, b)
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("Lines took %v", d)
	}
	apply(t, a, b, ops)
	if del, ins := changed(ops); del > 20_001 || ins > 20_001 {
		t.Fatalf("changed = -%d +%d, want at most the moved block plus one line", del, ins)
	}
}

func TestLinesAlternatingChangesReuseOccurrences(t *testing.T) {
	a, b := make([]string, 4001), make([]string, 4001)
	for i := range a {
		a[i] = fmt.Sprintf("line %d", i)
		b[i] = a[i]
		if i%2 == 0 {
			b[i] = "changed " + a[i]
		}
	}
	var ops []Op
	allocs := testing.AllocsPerRun(1, func() { ops = Lines(a, b) })
	apply(t, a, b, ops)
	if del, ins := changed(ops); del != 2001 || ins != 2001 {
		t.Fatalf("changed = -%d +%d, want -2001 +2001", del, ins)
	}
	if allocs > 4*float64(len(a)) {
		t.Fatalf("Lines allocated %.0f times for %d lines", allocs, len(a))
	}
}

func TestRowsPairsChangesAndFoldsContext(t *testing.T) {
	a := lines("1\n2\n3\n4\n5\n6\n7\n8\n9\n10\nold\n12")
	b := lines("1\n2\n3\n4\n5\n6\n7\n8\n9\n10\nnew\nmore\n12")
	ops := Lines(a, b)

	side := Rows(ops, 2, true)
	want := []Row{
		{Kind: Fold, A: 0, B: 0, N: 8},
		{Kind: Same, A: 8, B: 8}, {Kind: Same, A: 9, B: 9},
		{Kind: Changed, A: 10, B: 10},
		{Kind: Added, A: -1, B: 11},
		{Kind: Same, A: 11, B: 12},
	}
	if !slices.Equal(side, want) {
		t.Fatalf("side by side rows = %+v\nwant %+v", side, want)
	}

	unified := Rows(ops, 2, false)
	want = []Row{
		{Kind: Fold, A: 0, B: 0, N: 8},
		{Kind: Same, A: 8, B: 8}, {Kind: Same, A: 9, B: 9},
		{Kind: Removed, A: 10, B: -1},
		{Kind: Added, A: -1, B: 10}, {Kind: Added, A: -1, B: 11},
		{Kind: Same, A: 11, B: 12},
	}
	if !slices.Equal(unified, want) {
		t.Fatalf("unified rows = %+v\nwant %+v", unified, want)
	}
}

func TestRowsKeepsShortGapsAndAllContext(t *testing.T) {
	a := lines("x\n1\n2\n3\ny")
	b := lines("X\n1\n2\n3\nY")
	ops := Lines(a, b)
	rows := Rows(ops, 1, true)
	// The gap between the changes is 3 lines: 1 + 1 of context leaves one
	// line, which a fold would not save, so it shows.
	for _, r := range rows {
		if r.Kind == Fold {
			t.Fatalf("rows fold a gap of 3 with context 1: %+v", rows)
		}
	}
	if len(rows) != 5 {
		t.Fatalf("rows = %+v, want 5", rows)
	}
	if all := Rows(ops, -1, true); len(all) != 5 || all[1] != (Row{Kind: Same, A: 1, B: 1}) {
		t.Fatalf("Rows with no folding = %+v", all)
	}
}

func TestChangesAreTheRowsWhereHunksStart(t *testing.T) {
	a := lines("1\n2\n3\n4\n5\n6\n7\n8\n9")
	b := lines("1\nX\n3\n4\n5\n6\n7\n8\n9\nY")
	rows := Rows(Lines(a, b), -1, true)
	if got := Changes(rows); !slices.Equal(got, []int{1, 9}) {
		t.Fatalf("Changes = %v, want [1 9]", got)
	}
	if got := Changes(nil); got != nil {
		t.Fatalf("Changes(nil) = %v", got)
	}
}

// The Myers fallback is minimal: it keeps as many lines as a longest
// common subsequence, checked against the textbook dynamic program.
func TestMyersIsMinimal(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for n := range 3000 {
		a, b := make([]int32, r.IntN(25)), make([]int32, r.IntN(25))
		for i := range a {
			a[i] = r.Int32N(4)
		}
		for i := range b {
			b[i] = r.Int32N(4)
		}
		d := differ{a: a, b: b}
		d.myers(0, len(a), 0, len(b))
		kept := 0
		for _, m := range d.matches {
			for k := range m.n {
				if a[m.a+k] != b[m.b+k] {
					t.Fatalf("case %d: match %+v pairs different lines", n, m)
				}
			}
			kept += m.n
		}
		if want := lcs(a, b); kept != want {
			t.Fatalf("case %d: myers kept %d lines, LCS is %d (a %v, b %v)", n, kept, want, a, b)
		}
		ops := d.script()
		sa, sb := make([]string, len(a)), make([]string, len(b))
		for i, x := range a {
			sa[i] = fmt.Sprint(x)
		}
		for i, x := range b {
			sb[i] = fmt.Sprint(x)
		}
		apply(t, sa, sb, ops)
	}
}

func lcs(a, b []int32) int {
	dp := make([][]int, len(a)+1)
	for i := range dp {
		dp[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else {
				dp[i][j] = max(dp[i+1][j], dp[i][j+1])
			}
		}
	}
	return dp[0][0]
}

// Past the fallback's distance cap, a region is replaced whole (still a
// valid script).
func TestMyersGivesUpPastTheCap(t *testing.T) {
	a, b := make([]int32, maxD), make([]int32, maxD)
	for i := range a {
		a[i], b[i] = 0, 1
	}
	b[maxD/2] = 0 // one shared line, but the distance is 2*maxD-2
	d := differ{a: a, b: b}
	d.myers(0, len(a), 0, len(b))
	if len(d.matches) != 0 {
		t.Fatalf("matches = %v, want none past the cap", d.matches)
	}
}

// Of equally short scripts, a pure insertion sits as low as it can.
func TestLinesSlidesInsertionsDown(t *testing.T) {
	checkLineDiff(t, "x\n}\ny", "x\n}\n}\ny", []Op{{Equal, 0, 2, 0, 2}, {Insert, 2, 2, 2, 3}, {Equal, 2, 3, 3, 4}})
}
