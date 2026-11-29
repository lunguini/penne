package app

import (
	"slices"
	"testing"

	"github.com/lunguini/flatte/flatui/layout"
)

func TestFitSharesRaisesOnlyBoxesShortOfTheirNeed(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

// A workspace tree with hidden terminal leaves waits to be fitted until all
// of its boxes are visible.
func TestRestoredSharesWaitForTheirLayout(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.panes = []paneState{
		{viewID: 1, tabs: []paneTab{{path: "a.txt"}}, shown: 0},
		{viewID: 2, tabs: []paneTab{{terminal: &terminal{}}}, shown: 0},
		{viewID: 3, tabs: []paneTab{{terminal: &terminal{}}}, shown: 0},
	}
	s.splits = splitBox{Down: true, Weight: 1, Kids: []splitBox{
		leafBox(0),
		{Down: false, Weight: 1, Kids: []splitBox{{Pane: 1, Weight: 1000}, {Pane: 2, Weight: 1}}},
	}}
	s.restore.fit = fitWorkspace
	s.fitRestored()
	if s.restore.fit != fitWorkspace {
		t.Fatalf("fit %v: hidden terminal leaves wait for their boxes", s.restore.fit)
	}
	s.terms.open = true
	s.splitRects = map[string]layout.Rect{
		splitBoxPrefix + "r":     {W: 81, H: 30},
		splitBoxPrefix + "r.0":   {W: 81, H: 19},
		splitBoxPrefix + "r.1":   {W: 81, H: 10},
		splitBoxPrefix + "r.1.0": {W: 40, H: 10},
		splitBoxPrefix + "r.1.1": {X: 41, W: 40, H: 10},
	}
	s.fitRestored()
	k := s.splits.Kids[1].Kids
	if s.restore.fit != 0 || 80*k[1].weight()/(k[0].weight()+k[1].weight()) < minSplitCols-1e-9 {
		t.Fatalf("fit %v, shares %+v", s.restore.fit, k)
	}
}

func TestHiddenWorkspaceFitStillFitsEditorBoxes(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.panes = []paneState{
		{viewID: 1, tabs: []paneTab{{path: "a.txt"}}, shown: 0},
		{viewID: 2, tabs: []paneTab{{path: "b.txt"}}, shown: 0},
		{viewID: 3, tabs: []paneTab{{terminal: &terminal{}}}, shown: 0},
	}
	s.splits = splitBox{Down: true, Weight: 1, Kids: []splitBox{
		{Down: false, Weight: 1, Kids: []splitBox{{Pane: 0, Weight: 1000}, {Pane: 1, Weight: 1}}},
		leafBox(2),
	}}
	s.restore.fit = fitWorkspace
	s.splitRects = map[string]layout.Rect{
		splitBoxPrefix + "r":   {W: 60, H: 20},
		splitBoxPrefix + "r.0": {W: 30, H: 20},
		splitBoxPrefix + "r.1": {X: 31, W: 29, H: 20},
	}
	s.fitRestored()
	editors := s.splits.Kids[0].Kids
	if editors[1].weight()/editors[0].weight() < 0.2 {
		t.Fatalf("hidden fit did not raise the narrow editor: %+v", editors)
	}
	if s.restore.fit != fitWorkspace || len(s.terminalOnlyPanes()) != 1 {
		t.Fatalf("fit flag/leaves %v %+v", s.restore.fit, s.splits.refs())
	}
}
