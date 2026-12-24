package editor

import (
	"slices"
	"sort"

	"github.com/lunguini/penne/internal/buffer"
)

// Hunk is one change between two texts: lines [A0, A1) of the old became
// lines [B0, B1) of the new. Either may be empty: lines added, or removed.
type Hunk struct{ A0, A1, B0, B1 int }

// Added and Deleted report a change that only adds, or only removes, lines.
func (h Hunk) Added() bool   { return h.A0 == h.A1 }
func (h Hunk) Deleted() bool { return h.B0 == h.B1 }

// Hunks are all the changes between two texts, in order and apart. They say
// where each line of the old text is in the new one, however the text
// changed: typed (Doc.TakeChange), undone, or read again from a file.
type Hunks []Hunk

// Fate is what became of a line.
type Fate uint8

const (
	Kept      Fate = iota // the same text
	Rewritten             // another line stands in its place
	Gone                  // nothing does: its place is where it was
)

// At is where the old text's line i is in the new one: moved with what
// changed above it; one rewritten, as far into the new lines as it was
// into the old; one gone, on the last of the new lines there, or where it
// was when there are none (then it may be one past the last line).
func (hs Hunks) At(i int) (at int, fate Fate) {
	k := hs.past(i)
	if k < len(hs) && hs[k].A0 <= i {
		h := hs[k]
		if at = h.B0 + i - h.A0; at < h.B1 {
			return at, Rewritten
		}
		return max(h.B1-1, h.B0), Gone
	}
	if k > 0 {
		i += hs[k-1].B1 - hs[k-1].A1
	}
	return i, Kept
}

// Moves reports whether some line is elsewhere: typing in one moves none.
func (hs Hunks) Moves() bool {
	return slices.ContainsFunc(hs, func(h Hunk) bool { return h.A1-h.A0 != h.B1-h.B0 })
}

// past is the first change with old lines at i or after it.
func (hs Hunks) past(i int) int {
	return sort.Search(len(hs), func(k int) bool { return hs[k].A1 > i })
}

// end is At for the last line of a range: one gone with nothing in its
// place ends it on the line before.
func (hs Hunks) end(i int) int {
	at, fate := hs.At(i)
	if k := hs.past(i); fate == Gone && hs[k].B0 == hs[k].B1 {
		at--
	}
	return at
}

// Unchanged is what is left of the old text's lines [from, to), as ranges
// of the new text's lines.
func (hs Hunks) Unchanged(from, to int) [][2]int {
	var out [][2]int
	for k := hs.past(from); from < to; k++ {
		end := to
		if k < len(hs) {
			end = min(end, hs[k].A0)
		}
		if from < end {
			at, _ := hs.At(from)
			out = append(out, [2]int{at, at + end - from})
		}
		if k >= len(hs) {
			break
		}
		from = max(from, hs[k].A1)
	}
	return out
}

// Carry is old, what is known of each of the old text's lines, for the new
// text's: moved with the lines that are kept, fresh for the others. old is
// used up: typing in a line of a long file changes it in place.
func Carry[T any](old []T, hs Hunks, fresh T) []T {
	if !hs.Moves() {
		for _, h := range hs {
			for i := h.A0; i < min(h.A1, len(old)); i++ {
				old[i] = fresh
			}
		}
		return old
	}
	n := len(old)
	if len(hs) > 0 {
		n += hs[len(hs)-1].B1 - hs[len(hs)-1].A1
	}
	out := make([]T, 0, max(n, 0))
	from := 0
	for _, h := range hs {
		to := max(min(h.A0, len(old)), from)
		out = append(out, old[from:to]...)
		for range h.B1 - h.B0 {
			out = append(out, fresh)
		}
		from = max(min(h.A1, len(old)), from)
	}
	return append(out, old[from:]...)
}

// Inverse turns the new text back into the old.
func (hs Hunks) Inverse() Hunks {
	out := make(Hunks, len(hs))
	for i, h := range hs {
		out[i] = Hunk{h.B0, h.B1, h.A0, h.A1}
	}
	return out
}

// Edit is one edit that covers all of the changes, as EditBetween has it.
func (hs Hunks) Edit() Edit {
	if len(hs) == 0 {
		return Edit{}
	}
	first, last := hs[0], hs[len(hs)-1]
	from, aEnd, bEnd := first.A0, last.A1, last.B1
	if aEnd == from || bEnd == from {
		if from > 0 {
			from--
		} else {
			aEnd, bEnd = aEnd+1, bEnd+1
		}
	}
	return Edit{From: from, To: aEnd - 1, Lines: bEnd - from}
}

// Then is hs followed by next, changes to the text hs made, as one.
func (hs Hunks) Then(next Hunks) Hunks {
	switch {
	case len(hs) == 0:
		return next
	case len(next) == 0:
		return hs
	}
	out := make(Hunks, 0, len(hs)+len(next))
	i, j := 0, 0
	before, after := 0, 0 // how far the middle text's lines are past the old's, the new's past the middle's
	for i < len(hs) || j < len(next) {
		// lo and hi bound, in the middle text, changes that meet.
		var lo, hi int
		if j == len(next) || i < len(hs) && hs[i].B0 <= next[j].A0 {
			lo, hi = hs[i].B0, hs[i].B0
		} else {
			lo, hi = next[j].A0, next[j].A0
		}
		meets := func(from, to int) bool { return from < hi || from == hi && (lo == hi || from == to) }
		h := Hunk{A0: lo - before, B0: lo + after}
		for {
			if i < len(hs) && meets(hs[i].B0, hs[i].B1) {
				hi, before = max(hi, hs[i].B1), hs[i].B1-hs[i].A1
				i++
			} else if j < len(next) && meets(next[j].A0, next[j].A1) {
				hi, after = max(hi, next[j].A1), next[j].B1-next[j].A1
				j++
			} else {
				break
			}
		}
		if h.A1, h.B1 = hi-before, hi+after; h.A0 < h.A1 || h.B0 < h.B1 {
			out = append(out, h)
		}
	}
	return out
}

// HunksBetween is the one block of lines that differs between two texts
// (none: they are the same). A diff of them can say more.
func HunksBetween(a, b buffer.Text) Hunks {
	from, aEnd, bEnd, same := buffer.Diff(a, b)
	if same {
		return nil
	}
	return Hunks{{from, aEnd, from, bEnd}}
}

// hunksOf is what the edits of one step, each made after those below it in
// the text, did to the lines of before, which became after.
func hunksOf(edits []editTransform, before, after buffer.Text) Hunks {
	var out Hunks
	delta := 0
	for _, e := range slices.Backward(edits) {
		h := Hunk{A0: e.from.Line, A1: e.to.Line + 1, B0: e.from.Line + delta}
		delta += e.end.Line - e.to.Line
		if n := len(out); n > 0 && h.A0 < out[n-1].A1 { // two on one line
			h.A0, h.B0 = out[n-1].A0, out[n-1].B0
			out = out[:n-1]
		}
		h.B1 = h.A1 + delta
		out = append(out, h)
	}
	return out.Trimmed(before.Line, after.Line)
}

// Trimmed is hs without the lines at a change's ends that are the same in
// both texts, whose lines before and after give: a line break typed at a
// line's end adds a line and changes none.
func (hs Hunks) Trimmed(before, after func(int) string) Hunks {
	out := hs[:0]
	for _, h := range hs {
		for h.A0 < h.A1 && h.B0 < h.B1 && before(h.A0) == after(h.B0) {
			h.A0, h.B0 = h.A0+1, h.B0+1
		}
		for h.A0 < h.A1 && h.B0 < h.B1 && before(h.A1-1) == after(h.B1-1) {
			h.A1, h.B1 = h.A1-1, h.B1-1
		}
		if h.A0 < h.A1 || h.B0 < h.B1 {
			out = append(out, h)
		}
	}
	return out
}

// TextChange is what became of a document's text since it was last taken.
type TextChange struct {
	Before  buffer.Text
	Version uint64 // Before's
	Hunks   Hunks  // none: no line changed, only how the last one ends
}

// changed notes that before, at version, became the text by hs.
func (d *docCore) changed(before buffer.Text, version uint64, hs Hunks) {
	if d.pending == nil {
		d.pending = &TextChange{Before: before, Version: version, Hunks: hs}
		return
	}
	d.pending.Hunks = d.pending.Hunks.Then(hs)
}

// TakeChange is what the text went through since the last call, once; ok is
// false when it did not change. The document's own selections, folds and
// marks have moved with it; what else is tied to its lines moves by it.
func (d *docCore) TakeChange() (c TextChange, ok bool) {
	if d == nil || d.pending == nil {
		return TextChange{}, false
	}
	c, d.pending = *d.pending, nil
	return c, true
}

// moveSels moves a view's selections by hs, for a change known by its lines
// only: columns stay, as far as the new lines go (normalize).
func (vs *selections) moveSels(hs Hunks) {
	for i, sel := range vs.sels {
		vs.sels[i] = Sel{Anchor: hs.pos(sel.Anchor), Cursor: hs.pos(sel.Cursor), goal: -1}
	}
}

// moveRanges is moveSels for a view's folds and marks.
func (vs *selections) moveRanges(hs Hunks) {
	for i := range vs.marks {
		vs.marks[i].From, vs.marks[i].To = hs.pos(vs.marks[i].From), hs.pos(vs.marks[i].To)
	}
	vs.folds, vs.collapsed = ShiftFolds(vs.folds, hs), ShiftFolds(vs.collapsed, hs)
	vs.normalizeFolds()
}

func (hs Hunks) pos(p buffer.Pos) buffer.Pos {
	p.Line, _ = hs.At(p.Line)
	return p
}
