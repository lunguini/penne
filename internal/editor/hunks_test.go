package editor

import (
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/buffer"
)

func TestHunksSayWhereALineIs(t *testing.T) {
	t.Parallel()
	// Two lines added above 3, 5-7 became two, 9 and 10 are gone.
	hs := Hunks{{3, 3, 3, 5}, {5, 8, 7, 9}, {9, 11, 10, 10}}
	for line, want := range map[int]struct {
		at   int
		fate Fate
	}{
		0: {0, Kept}, 2: {2, Kept}, 3: {5, Kept}, 4: {6, Kept},
		5: {7, Rewritten}, 6: {8, Rewritten}, 7: {8, Gone},
		8: {9, Kept}, 9: {10, Gone}, 10: {10, Gone}, 11: {10, Kept}, 20: {19, Kept},
	} {
		if at, fate := hs.At(line); at != want.at || fate != want.fate {
			t.Errorf("At(%d) = %d, %d; want %d, %d", line, at, fate, want.at, want.fate)
		}
	}
	if got := hs.Unchanged(1, 13); !slices.Equal(got, [][2]int{{1, 3}, {5, 7}, {9, 10}, {10, 12}}) {
		t.Errorf("Unchanged = %v", got)
	}
	if e := hs.Edit(); e != (Edit{From: 3, To: 10, Lines: 7}) {
		t.Errorf("Edit = %+v", e)
	}
	if at, fate := Hunks(nil).At(7); at != 7 || fate != Kept {
		t.Errorf("nothing changed: At(7) = %d, %d", at, fate)
	}
}

func lines(t buffer.Text) []string { return t.LinesRange(nil, 0, t.Lines()) }

// turns checks that hs, applied to a, gives b, in order and apart.
func turns(t *testing.T, hs Hunks, a, b buffer.Text) {
	t.Helper()
	old, now := lines(a), lines(b)
	var got []string
	at := 0
	for _, h := range hs {
		if h.A0 < at || h.A1 < h.A0 || h.B1 < h.B0 || h.B1 > len(now) || h.A1 > len(old) || len(got)+h.A0-at != h.B0 {
			t.Fatalf("hunks %v of %q to %q", hs, old, now)
		}
		got = append(append(got, old[at:h.A0]...), now[h.B0:h.B1]...)
		at = h.A1
	}
	if got = append(got, old[at:]...); !slices.Equal(got, now) {
		t.Fatalf("hunks %v turn %q into %q, not %q", hs, old, got, now)
	}
	for i := range old { // a line said to be kept is
		if k, fate := hs.At(i); fate == Kept && now[k] != old[i] || k > len(now) {
			t.Fatalf("hunks %v: line %d of %q is not line %d of %q", hs, i, old, k, now)
		}
	}
}

// Whatever happens to a document, what it says became of its lines is so:
// each edit alone, and all since it was last asked as one.
func TestADocumentTellsWhatBecameOfItsLines(t *testing.T) {
	t.Parallel()
	for seed := range uint64(60) {
		r := rand.New(rand.NewPCG(seed, 7))
		var src []string
		for i := range 12 {
			src = append(src, strings.Repeat(" ", r.IntN(2))+strconv.Itoa(i))
		}
		d := New(buffer.New(src))
		d.AddView(1, UnshownView)
		first := d.Text()
		var all Hunks
		for range 120 {
			v := d.View(r.IntN(2))
			before, version := d.Text(), d.Version()
			var sels []Sel
			for range 1 + r.IntN(3) {
				a, b := r.IntN(d.Lines()), r.IntN(d.Lines())
				if r.IntN(2) == 0 {
					b = a
				}
				sels = append(sels, Sel{Anchor: buffer.Pos{Line: a, Col: r.IntN(len(d.Line(a)) + 1)}, Cursor: buffer.Pos{Line: b, Col: r.IntN(len(d.Line(b)) + 1)}})
			}
			v.SetSels(sels, 0)
			for range 1 + r.IntN(3) {
				switch r.IntN(9) {
				case 0, 1:
					v.Insert([]string{"x", "\n", "y\nz", "a\nb\n", " "}[r.IntN(5)])
				case 2:
					v.Backspace()
				case 3:
					v.Delete()
				case 4, 5:
					v.Undo()
				case 6:
					v.Redo()
				case 7:
					d.TidyForSave(true, true)
				case 8:
					next := slices.Insert(lines(d.Text()), r.IntN(d.Lines()+1), "new "+strconv.Itoa(r.IntN(99)))
					if r.IntN(2) == 0 {
						next = slices.Delete(next, 0, 1)
					}
					d.ReplaceText(d.Text().WithLines(next))
				}
			}
			c, ok := d.TakeChange()
			if !ok {
				if d.Version() != version {
					t.Fatal("a change was not told")
				}
				continue
			}
			if c.Version != version || !slices.Equal(lines(c.Before), lines(before)) {
				t.Fatal("told of another text")
			}
			turns(t, c.Hunks, before, d.Text())
			turns(t, c.Hunks.Inverse(), d.Text(), before)
			all = all.Then(c.Hunks)
			turns(t, all, first, d.Text())
		}
		if _, ok := d.TakeChange(); ok {
			t.Fatal("told twice")
		}
	}
}

// Changes apart stay apart: what is between two of them has not changed.
func TestEditsApartKeepTheLinesBetween(t *testing.T) {
	t.Parallel()
	d := New(buffer.New(strings.Split("0 1 2 3 4 5 6 7 8 9", " ")))
	v := d.View(UnshownView)
	v.SetSels([]Sel{caret(buffer.Pos{Line: 1, Col: 1}), caret(buffer.Pos{Line: 7})}, 0)
	v.Insert("\n") // at a line's end, and at another's start
	want := Hunks{{2, 2, 2, 3}, {7, 7, 8, 9}}
	if c, _ := d.TakeChange(); !slices.Equal(c.Hunks, want) {
		t.Fatalf("typed: %v", c.Hunks)
	}
	v.Undo()
	if c, _ := d.TakeChange(); !slices.Equal(c.Hunks, want.Inverse()) {
		t.Fatalf("undone: %v", c.Hunks)
	}
}

// A text put in whole moves every view with its lines, and so do undo and
// redo of it.
func TestReplaceTextByKeepsEveryViewsPlace(t *testing.T) {
	t.Parallel()
	d := New(buffer.New(strings.Split("0 1 2 3 4 5 6 7 8 9", " ")))
	d.AddView(1, UnshownView)
	d.View(UnshownView).SetCursor(buffer.Pos{Line: 4, Col: 1}, false)
	d.View(1).SetCursor(buffer.Pos{Line: 8}, false)
	d.View(1).SetFolds([]Fold{{5, 7}})
	places := func() [4]int {
		f := d.View(1).Folds()
		return [4]int{d.View(UnshownView).Cursor().Line, d.View(1).Cursor().Line, f[0].Start, f[0].End}
	}
	d.ReplaceTextBy(buffer.New(strings.Split("a b 0 1 2 3 4 5 6 7 c 8 9", " ")), Hunks{{0, 0, 0, 2}, {8, 8, 10, 11}})
	if got := places(); got != [4]int{6, 11, 7, 9} {
		t.Fatalf("replaced: %v", got)
	}
	d.View(1).SetCursor(buffer.Pos{Line: 3}, false) // moved since: it follows the lines
	d.View(1).Undo()
	if got := places(); got != [4]int{4, 1, 5, 7} {
		t.Fatalf("undone: %v", got)
	}
	d.View(1).Redo()
	if got := places(); got != [4]int{6, 3, 7, 9} {
		t.Fatalf("redone: %v", got)
	}
}
