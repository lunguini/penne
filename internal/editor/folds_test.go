package editor

import (
	"slices"
	"testing"

	"github.com/lunguini/penne/internal/buffer"
)

func foldDoc(t *testing.T) *View {
	t.Helper()
	return doc("a\nb\nc\nd\ne\nf\ng\nh\n")
}

func TestFoldsHideLinesAfterTheirStart(t *testing.T) {
	t.Parallel()
	d := foldDoc(t)
	d.SetFolds([]Fold{{Start: 2, End: 5}, {Start: 1, End: 1}}) // the second hides nothing
	if len(d.Folds()) != 1 {
		t.Fatalf("folds %+v, want one", d.Folds())
	}
	for _, tc := range []struct {
		line int
		want bool
	}{{0, false}, {1, false}, {2, false}, {3, true}, {5, true}, {6, false}, {7, false}} {
		if got := d.Folded(tc.line); got != tc.want {
			t.Fatalf("Folded(%d) = %v, want %v", tc.line, got, tc.want)
		}
	}
	if f, ok := d.FoldAt(2); !ok || f != (Fold{2, 5}) {
		t.Fatalf("FoldAt(2) = %+v %v", f, ok)
	}
	if _, ok := d.FoldAt(3); ok {
		t.Fatal("a hidden line is not a fold start")
	}
}

func TestToggleRevealAndFoldAll(t *testing.T) {
	t.Parallel()
	d := foldDoc(t)
	if !d.ToggleFold(Fold{2, 5}) || !d.Folded(3) {
		t.Fatal("ToggleFold did not fold")
	}
	if d.ToggleFold(Fold{2, 5}) || d.Folded(3) {
		t.Fatal("ToggleFold did not unfold")
	}
	// Nested folds: revealing a line inside both removes both.
	d.SetFolds([]Fold{{0, 7}, {2, 5}})
	if !d.Reveal(3) || d.Folded(3) || d.Folded(6) || len(d.Folds()) != 0 {
		t.Fatalf("Reveal left folds %+v", d.Folds())
	}
	// A wider fold at the same start replaces the narrower one.
	d.SetFolds([]Fold{{2, 4}})
	if !d.ToggleFold(Fold{2, 6}) || d.Folds()[0] != (Fold{2, 6}) {
		t.Fatalf("fold at a start line %+v, want the widest", d.Folds())
	}
	d.FoldAll([]Fold{{1, 2}, {3, 4}})
	if len(d.Folds()) != 2 || !d.Folded(2) || !d.Folded(4) {
		t.Fatalf("FoldAll %+v", d.Folds())
	}
	d.UnfoldAll()
	if len(d.Folds()) != 0 || d.Folded(2) {
		t.Fatalf("UnfoldAll left %+v", d.Folds())
	}
}

func TestFoldsBelongToAView(t *testing.T) {
	t.Parallel()
	d := New(buffer.FromString("a\nb\nc\nd\n"))
	d.AddView(1, UnshownView)
	a, b := d.View(UnshownView), d.View(1)
	a.ToggleFold(Fold{0, 2})
	if !a.Folded(1) || b.Folded(1) {
		t.Fatalf("folds are shared: a %+v b %+v", a.Folds(), b.Folds())
	}
	b.ToggleFold(Fold{1, 3})
	if !b.Folded(2) || !a.Folded(1) || a.Folded(3) || a.Folds()[0] != (Fold{0, 2}) {
		t.Fatalf("views interfere: a %+v b %+v", a.Folds(), b.Folds())
	}
}

func TestEditsShiftAndDropFolds(t *testing.T) {
	t.Parallel()
	d := doc("a\nb\nc\nd\ne\nf\n")
	d.SetFolds([]Fold{{0, 2}, {4, 5}})
	// Insert a line before the second fold: it moves down; the first stays.
	d.SetCursor(at(3, 0), false)
	d.Newline()
	folds := d.Folds()
	if len(folds) != 2 || folds[0] != (Fold{0, 2}) || folds[1] != (Fold{5, 6}) {
		t.Fatalf("after an insert: %+v", folds)
	}
	// Insert inside the first fold's hidden lines: its end grows.
	d.SetCursor(at(1, 0), false)
	d.Newline()
	if folds = d.Folds(); folds[0] != (Fold{0, 3}) {
		t.Fatalf("after an insert inside: %+v", folds)
	}
	// Replace the second fold's whole range: it is dropped.
	d.SetSels([]Sel{{Anchor: at(6, 0), Cursor: at(7, 1)}}, 0)
	d.Insert("x")
	if folds = d.Folds(); len(folds) != 1 || folds[0] != (Fold{0, 3}) {
		t.Fatalf("after replacing a fold: %+v", folds)
	}
	// Undo restores the text and moves the first fold back.
	d.Undo()
	if folds = d.Folds(); folds[0] != (Fold{0, 3}) {
		t.Fatalf("after undo: %+v", folds)
	}
	d.Undo()
	if folds = d.Folds(); folds[0] != (Fold{0, 2}) {
		t.Fatalf("after undoing the inner insert: %+v", folds)
	}
}

func TestReconcileFoldsFollowsTheRegions(t *testing.T) {
	t.Parallel()
	d := doc("a\nb\nc\nd\ne\n")
	d.SetFolds([]Fold{{0, 3}})
	d.ReconcileFolds([]Fold{{0, 2}, {2, 4}})
	folds := d.Folds()
	if len(folds) != 1 || folds[0] != (Fold{0, 2}) {
		t.Fatalf("reconciled %+v", folds)
	}
	d.ReconcileFolds([]Fold{{2, 4}})
	if folds = d.Folds(); len(folds) != 0 {
		t.Fatalf("after its region went: %+v", folds)
	}
}

func TestVisibleLinesStepOverFolds(t *testing.T) {
	t.Parallel()
	d := foldDoc(t) // lines 0-8, the last empty
	d.SetFolds([]Fold{{1, 3}, {5, 6}})
	// Visible: 0 1 4 5 7 8.
	for i, want := range []int{0, 1, 4, 5, 7, 8, 8} {
		if got := d.VisibleLineAt(i); got != want {
			t.Fatalf("VisibleLineAt(%d) = %d, want %d", i, got, want)
		}
	}
	if d.VisibleLines() != 6 || d.HiddenBefore(5) != 2 || d.HiddenBefore(8) != 3 {
		t.Fatalf("VisibleLines %d HiddenBefore(5) %d HiddenBefore(8) %d", d.VisibleLines(), d.HiddenBefore(5), d.HiddenBefore(8))
	}
	if d.VisibleFrom(2) != 4 || d.VisibleFrom(4) != 4 || d.VisibleUpTo(6) != 5 || d.VisibleUpTo(7) != 7 {
		t.Fatalf("VisibleFrom(2) %d VisibleFrom(4) %d VisibleUpTo(6) %d VisibleUpTo(7) %d", d.VisibleFrom(2), d.VisibleFrom(4), d.VisibleUpTo(6), d.VisibleUpTo(7))
	}
	if !d.HasFolds() {
		t.Fatal("HasFolds with two folds")
	}
	// A fold that runs to the last line: the last visible line is its start.
	d.SetFolds([]Fold{{6, 8}})
	if got := d.VisibleLineAt(100); got != 6 {
		t.Fatalf("VisibleLineAt past the end = %d, want 6", got)
	}
}

func TestShiftFoldsFollowsAnEditsLines(t *testing.T) {
	t.Parallel()
	folds := []Fold{{0, 2}, {4, 8}, {10, 12}}
	for _, tc := range []struct {
		name string
		hs   Hunks
		want []Fold
	}{
		{"nothing", nil, folds},
		{"a line added inside the second", Hunks{{5, 6, 5, 7}}, []Fold{{0, 2}, {4, 9}, {11, 13}}},
		{"two lines removed before the third", Hunks{{9, 12, 9, 10}}, []Fold{{0, 2}, {4, 8}, {9, 10}}},
		{"the second's lines replaced by one", Hunks{{4, 9, 4, 5}}, []Fold{{0, 2}, {6, 8}}},
		{"the second's end removed", Hunks{{7, 9, 7, 7}}, []Fold{{0, 2}, {4, 6}, {8, 10}}},
		{"the first two merged into one start", Hunks{{0, 5, 0, 1}}, []Fold{{0, 4}, {6, 8}}},
	} {
		if got := ShiftFolds(folds, tc.hs); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestDocReconcileFoldsEveryView(t *testing.T) {
	t.Parallel()
	d := New(buffer.FromString("a\nb\nc\nd\ne\n"))
	d.AddView(1, UnshownView)
	d.View(UnshownView).SetFolds([]Fold{{0, 2}})
	d.View(1).SetFolds([]Fold{{1, 3}})
	d.ReconcileFolds([]Fold{{0, 3}})
	if got := d.View(UnshownView).Folds(); len(got) != 1 || got[0] != (Fold{0, 3}) {
		t.Fatalf("the unshown view: %+v", got)
	}
	if got := d.View(1).Folds(); len(got) != 0 {
		t.Fatalf("view 1 kept a fold with no range: %+v", got)
	}
}

func TestCollapsedHideWholeOutsideTheFolds(t *testing.T) {
	t.Parallel()
	d := foldDoc(t)
	d.SetFolds([]Fold{{Start: 5, End: 6}})
	d.SetCollapsed([]Fold{{Start: 1, End: 2}})
	for line, want := range []bool{false, true, true, false, false, false, true, false} {
		if got := d.Folded(line); got != want {
			t.Fatalf("Folded(%d) = %v, want %v", line, got, want)
		}
	}
	if _, ok := d.FoldAt(1); ok || len(d.Folds()) != 1 || d.VisibleLines() != 6 {
		t.Fatalf("folds %+v, visible %d", d.Folds(), d.VisibleLines())
	}
	d.UnfoldAll()
	if !d.Folded(1) || d.Folded(6) {
		t.Fatal("Unfold All touched the collapsed range, or kept the fold")
	}
	d.SetCursor(buffer.Pos{Line: 4}, false)
	d.Insert("x\n") // a line above moves the range down
	if c := d.Collapsed(); len(c) != 1 || c[0] != (Fold{1, 2}) {
		t.Fatalf("collapsed after an edit below: %+v", c)
	}
	d.SetCursor(buffer.Pos{}, false)
	d.Insert("y\n")
	if c := d.Collapsed(); len(c) != 1 || c[0] != (Fold{2, 3}) {
		t.Fatalf("collapsed after an edit above: %+v", c)
	}
	if c, ok := d.CollapsedFrom(2); !ok || c != (Fold{2, 3}) {
		t.Fatalf("CollapsedFrom(2) = %+v %v", c, ok)
	}
	if _, ok := d.CollapsedFrom(1); ok {
		t.Fatal("CollapsedFrom(1) found a range starting elsewhere")
	}
	if !d.Reveal(3) || d.Folded(3) || len(d.Collapsed()) != 0 {
		t.Fatal("Reveal kept the collapsed range")
	}
}
