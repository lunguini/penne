package app

import (
	"math/rand"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"
)

func TestFindIncrementalStepAndStatus(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt") // "line 1" … "line 60"
	s := d.State()
	d.Send(cmdKey('f'))
	if !s.find.open || !s.find.focused {
		t.Fatal("⌘F did not open a focused bar")
	}
	typeText(d, "line 2")
	// "line 2", "line 20".."line 29": 11 matches; the first is selected.
	if got := s.findStatus(); got != "1 of 11" {
		t.Fatalf("status = %q", got)
	}
	if got := s.currentFile().doc.SelectedText(); got != "line 2" || s.currentFile().doc.Cursor().Line != 1 {
		t.Fatalf("selected %q at %v", got, s.currentFile().doc.Cursor())
	}
	d.Send(key(flatte.KeyEnter))
	if s.currentFile().doc.Cursor().Line != 19 || s.findStatus() != "2 of 11" {
		t.Fatalf("enter → line %d, %q", s.currentFile().doc.Cursor().Line, s.findStatus())
	}
	d.Send(shift(flatte.KeyEnter))
	d.Send(shift(flatte.KeyEnter)) // wraps to the last
	if s.currentFile().doc.Cursor().Line != 28 || s.findStatus() != "11 of 11" {
		t.Fatalf("shift-enter wrap → line %d, %q", s.currentFile().doc.Cursor().Line, s.findStatus())
	}
	if !strings.Contains(frameText(d.Frame()), "11 of 11") {
		t.Fatalf("bar not drawn:\n%s", frameText(d.Frame()))
	}
	// Esc closes the bar and keeps the match selected; ⌘G still steps.
	d.Send(key(flatte.KeyEscape))
	if s.find.open || s.currentFile().doc.SelectedText() != "line 2" || s.currentFile().doc.Cursor().Line != 28 || s.focused() != PaneEditor {
		t.Fatalf("esc: open=%v selected=%q at %v", s.find.open, s.currentFile().doc.SelectedText(), s.currentFile().doc.Cursor())
	}
	d.Send(cmdKey('g')) // wraps to the first match
	if s.currentFile().doc.SelectedText() != "line 2" || s.currentFile().doc.Cursor().Line != 1 {
		t.Fatalf("⌘G after close → %q at %v", s.currentFile().doc.SelectedText(), s.currentFile().doc.Cursor())
	}
}

func TestFindSeedsTogglesAndErrors(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	d.Send(altKey('j')) // selects "package"
	d.Send(cmdKey('f'))
	if s.find.query.Value != "package" {
		t.Fatalf("seed = %q", s.find.query.Value)
	}
	typeText(d, "MAIN") // replaces the seeded (selected) query
	if s.find.query.Value != "MAIN" || s.findStatus() != "1 of 2" {
		t.Fatalf("case-insensitive: %q %q", s.find.query.Value, s.findStatus())
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'c', Mod: flatte.ModAlt | flatte.ModSuper})
	if !s.find.opts.Case || s.findStatus() != "No results" {
		t.Fatalf("⌥⌘C: case=%v %q", s.find.opts.Case, s.findStatus())
	}
	s.findMouse(flatte.MouseEvent{Target: idFindCase, Button: flatte.MouseLeft, Action: flatte.MousePress}, flatte.Effects[State]{})
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'r', Mod: flatte.ModAlt | flatte.ModSuper})
	d.Send(cmdKey('a'))
	typeText(d, "(")
	if s.findStatus() != "Invalid pattern" {
		t.Fatalf("bad regex status = %q", s.findStatus())
	}
	if !strings.Contains(frameText(d.Frame()), "Invalid pattern") {
		t.Fatal("error not shown")
	}
}

func TestReplaceOneAndAll(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'f', Mod: flatte.ModAlt | flatte.ModSuper})
	if !s.find.replacing {
		t.Fatal("⌥⌘F did not show replace")
	}
	typeText(d, "line 1")
	d.Send(shiftKey(flatte.KeyTab)) // back from the query wraps to All
	d.Send(shiftKey(flatte.KeyTab))
	d.Send(shiftKey(flatte.KeyTab)) // the replace field
	typeText(d, "row 1")
	d.Send(key(flatte.KeyEnter)) // replaces the selected first match, selects the next
	if s.currentFile().doc.Line(0) != "row 1" || s.currentFile().doc.SelectedText() != "line 1" || s.currentFile().doc.Cursor().Line != 9 {
		t.Fatalf("replace one: line0=%q selected=%q at %v", s.currentFile().doc.Line(0), s.currentFile().doc.SelectedText(), s.currentFile().doc.Cursor())
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModSuper}) // replace all
	for _, i := range []int{9, 10, 18} {
		if got := s.currentFile().doc.Line(i); !strings.HasPrefix(got, "row 1") {
			t.Fatalf("line %d = %q after replace all", i, got)
		}
	}
	if s.findStatus() != "No results" || !strings.Contains(frameText(d.Frame()), "Replaced 10") {
		t.Fatalf("after replace all: %q\n%s", s.findStatus(), frameText(d.Frame()))
	}
	d.Send(key(flatte.KeyEscape))
	d.Send(cmdKey('z')) // replace all is one undo step
	if got := s.currentFile().doc.Line(9); got != "line 10" {
		t.Fatalf("undo replace all: line 9 = %q", got)
	}
}

func TestFindTracksEditsAndHighlights(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	d.Send(cmdKey('f'))
	typeText(d, "line 5")
	if s.findStatus() != "1 of 11" {
		t.Fatalf("status = %q", s.findStatus())
	}
	// Edit the code with the bar open: matches follow the new text.
	s.find.focused = false
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 4}, false)
	d.Send(key(flatte.KeyDelete))
	if got := s.findStatus(); !strings.HasSuffix(got, "10 results") && !strings.HasSuffix(got, "of 10") {
		t.Fatalf("after deleting a match's first letter: %q", got)
	}
	// Visible matches are marked on their lines.
	ls := s.lineSelections(0, 60, false)
	if len(ls[49].marks) != 1 || ls[49].marks[0] != [2]int{0, 6} {
		t.Fatalf("line 50 marks = %v", ls[49].marks)
	}
	if len(ls[4].marks) != 0 {
		t.Fatalf("edited line still marked: %v", ls[4].marks)
	}
}

// Whatever the keys do to the text (typing, deletes, multi-cursor, cut,
// paste, undo, redo, replace), the bar's matches equal a fresh search.
func TestFindMatchesStayExactUnderRandomEditing(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	d.Send(cmdKey('f'))
	typeText(d, "ne 1")
	s.find.focused = false
	r := rand.New(rand.NewSource(3))
	keys := []flatte.Event{
		char('n'), char('e'), char(' '), char('1'), key(flatte.KeyEnter), key(flatte.KeyBackspace),
		key(flatte.KeyDelete), key(flatte.KeyDown), key(flatte.KeyUp), key(flatte.KeyRight),
		shift(flatte.KeyDown), cmdKey('z'), cmdKey('z', flatte.ModShift), cmdKey('x'), altKey('j'),
		flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModAlt | flatte.ModSuper},
		flatte.PasteEvent{Text: "line 1\nne 1"}, key(flatte.KeyEscape),
	}
	for i := range 1500 {
		ev := keys[r.Intn(len(keys))]
		if _, ok := ev.(flatte.KeyEvent); ok && ev.(flatte.KeyEvent).Key == flatte.KeyEscape {
			s.currentFile().doc.Collapse() // Esc would leave the editor; just drop extra cursors
			continue
		}
		if i%200 == 199 { // replace all now and then
			s.find.repl = flatui.TextField{}
			s.find.repl.InsertText("ne 1")
			s.replaceAll(flatte.Effects[State]{})
			s.find.focused = false
		}
		Handle(s, ev, flatte.Effects[State]{}) // matches are state: no frame per step
		if i%100 == 0 {
			d.Frame() // now and then, so layout-driven state (rows, wraps) stays real
		}
		srch, _ := editor.NewSearcher(s.find.query.Value, s.find.opts)
		want, _ := srch.FindAll(s.currentFile().doc.Text(), maxMatches)
		if len(want) != len(s.find.matches) {
			t.Fatalf("step %d (%T %+v): %d matches, fresh search %d", i, ev, ev, len(s.find.matches), len(want))
		}
		for j := range want {
			if want[j].From != s.find.matches[j].From || want[j].To != s.find.matches[j].To {
				t.Fatalf("step %d: match %d = %v, fresh %v", i, j, s.find.matches[j], want[j])
			}
		}
	}
}

// Long files search off the loop: typing shows "Searching…", the result
// lands with the first match selected, and actions that need matches
// (Enter) finish the search first.
func TestFindSearchesLongFilesOffTheLoop(t *testing.T) {
	t.Parallel()
	longSearch := func(d *deps) { d.asyncFindLines = 10 }
	d, _ := editing(t, "long.txt", longSearch)
	s := d.State()
	d.Send(cmdKey('f'))
	typeText(d, "line 4")
	if s.findStatus() != "Searching…" || len(s.find.matches) != 0 {
		t.Fatalf("before settle: %q, %d matches", s.findStatus(), len(s.find.matches))
	}
	if !strings.Contains(frameText(d.Frame()), "Searching…") {
		t.Fatal("status not drawn")
	}
	d.Send(key(flatte.KeyRight)) // unrelated keys do not restart or lose it
	d.Settle()
	if got := s.findStatus(); got != "1 of 11" || s.currentFile().doc.SelectedText() != "line 4" || s.currentFile().doc.Cursor().Line != 3 {
		t.Fatalf("after settle: %q selected %q at %v", got, s.currentFile().doc.SelectedText(), s.currentFile().doc.Cursor())
	}
	// A superseded search never lands over a newer one.
	typeText(d, "5")
	d.Send(key(flatte.KeyBackspace))
	typeText(d, "2")
	d.Settle()
	if s.find.query.Value != "line 42" || s.findStatus() != "1 of 1" || s.currentFile().doc.Cursor().Line != 41 {
		t.Fatalf("latest wins: %q %q at %v", s.find.query.Value, s.findStatus(), s.currentFile().doc.Cursor())
	}
	// Enter before the search lands searches now and steps on from the
	// cursor (still on "line 42"): to "line 43".
	d.Send(key(flatte.KeyBackspace))
	d.Send(key(flatte.KeyEnter))
	if s.find.searching || s.findStatus() != "5 of 11" || s.currentFile().doc.Cursor().Line != 42 {
		t.Fatalf("enter mid-search: %q at %v searching=%v", s.findStatus(), s.currentFile().doc.Cursor(), s.find.searching)
	}
	d.Settle() // the stale result is dropped
	if s.findStatus() != "5 of 11" {
		t.Fatalf("stale result applied: %q", s.findStatus())
	}
	// Edits to the code with the bar open stay incremental (no search).
	s.find.focused = false
	typeText(d, "x")
	if s.find.searching {
		t.Fatal("an edit started a full search")
	}
}

func shiftKey(k flatte.Key) flatte.KeyEvent { return flatte.KeyEvent{Key: k, Mod: flatte.ModShift} }

// Tab walks the find bar's controls and never reaches the code: a Tab with
// a match selected must not type over it.
func TestFindTabWalksTheBar(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	d.Send(cmdKey('f'))
	typeText(d, "line 1")
	before := s.currentFile().doc.Line(0)
	want := []string{idFindCase, idFindRegex, idFindWord, idFindPrev, idFindNext, idFindClose, idFindQuery}
	for _, id := range want {
		d.Send(key(flatte.KeyTab))
		if got := s.find.focusedControl(); got != id {
			t.Fatalf("Tab went to %q, want %q", got, id)
		}
	}
	if s.currentFile().doc.Line(0) != before || s.currentFile().doc.SelectedText() != "line 1" {
		t.Fatalf("Tab edited the code: line0=%q selected=%q", s.currentFile().doc.Line(0), s.currentFile().doc.SelectedText())
	}
	d.Send(shiftKey(flatte.KeyTab))
	if got := s.find.focusedControl(); got != idFindClose {
		t.Fatalf("Shift+Tab from the query went to %q", got)
	}

	// Space or Enter presses the focused button; typing on one goes nowhere.
	d.Send(key(flatte.KeyTab)) // query
	d.Send(key(flatte.KeyTab)) // Aa
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: ' '})
	if !s.find.opts.Case {
		t.Fatal("Space on Aa did not toggle case")
	}
	typeText(d, "xyz")
	if s.find.query.Value != "line 1" || s.currentFile().doc.Line(0) != before {
		t.Fatalf("typing on a button: query=%q line0=%q", s.find.query.Value, s.currentFile().doc.Line(0))
	}
	d.Send(key(flatte.KeyRight)) // .*
	d.Send(key(flatte.KeyRight)) // W
	d.Send(key(flatte.KeyRight)) // ↑
	d.Send(key(flatte.KeyRight)) // ↓
	cur := s.find.current
	d.Send(key(flatte.KeyEnter))
	if s.find.current == cur {
		t.Fatal("Enter on ↓ did not step to the next match")
	}
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "line 1") {
		t.Fatalf("frame lost the query:\n%s", frame)
	}

	// Hiding the replace row while focus is in it puts focus back on the query.
	s.find.replacing, s.find.at = true, idReplaceAll
	s.find.replacing = false
	if got := s.find.focusedControl(); got != idFindQuery {
		t.Fatalf("hidden control kept focus: %q", got)
	}
}

// TestFindBarWaitsOutPages: the bar open on a file is not drawn or keyed
// on a page (Settings has no text; drawing it there crashed), and is back
// on the file.
func TestFindBarWaitsOutPages(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	d.Send(cmdKey('f'))
	typeText(d, "line")
	d.Send(cmdKey(','))
	d.Send(key(flatte.KeyEnter))
	d.Send(cmdKey('g'))
	d.Send(key(flatte.KeyEscape))
	d.Settle()
	if strings.Contains(frameText(d.Frame()), "Replace") || d.State().findShown() {
		t.Fatalf("the find bar shows on Settings:\n%s", frameText(d.Frame()))
	}
	d.Send(cmdKey('w')) // back to the file
	d.Settle()
	if s := d.State(); s.currentFile().path != "long.txt" || !s.findShown() {
		t.Fatalf("back on %q, find shown %v", s.currentFile().path, s.findShown())
	}
}

// Off its matches the bar counts them, in the singular for one; the count
// is as wide as it needs, so the field keeps the bar's room.
func TestFindCountsOneResult(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "cmd/demo/main.go")
	s := d.State()
	d.Send(cmdKey('f'))
	typeText(d, "func")
	if got := s.findStatus(); got != "1 of 1" {
		t.Fatalf("status = %q", got)
	}
	s.currentFile().doc.SetCursor(buffer.Pos{}, false) // off the match, the bar still open
	if got := s.findStatus(); got != "1 result" {
		t.Fatalf("off the match: %q", got)
	}
}
