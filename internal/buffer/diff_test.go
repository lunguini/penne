package buffer

import (
	"math/rand"
	"strconv"
	"testing"
)

// naiveDiff is the reference: the longest common prefix and suffix of the
// line sequences.
func naiveDiff(a, b []string) (from, aEnd, bEnd int, same bool) {
	p := 0
	for p < len(a) && p < len(b) && a[p] == b[p] {
		p++
	}
	if p == len(a) && p == len(b) {
		return 0, 0, 0, true
	}
	s := 0
	for s < len(a)-p && s < len(b)-p && a[len(a)-1-s] == b[len(b)-1-s] {
		s++
	}
	return p, len(a) - s, len(b) - s, false
}

func TestDiffFindsTheChangedLines(t *testing.T) {
	r := rand.New(rand.NewSource(9))
	lines := make([]string, 5000)
	for i := range lines {
		lines[i] = "line " + strconv.Itoa(i%37) // repeats, so equal lines are not unique
	}
	text := New(lines)
	for range 2000 {
		old := text
		for range 1 + r.Intn(3) {
			l := r.Intn(text.Lines())
			from := Pos{Line: l, Col: r.Intn(len(text.Line(l)) + 1)}
			l2 := min(l+r.Intn(3), text.Lines()-1)
			to := Pos{Line: l2, Col: r.Intn(len(text.Line(l2)) + 1)}
			ins := []string{"", "x", "line 3", "\n", "a\nline 5\n"}[r.Intn(5)]
			text, _ = text.Replace(from, to, ins)
		}
		a, b := old.LinesRange(nil, 0, old.Lines()), text.LinesRange(nil, 0, text.Lines())
		wf, wa, wb, wsame := naiveDiff(a, b)
		from, aEnd, bEnd, same := Diff(old, text)
		if same != wsame || !same && (from != wf || aEnd != wa || bEnd != wb) {
			t.Fatalf("Diff = %d %d %d %v, want %d %d %d %v", from, aEnd, bEnd, same, wf, wa, wb, wsame)
		}
	}
}

func TestDiffOfIdenticalTexts(t *testing.T) {
	a := New([]string{"x", "y"})
	if _, _, _, same := Diff(a, a); !same {
		t.Fatal("a text differs from itself")
	}
	if _, _, _, same := Diff(a, New([]string{"x", "y"})); !same {
		t.Fatal("equal texts built apart differ")
	}
}
