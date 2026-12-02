package editor

import (
	"math/rand/v2"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/buffer"
)

func cursors(d *View) []buffer.Pos {
	sels, _ := d.Sels()
	out := make([]buffer.Pos, len(sels))
	for i, s := range sels {
		out[i] = s.Cursor
	}
	return out
}

func multi(s string, ps ...buffer.Pos) *View {
	d := doc(s)
	d.SetCursor(ps[0], false)
	for _, p := range ps[1:] {
		d.AddCursor(p)
	}
	return d
}

func TestMultiCursorTypingNewlineBackspaceUndo(t *testing.T) {
	d := multi("ab\ncd\nef", at(0, 1), at(1, 1), at(2, 1))
	for _, r := range "XY" {
		d.Insert(string(r))
	}
	if got := d.Text().String(); got != "aXYb\ncXYd\neXYf" {
		t.Fatalf("typing: %q", got)
	}
	if got := cursors(d); len(got) != 3 || got[0] != at(0, 3) || got[2] != at(2, 3) {
		t.Fatalf("cursors after typing: %v", got)
	}
	d.Newline()
	if got := d.Text().String(); got != "aXY\nb\ncXY\nd\neXY\nf" {
		t.Fatalf("newline: %q", got)
	}
	d.Backspace()
	d.Backspace()
	if got := d.Text().String(); got != "aXb\ncXd\neXf" {
		t.Fatalf("backspace ×2: %q", got)
	}
	// One undo step per multi-cursor edit; typing coalesced into one.
	d.Undo() // backspaces
	d.Undo() // newline
	d.Undo() // typing
	if got := d.Text().String(); got != "ab\ncd\nef" || len(cursors(d)) != 3 {
		t.Fatalf("undo: %q, %d cursors", got, len(cursors(d)))
	}
}

func TestViewsKeepTheirSelectionsThroughEditsUndoAndRedo(t *testing.T) {
	d := New(buffer.FromString("alpha beta omega"))
	d.AddView(1, UnshownView)
	a, b := d.View(UnshownView), d.View(1)
	b.SetCursor(at(0, 13), false)
	a.SetCursor(at(0, 6), false)
	a.Insert("x ")

	if got := b.Cursor(); got != at(0, 15) {
		t.Fatalf("other view cursor after edit: %v", got)
	}
	if !b.Undo() || d.Text().String() != "alpha beta omega" || b.Cursor() != at(0, 13) {
		t.Fatalf("undo: text %q cursor %v", d.Text().String(), b.Cursor())
	}
	if !b.Redo() || d.Text().String() != "alpha x beta omega" || b.Cursor() != at(0, 15) {
		t.Fatalf("redo: text %q cursor %v", d.Text().String(), b.Cursor())
	}
}

func TestViewHandlesKeepIndependentCarets(t *testing.T) {
	d := New(buffer.FromString("abcdef"))
	d.AddView(1, UnshownView)
	a, b := d.View(UnshownView), d.View(1)
	a.SetCursor(at(0, 1), false)
	b.SetCursor(at(0, 4), false)

	a.Insert("X")
	if got := d.Text().String(); got != "aXbcdef" || a.Cursor() != at(0, 2) || b.Cursor() != at(0, 5) {
		t.Fatalf("view A insert: text %q, A %v, B %v", got, a.Cursor(), b.Cursor())
	}

	b.SetCursor(at(0, 0), false)
	b.Insert("Y")
	if got := d.Text().String(); got != "YaXbcdef" || b.Cursor() != at(0, 1) || a.Cursor() != at(0, 3) {
		t.Fatalf("view B insert: text %q, A %v, B %v", got, a.Cursor(), b.Cursor())
	}
	if !a.Undo() || d.Text().String() != "aXbcdef" || a.Cursor() != at(0, 2) || b.Cursor() != at(0, 0) {
		t.Fatalf("undo in A: text %q, A %v, B %v", d.Text().String(), a.Cursor(), b.Cursor())
	}
}

func TestReplaceRangesKeepsSelectionsThroughUndoAndRedo(t *testing.T) {
	doc := New(buffer.FromString("alpha\nbeta\ngamma"))
	v := doc.View(UnshownView)
	v.SetSels([]Sel{
		{Anchor: at(0, 1), Cursor: at(1, 2)},
		{Anchor: at(2, 2), Cursor: at(2, 2)},
	}, 1)
	original, primary := v.Sels()
	edit := v.ReplaceRanges(
		[]Match{{From: at(0, 0), To: at(0, 0)}, {From: at(2, 0), To: at(2, 0)}},
		[]string{"x", "y"}, true,
	)
	if got := v.Text().String(); got != "xalpha\nbeta\nygamma" || edit.Lines == 0 {
		t.Fatalf("replace ranges: text %q, edit %+v", got, edit)
	}
	shifted, gotPrimary := v.Sels()
	if gotPrimary != primary || shifted[0].Anchor != at(0, 2) || shifted[0].Cursor != at(1, 2) || shifted[1].Cursor != at(2, 3) {
		t.Fatalf("selections after replace: %v primary %d", shifted, gotPrimary)
	}
	if !v.Undo() || v.Text().String() != "alpha\nbeta\ngamma" {
		t.Fatal("undo did not restore the text")
	}
	if got, p := v.Sels(); p != primary || got[0].Anchor != original[0].Anchor || got[0].Cursor != original[0].Cursor || got[1].Anchor != original[1].Anchor || got[1].Cursor != original[1].Cursor {
		t.Fatalf("selections after undo: %v primary %d, want %v primary %d", got, p, original, primary)
	}
	if !v.Redo() || v.Text().String() != "xalpha\nbeta\nygamma" {
		t.Fatal("redo did not restore the edits")
	}
	shifted, gotPrimary = v.Sels()
	if gotPrimary != primary || shifted[0].Anchor != at(0, 2) || shifted[0].Cursor != at(1, 2) || shifted[1].Cursor != at(2, 3) {
		t.Fatalf("selections after redo: %v primary %d", shifted, gotPrimary)
	}
}

func TestCopyViewUpdatesAnExistingHandle(t *testing.T) {
	d := New(buffer.FromString("abcdef"))
	d.AddView(1, UnshownView)
	a, b := d.View(UnshownView), d.View(1)
	a.SetCursor(at(0, 1), false)
	b.SetCursor(at(0, 4), false)
	d.CopyView(UnshownView, 1)
	if got := b.Cursor(); got != at(0, 1) {
		t.Fatalf("existing view handle kept stale caret %v", got)
	}
}

func TestCheckpointStartsANewTypingStep(t *testing.T) {
	d := doc("")
	d.Insert("a")
	d.Insert("b")
	d.Checkpoint()
	d.Insert("c")
	if !d.Undo() || d.Text().String() != "ab" {
		t.Fatalf("undo after checkpoint: %q", d.Text().String())
	}
	if !d.Undo() || d.Text().String() != "" {
		t.Fatalf("undo before checkpoint: %q", d.Text().String())
	}
}

func TestUndoResetsTheEditingViewsVerticalGoal(t *testing.T) {
	d := doc("abcd\nx\nabcd")
	d.SetCursor(at(0, 3), false)
	d.Vertical(1, false)
	if d.sels[d.primary].goal != 3 {
		t.Fatalf("vertical goal before edit = %d", d.sels[d.primary].goal)
	}
	d.Insert("!")
	if !d.Undo() {
		t.Fatal("undo failed")
	}
	if got := d.sels[d.primary].goal; got != -1 {
		t.Fatalf("undo kept vertical goal %d", got)
	}
}

func TestViewsRebaseAcrossNewlinesAndSaveCleanup(t *testing.T) {
	d := New(buffer.FromString("first   \nword last"))
	d.AddView(1, UnshownView)
	a, b := d.View(UnshownView), d.View(1)
	b.SetCursor(at(1, 6), false)
	a.SetCursor(at(0, 0), false)
	a.Insert("new\n")
	if got := b.Cursor(); got != at(2, 6) {
		t.Fatalf("caret after newline insertion: %v", got)
	}
	if !b.Undo() || b.Cursor() != at(1, 6) {
		t.Fatalf("caret after undo: %v", b.Cursor())
	}
	if !b.Redo() || b.Cursor() != at(2, 6) {
		t.Fatalf("caret after redo: %v", b.Cursor())
	}

	d = New(buffer.FromString("tail   "))
	d.AddView(1, UnshownView)
	b = d.View(1)
	b.SetCursor(at(0, 6), false)
	if _, ok := d.TidyForSave(true, false); !ok {
		t.Fatal("save cleanup did not trim the line")
	}
	if got := b.Cursor(); got != at(0, 4) {
		t.Fatalf("caret after trimming: %v", got)
	}
	if !b.Undo() || b.Cursor() != at(0, 6) {
		t.Fatalf("caret after restoring trimmed text: %v", b.Cursor())
	}
	if !b.Redo() || b.Cursor() != at(0, 4) {
		t.Fatalf("caret after reapplying trim: %v", b.Cursor())
	}
}

func TestAddCursorTogglesAndMerges(t *testing.T) {
	d := multi("hello", at(0, 1), at(0, 3))
	if !d.Multi() {
		t.Fatal("no second cursor")
	}
	d.AddCursor(at(0, 3)) // on an existing cursor: removes it
	if d.Multi() {
		t.Fatal("⌥-click on a cursor did not remove it")
	}
	d.AddCursor(at(0, 1)) // the last one is never removed: adds a duplicate, merged
	if d.Multi() {
		t.Fatal("duplicate cursor not merged")
	}
	d = multi("hello world", at(0, 0), at(0, 6))
	d.End(true) // both extend to the line end: they overlap and merge
	if d.Multi() || d.SelectedText() != "hello world" {
		t.Fatalf("overlapping selections did not merge: %v %q", cursors(d), d.SelectedText())
	}
	d.Collapse()
	if d.Multi() {
		t.Fatal("collapse left several")
	}
}

func TestAdjacentDeletesMerge(t *testing.T) {
	d := multi("abcd", at(0, 1), at(0, 2), at(0, 3))
	d.Backspace() // deletes a, b, c
	if got := d.Text().String(); got != "d" || d.Multi() {
		t.Fatalf("got %q, multi=%v", got, d.Multi())
	}
	d = multi("abcd", at(0, 1), at(0, 2))
	d.Delete() // deletes b and c
	if got := d.Text().String(); got != "ad" {
		t.Fatalf("delete: %q", got)
	}
	// Deleting nothing anywhere leaves history alone, even after typing.
	d = multi("x", at(0, 0))
	d.Insert("y")
	d.SetCursor(at(0, 0), false)
	if _, ok := d.Backspace(); ok {
		t.Fatal("backspace at start reported a change")
	}
	d.Undo()
	if d.Text().String() != "x" {
		t.Fatal("a no-op edit damaged the undo history")
	}
}

func TestSelectNextMatch(t *testing.T) {
	d := doc("foo bar foo\nfoobar foo")
	d.SetCursor(at(0, 1), false)
	d.SelectNextMatch() // selects the word "foo"
	if d.SelectedText() != "foo" || d.Multi() {
		t.Fatalf("first ⌘D: %q", d.SelectedText())
	}
	d.SelectNextMatch()
	d.SelectNextMatch()
	d.SelectNextMatch()
	// foo (0,0), foo (0,8), foo in foobar (1,0), foo (1,7)
	if got := strings.Join(d.SelectedTexts(), ","); got != "foo,foo,foo,foo" {
		t.Fatalf("after ⌘D ×4: %q", got)
	}
	if d.SelectNextMatch() {
		t.Fatal("⌘D found a new match when all are selected")
	}
	d.Insert("X")
	if got := d.Text().String(); got != "X bar X\nXbar X" {
		t.Fatalf("typing over all matches: %q", got)
	}
	// Wrap-around: starting from the last occurrence finds the first.
	d = doc("ab ab ab")
	d.Select(at(0, 6), at(0, 8))
	d.SelectNextMatch()
	if sels, p := d.Sels(); len(sels) != 2 || sels[p].Anchor != at(0, 0) {
		t.Fatalf("wrap: %v primary %d", sels, p)
	}
	// Multi-line needles match across lines.
	d = doc("a\nb\na\nb")
	d.Select(at(0, 0), at(1, 1))
	d.SelectNextMatch()
	if got := d.SelectedTexts(); len(got) != 2 || got[1] != "a\nb" {
		t.Fatalf("multi-line ⌘D: %q", got)
	}
}

func TestAddCursorVerticalKeepsColumn(t *testing.T) {
	d := doc("abcdef\nab\nabcdef")
	d.SetCursor(at(0, 4), false)
	d.AddCursorVertical(1)
	d.AddCursorVertical(1)
	if got := cursors(d); len(got) != 3 || got[1] != at(1, 2) || got[2] != at(2, 4) {
		t.Fatalf("cursors: %v", got)
	}
	if d.AddCursorVertical(1) {
		t.Fatal("added a cursor past the last line")
	}
}

func TestMultiPasteDistributesLines(t *testing.T) {
	d := multi("a\nb\nc", at(0, 1), at(1, 1), at(2, 1))
	d.Insert("1\n2\n3\n")
	if got := d.Text().String(); got != "a1\nb2\nc3" {
		t.Fatalf("distributed paste: %q", got)
	}
	d = multi("a\nb", at(0, 1), at(1, 1))
	d.Insert("xy")
	if got := d.Text().String(); got != "axy\nbxy" {
		t.Fatalf("same paste everywhere: %q", got)
	}
}

func TestMultiCut(t *testing.T) {
	d := doc("one two three")
	d.SetCursor(at(0, 0), false)
	d.SelectNextMatch() // "one"
	d.AddCursor(at(0, 13))
	d.sels[1] = Sel{Anchor: at(0, 8), Cursor: at(0, 13), goal: -1}
	d.normalize()
	text, _, ok := d.Cut()
	if !ok || text != "one\nthree" || d.Text().String() != " two " {
		t.Fatalf("cut: %q → %q", text, d.Text().String())
	}
}

// TestRandomMultiEditsMatchModel applies random multi-cursor inserts and
// deletes and checks them against applying each change to a plain string
// independently, from the last cursor to the first.
func TestRandomMultiEditsMatchModel(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 9))
	pieces := []string{"x", "yz", "\n", "a\nb", ""}
	for round := range 300 {
		lines := make([]string, 1+rng.IntN(6))
		for i := range lines {
			lines[i] = strings.Repeat("ab", rng.IntN(5))
		}
		src := strings.Join(lines, "\n")
		d := doc(src)
		// Distinct random cursor offsets.
		seen := map[int]bool{}
		var offs []int
		for range 1 + rng.IntN(5) {
			o := rng.IntN(len(src) + 1)
			if !seen[o] {
				seen[o] = true
				offs = append(offs, o)
			}
		}
		toPos := func(o int) buffer.Pos {
			before := strings.Split(src[:o], "\n")
			return buffer.Pos{Line: len(before) - 1, Col: len(before[len(before)-1])}
		}
		d.SetCursor(toPos(offs[0]), false)
		for _, o := range offs[1:] {
			d.AddCursor(toPos(o))
		}
		sort.Ints(offs)
		want := src
		if rng.IntN(2) == 0 {
			s := pieces[rng.IntN(len(pieces))]
			d.Insert(s)
			// A paste with one line per cursor is distributed (see Insert).
			parts := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
			split := len(offs) > 1 && len(parts) == len(offs)
			for i := len(offs) - 1; i >= 0; i-- {
				ins := s
				if split {
					ins = parts[i]
				}
				want = want[:offs[i]] + ins + want[offs[i]:]
			}
		} else {
			d.Delete()
			// Delete removes the character after each cursor; adjacent
			// cursors' ranges merge, so delete each byte at most once.
			del := map[int]bool{}
			for _, o := range offs {
				if o < len(src) {
					del[o] = true
				}
			}
			var b strings.Builder
			for i := range len(src) {
				if !del[i] {
					b.WriteByte(src[i])
				}
			}
			want = b.String()
		}
		if got := d.Text().String(); got != want {
			t.Fatalf("round %d: src %q offs %v → %q, want %q", round, src, offs, got, want)
		}
		d.Undo()
		if d.Text().String() != src {
			t.Fatalf("round %d: undo did not restore %q", round, src)
		}
	}
}

// EditBetween describes an undo exactly: applying it to the old lines
// (replace [From, To] with the new text's [From, From+Lines)) gives the new.
func TestEditBetweenDescribesUndo(t *testing.T) {
	r := rand.New(rand.NewPCG(21, 0))
	core := New(buffer.FromString("a\nb\n\nc\nd"))
	d := core.View(UnshownView)
	for range 500 {
		l := r.IntN(d.Lines())
		d.SetCursor(buffer.Pos{Line: l, Col: r.IntN(len(d.Line(l)) + 1)}, r.IntN(2) == 0)
		switch r.IntN(4) {
		case 0:
			d.Insert([]string{"x", "\n", "y\nz", ""}[r.IntN(4)])
		case 1:
			d.Backspace()
		case 2:
			d.Delete()
		}
		before := d.Text()
		if !d.Undo() {
			continue
		}
		after := d.Text()
		e, ok := EditBetween(before, after)
		if !ok { // an undo step that changed no text (Insert(""))
			if before.String() != after.String() {
				t.Fatal("EditBetween missed a change")
			}
			d.Redo()
			continue
		}
		if e.Lines < 1 || e.To < e.From {
			t.Fatalf("EditBetween = %+v %v", e, ok)
		}
		a, b := before.LinesRange(nil, 0, before.Lines()), after.LinesRange(nil, 0, after.Lines())
		got := slices.Concat(a[:e.From], b[e.From:e.From+e.Lines], a[e.To+1:])
		if !slices.Equal(got, b) {
			t.Fatalf("edit %+v does not turn %q into %q", e, a, b)
		}
		d.Redo()
	}
}

// A selection that starts at a line's end (its needle opens with a line
// break) finds the next one without reading past the line (it panicked:
// slice bounds out of range).
func TestSelectNextMatchFromALinesEnd(t *testing.T) {
	d := doc("ab\ncd\nab\ncd\nx")
	d.Select(at(0, 2), at(1, 1)) // "\nc"
	if !d.SelectNextMatch() {
		t.Fatal("the next line break and c not found")
	}
	if got := strings.Join(d.SelectedTexts(), ","); got != "\nc,\nc" {
		t.Fatalf("selected %q", got)
	}
	d = doc("a\nb")
	d.Select(at(0, 1), at(1, 0)) // "\n" alone, the only one
	if d.SelectNextMatch() {
		t.Fatal("found a second line break where there is none")
	}
}

// ReplaceEach replaces at each cursor and adds the extra edits, one undo
// step, each cursor after its own text.
func TestReplaceEachIsOneStep(t *testing.T) {
	d := multi("x\nfo a\nfo b\nzz fo", buffer.Pos{Line: 1, Col: 2}, buffer.Pos{Line: 2, Col: 2}, buffer.Pos{Line: 3, Col: 5})
	d.Insert("o") // a typing run the completion does not join
	own := []Replacement{
		{From: buffer.Pos{Line: 1, Col: 0}, To: buffer.Pos{Line: 1, Col: 3}, Text: "foobar"},
		{From: buffer.Pos{Line: 2, Col: 0}, To: buffer.Pos{Line: 2, Col: 3}, Text: "foobar"},
		{From: buffer.Pos{Line: 3, Col: 6}, To: buffer.Pos{Line: 3, Col: 6}}, // left as it is
	}
	extra := []Replacement{{From: buffer.Pos{}, To: buffer.Pos{}, Text: "import\n"}}
	e := d.ReplaceEach(own, extra)
	if got := d.Text().String(); got != "import\nx\nfoobar a\nfoobar b\nzz foo" {
		t.Fatalf("text %q", got)
	}
	if e.From != 0 || e.To != 2 || e.Lines != 4 {
		t.Fatalf("edit %+v", e)
	}
	want := []buffer.Pos{{Line: 2, Col: 6}, {Line: 3, Col: 6}, {Line: 4, Col: 6}}
	if got := cursors(d); !slices.Equal(got, want) {
		t.Fatalf("cursors %v, want %v", got, want)
	}
	d.Undo()
	if got := d.Text().String(); got != "x\nfoo a\nfoo b\nzz foo" {
		t.Fatalf("one undo: %q", got)
	}
}
