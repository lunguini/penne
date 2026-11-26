package app

import (
	"slices"
	"testing"

	"github.com/lunguini/flatte/flatui/layout"
)

func TestFitSharesRaisesOnlyBoxesShortOfTheirNeed(t *testing.T) {
	if _, changed := fitShares([]float64{1, 1}, []float64{12, 12}, 40); changed {
		t.Fatal("shares with room were changed")
	}
	sizes, changed := fitShares([]float64{100, 1, 1}, []float64{12, 12, 12}, 60)
	if !changed || !slices.Equal(sizes, []float64{36, 12, 12}) {
		t.Fatalf("sizes %v changed %v", sizes, changed)
	}
	// Not room for every box: left as they are.
	if _, changed := fitShares([]float64{100, 1}, []float64{12, 12}, 20); changed {
		t.Fatal("shares changed without room for both")
	}
}

// Nested boxes are fitted in the room their parent leaves them.
func TestFitBoxFitsNestedBoxes(t *testing.T) {
	b := splitBox{Weight: 1, Kids: []splitBox{
		{Pane: 0, Weight: 50},
		{Down: true, Weight: 1, Kids: []splitBox{{Pane: 1, Weight: 1}, {Pane: 2, Weight: 0.01}}},
	}}
	fitBox(&b, 61, 21, 1)
	room := 60.0
	right := room * b.Kids[1].weight() / (b.Kids[0].weight() + b.Kids[1].weight())
	if right < minSplitCols-1e-9 {
		t.Fatalf("the stack is %.2f columns", right)
	}
	stack := b.Kids[1].Kids
	low := 20 * stack[1].weight() / (stack[0].weight() + stack[1].weight())
	if low < minSplitLines-1e-9 {
		t.Fatalf("the lower pane is %.2f lines", low)
	}
	if want := least(b, false, 1); want != 2*minSplitCols+1 {
		t.Fatalf("least across %v", want)
	}
}

// A split layout not laid out yet (the terminal panel closed) is fitted
// once it shows.
func TestRestoredSharesWaitForTheirLayout(t *testing.T) {
	s := New(t.TempDir())
	s.terms.splits = splitBox{Weight: 1, Kids: []splitBox{{Pane: 0, Weight: 1000}, {Pane: 1, Weight: 1}}}
	s.restore.fit = fitEditor | fitTerminals
	s.fitRestored()
	if s.restore.fit != fitTerminals {
		t.Fatalf("fit %v: the unsplit editor is done, the terminals wait", s.restore.fit)
	}
	s.splitRects = map[string]layout.Rect{
		termSplitIDs + splitBoxPrefix + "r":   {W: 81, H: 10},
		termSplitIDs + splitBoxPrefix + "r.0": {W: 80, H: 10},
		termSplitIDs + splitBoxPrefix + "r.1": {X: 81, W: 0, H: 10},
	}
	s.fitRestored()
	k := s.terms.splits.Kids
	if s.restore.fit != 0 || 80*k[1].weight()/(k[0].weight()+k[1].weight()) < minSplitCols-1e-9 {
		t.Fatalf("fit %v, shares %+v", s.restore.fit, k)
	}
}
