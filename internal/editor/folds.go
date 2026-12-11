package editor

import (
	"slices"
	"sort"

	"github.com/lunguini/penne/internal/buffer"
)

// Fold is a folded run of lines: Start is its first line, which stays
// visible with a placeholder, and the lines after it through End are
// hidden. Folds belong to a view: the same document folds differently in
// another pane, and a pane keeps a file's folds when it switches tabs.
type Fold struct{ Start, End int }

// Folds returns the view's folds, outermost first: sorted by start line,
// the widest at a start line before any narrower one.
func (v *View) Folds() []Fold {
	if v == nil || v.selections == nil {
		return nil
	}
	return append([]Fold(nil), v.folds...)
}

// SetFolds replaces the view's folds with folds (a copy), dropping the ones
// that hide nothing.
func (v *View) SetFolds(folds []Fold) {
	if v == nil || v.selections == nil {
		return
	}
	v.folds = append(v.folds[:0], folds...)
	v.normalizeFolds()
}

// FoldAt is the fold whose first line is line, and whether there is one.
func (v *View) FoldAt(line int) (Fold, bool) {
	if v == nil || v.selections == nil {
		return Fold{}, false
	}
	i := sort.Search(len(v.folds), func(i int) bool { return v.folds[i].Start >= line })
	if i < len(v.folds) && v.folds[i].Start == line {
		return v.folds[i], true
	}
	return Fold{}, false
}

// Folded reports whether line is hidden by a fold.
func (v *View) Folded(line int) bool {
	_, ok := v.hiddenAt(line)
	return ok
}

// hiddenAt is the hidden range that holds line, and whether there is one.
func (v *View) hiddenAt(line int) ([2]int, bool) {
	if v == nil || v.selections == nil {
		return [2]int{}, false
	}
	i := sort.Search(len(v.hidden), func(i int) bool { return v.hidden[i][1] >= line })
	if i < len(v.hidden) && v.hidden[i][0] <= line {
		return v.hidden[i], true
	}
	return [2]int{}, false
}

// HasFolds reports whether the view folds anything.
func (v *View) HasFolds() bool { return v != nil && v.selections != nil && len(v.folds) > 0 }

// VisibleFrom is line when no fold hides it, else the first line after
// the hidden run that holds it (which may be past the last line).
func (v *View) VisibleFrom(line int) int {
	if h, ok := v.hiddenAt(line); ok {
		return h[1] + 1
	}
	return line
}

// VisibleUpTo is line when no fold hides it, else the line before the
// hidden run that holds it: the fold's first line.
func (v *View) VisibleUpTo(line int) int {
	if h, ok := v.hiddenAt(line); ok {
		return h[0] - 1
	}
	return line
}

// HiddenBefore is how many lines before line a fold hides.
func (v *View) HiddenBefore(line int) int {
	if v == nil || v.selections == nil {
		return 0
	}
	n := 0
	for _, h := range v.hidden {
		if h[0] >= line {
			break
		}
		n += min(h[1], line-1) - h[0] + 1
	}
	return n
}

// VisibleLineAt is the index-th visible line, or the last line.
func (v *View) VisibleLineAt(index int) int {
	if v == nil || v.selections == nil {
		return max(index, 0)
	}
	line := max(index, 0)
	for _, h := range v.hidden { // sorted and apart: each one before line pushes it on
		if h[0] > line {
			break
		}
		line += h[1] - h[0] + 1
	}
	return max(v.VisibleUpTo(min(line, v.text.Lines()-1)), 0)
}

// VisibleLines is how many of the document's lines no fold hides.
func (v *View) VisibleLines() int {
	if v == nil || v.selections == nil {
		return 0
	}
	return v.text.Lines() - v.HiddenBefore(v.text.Lines())
}

// ToggleFold folds f, or unfolds the fold at its start line when it is the
// same fold. It reports whether the start line is folded now.
func (v *View) ToggleFold(f Fold) bool {
	if v == nil || v.selections == nil {
		return false
	}
	if old, ok := v.FoldAt(f.Start); ok && old == f {
		v.folds = slices.DeleteFunc(v.folds, func(other Fold) bool { return other.Start == f.Start })
		v.normalizeFolds()
		return false
	}
	v.folds = append(slices.DeleteFunc(v.folds, func(other Fold) bool { return other.Start == f.Start }), f)
	v.normalizeFolds()
	return true
}

// SetCollapsed hides each of ranges whole, Start through End: lines the
// app shows otherwise (a diagram in place of its source), outside the
// folds. They take no part in FoldAt, FoldAll, UnfoldAll or the folds'
// reconciling; Reveal drops one that holds its line, and the app sets
// them afresh as the caret moves.
func (v *View) SetCollapsed(ranges []Fold) {
	if v == nil || v.selections == nil {
		return
	}
	if len(ranges) == 0 && len(v.collapsed) == 0 {
		return
	}
	v.collapsed = append(v.collapsed[:0], ranges...)
	v.normalizeFolds()
}

// CollapsedFrom is the collapsed range starting at line start, found
// without copying the ranges (a view asks it for every line it lays out).
func (v *View) CollapsedFrom(start int) (Fold, bool) {
	if v == nil || v.selections == nil {
		return Fold{}, false
	}
	c := v.collapsed
	k := sort.Search(len(c), func(k int) bool { return c[k].Start >= start })
	if k < len(c) && c[k].Start == start {
		return c[k], true
	}
	return Fold{}, false
}

// Collapsed is the view's collapsed ranges, sorted by start line.
func (v *View) Collapsed() []Fold {
	if v == nil || v.selections == nil {
		return nil
	}
	return append([]Fold(nil), v.collapsed...)
}

// FoldAll folds every one of regions (the foldable ranges of the text).
func (v *View) FoldAll(regions []Fold) { v.SetFolds(regions) }

// UnfoldAll removes every fold.
func (v *View) UnfoldAll() { v.SetFolds(nil) }

// Reveal unfolds whatever hides line, and reports whether it unfolded
// anything. A cursor, a selection or a match that lands in folded text
// brings the text back.
func (v *View) Reveal(line int) bool {
	if v == nil || v.selections == nil {
		return false
	}
	changed := false
	if n := len(v.collapsed); n > 0 {
		v.collapsed = slices.DeleteFunc(v.collapsed, func(c Fold) bool { return c.Start <= line && line <= c.End })
		changed = len(v.collapsed) != n
	}
	for v.Folded(line) {
		inner := -1
		for i, f := range v.folds {
			if f.Start < line && line <= f.End && (inner < 0 || f.Start > v.folds[inner].Start) {
				inner = i
			}
		}
		if inner < 0 {
			break
		}
		v.folds = slices.Delete(v.folds, inner, inner+1)
		changed = true
	}
	if changed {
		v.normalizeFolds()
	}
	return changed
}

// ReconcileFolds keeps each fold whose start line still begins one of
// regions, ending it where that region ends now (an edit inside a folded
// function moves its closing line), and drops the rest.
func (v *View) ReconcileFolds(regions []Fold) {
	if v == nil || v.selections == nil {
		return
	}
	v.reconcileFolds(regions)
}

// ReconcileFolds is View.ReconcileFolds for every view of the document.
func (d *Doc) ReconcileFolds(regions []Fold) {
	if d.docCore == nil {
		return
	}
	for _, vs := range d.views {
		vs.reconcileFolds(regions)
	}
}

func (vs *selections) reconcileFolds(regions []Fold) {
	if len(vs.folds) == 0 {
		return
	}
	kept := vs.folds[:0]
	for _, f := range vs.folds {
		i := sort.Search(len(regions), func(i int) bool { return regions[i].Start >= f.Start })
		if i < len(regions) && regions[i].Start == f.Start {
			kept = append(kept, regions[i])
		}
	}
	vs.folds = kept
	vs.normalizeFolds()
}

// ShiftFolds is folds (sorted by start line, one per start) moved with an
// edit's lines, as a new slice: a range after the edit moves by the lines
// it added or removed, one around it grows or shrinks, and a line inside
// the replaced lines that went ends up on the edit's last line. A range
// left hiding nothing is dropped, and of two that meet at a start line the
// wider is kept. Apps keep parsed ranges near the text until a new parse.
func ShiftFolds(folds []Fold, e Edit) []Fold {
	if e.Lines == 0 {
		return folds
	}
	last := e.From + e.Lines - 1
	move := func(line int) int {
		if at, ok := e.Moved(line); ok {
			return at
		}
		return min(line, last) // a replaced line that went lands on the edit's last
	}
	out := make([]Fold, 0, len(folds))
	for _, f := range folds {
		f = Fold{Start: move(f.Start), End: move(f.End)}
		switch n := len(out); {
		case f.End <= f.Start:
		case n > 0 && out[n-1].Start == f.Start:
			out[n-1].End = max(out[n-1].End, f.End)
		default:
			out = append(out, f)
		}
	}
	return out
}

// normalizeFolds sorts the folds, keeps the widest at a start line, drops
// the ones that hide nothing, and rebuilds the hidden ranges they cover.
func (vs *selections) normalizeFolds() {
	sort.SliceStable(vs.folds, func(i, j int) bool {
		if vs.folds[i].Start != vs.folds[j].Start {
			return vs.folds[i].Start < vs.folds[j].Start
		}
		return vs.folds[i].End > vs.folds[j].End
	})
	kept := vs.folds[:0]
	for _, f := range vs.folds {
		if f.Start < 0 || f.End <= f.Start {
			continue
		}
		if len(kept) > 0 && kept[len(kept)-1].Start == f.Start {
			continue
		}
		kept = append(kept, f)
	}
	vs.folds = kept
	vs.collapsed = slices.DeleteFunc(vs.collapsed, func(c Fold) bool { return c.Start < 0 || c.End < c.Start })
	slices.SortFunc(vs.collapsed, func(a, b Fold) int { return a.Start - b.Start })
	spans := make([][2]int, 0, len(vs.folds)+len(vs.collapsed))
	for _, f := range vs.folds {
		spans = append(spans, [2]int{f.Start + 1, f.End})
	}
	for _, c := range vs.collapsed {
		spans = append(spans, [2]int{c.Start, c.End})
	}
	slices.SortFunc(spans, func(a, b [2]int) int { return a[0] - b[0] })
	vs.hidden = vs.hidden[:0]
	for _, sp := range spans {
		lo, hi := sp[0], sp[1]
		if n := len(vs.hidden); n > 0 && lo <= vs.hidden[n-1][1]+1 {
			vs.hidden[n-1][1] = max(vs.hidden[n-1][1], hi)
			continue
		}
		vs.hidden = append(vs.hidden, [2]int{lo, hi})
	}
}

// adjustFolds moves every view's folds (and marks) with an edit's changes. A fold
// whose first line is replaced moves with the text that replaced it; one
// whose whole range is replaced hides nothing and is dropped.
func (d *docCore) adjustFolds(edits []editTransform, reverse bool) {
	for _, vs := range d.views {
		for i := range vs.folds {
			vs.folds[i] = transformFold(vs.folds[i], edits, reverse)
		}
		for i := range vs.collapsed {
			vs.collapsed[i] = transformFold(vs.collapsed[i], edits, reverse)
		}
		for i := range vs.marks {
			vs.marks[i] = transformMark(vs.marks[i], edits, reverse)
		}
		vs.normalizeFolds()
	}
}

func transformFold(f Fold, edits []editTransform, reverse bool) Fold {
	start, end := buffer.Pos{Line: f.Start}, buffer.Pos{Line: f.End}
	for _, e := range edits {
		t := e
		if reverse {
			t = editTransform{from: e.from, to: e.end, end: e.to}
		}
		start, end = transform(start, t), transform(end, t)
	}
	return Fold{Start: start.Line, End: end.Line}
}
