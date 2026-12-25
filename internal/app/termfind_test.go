package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/term"
)

// findTerminal is a focused terminal with 40 lines of output, "needle" on
// lines 5, 20 and 35 (the first two in the scrollback).
func findTerminal(t *testing.T) (*flatest.Driver[State], *terminal, *term.Queue) {
	t.Helper()
	d, _ := editing(t, "README.md")
	tm, q := withTerminal(t, d)
	var out strings.Builder
	for i := range 40 {
		if i%15 == 5 {
			fmt.Fprintf(&out, "line %d needle\r\n", i)
		} else {
			fmt.Fprintf(&out, "line %d\r\n", i)
		}
	}
	tm.feed([]byte(out.String()))
	d.State().focus.Select(int(PaneTerminal))
	d.Settle()
	return d, tm, q
}

// sent is what the program was sent since the queue was last read: a
// marker pushed now comes back alone when nothing was.
func sent(q *term.Queue) string {
	q.Push([]byte{0})
	b, _ := q.Pop()
	return strings.TrimSuffix(string(b), "\x00")
}

func optKey(r rune) flatte.KeyEvent {
	return flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: r, Mod: flatte.ModSuper | flatte.ModAlt}
}

func TestTerminalFindSearchesTheScrollbackFromTheNewest(t *testing.T) {
	t.Parallel()
	d, tm, q := findTerminal(t)
	d.Send(cmdKey('f'))
	f := &tm.find
	if !f.open || !f.focused {
		t.Fatal("⌘F in the terminal did not open its find bar")
	}
	typeText(d, "needle")
	d.Settle()
	if got := sent(q); got != "" {
		t.Fatalf("typing in the bar reached the program: %q", got)
	}
	if len(f.matches) != 3 || f.current != 2 {
		t.Fatalf("matches %v, current %d: want 3, the newest", f.matches, f.current)
	}
	if frame := frameText(d.Frame()); !strings.Contains(frame, "3 of 3") {
		t.Fatalf("count not shown:\n%s", frame)
	}
	// ⇧↩ goes to older matches, into the scrollback, which scrolls there.
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModShift})
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModShift})
	if f.current != 0 || tm.back == 0 {
		t.Fatalf("current %d back %d after two ⇧↩", f.current, tm.back)
	}
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "1 of 3") || !strings.Contains(frame, "line 5 needle") {
		t.Fatalf("the first match is not shown:\n%s", frame)
	}
	// ↩ goes on to newer ones, wrapping from the newest to the oldest.
	for range 3 {
		d.Send(key(flatte.KeyEnter))
	}
	if f.current != 0 {
		t.Fatalf("↩ did not wrap: current %d", f.current)
	}
	d.Send(cmdKey('g')) // Find Next
	if f.current != 1 {
		t.Fatalf("⌘G: current %d", f.current)
	}
	if got := sent(q); got != "" {
		t.Fatalf("the bar's keys reached the program: %q", got)
	}
	// Esc closes the bar and returns to the live output; keys go to the
	// program again.
	d.Send(key(flatte.KeyEscape))
	if f.open || tm.back != 0 {
		t.Fatalf("after Esc: open %v back %d", f.open, tm.back)
	}
	if frame := frameText(d.Frame()); strings.Contains(frame, "of 3") {
		t.Fatalf("the bar is still drawn:\n%s", frame)
	}
	d.Send(char('x'))
	if got := sent(q); got != "x" {
		t.Fatalf("after the bar closed the program got %q", got)
	}
}

func TestTerminalFindPaintsMatchesInView(t *testing.T) {
	t.Parallel()
	d, tm, _ := findTerminal(t)
	d.Send(cmdKey('f'))
	typeText(d, "line 3")
	d.Settle()
	p := d.State().termPalette()
	paints := termFindPaints(tm, &p)
	// "line 3" and "line 30" to "line 39": those in view.
	top := tm.screen.At(tm.back, 0, 0).Line
	want := 0
	for _, m := range tm.find.matches {
		if m.From.Line >= top && m.From.Line < top+tm.rows() {
			want++
		}
	}
	if want < 2 || len(paints) != want {
		t.Fatalf("%d matches painted, want the %d in view", len(paints), want)
	}
	current := 0
	for _, pt := range paints {
		if pt.Bg == p.TextSelection {
			current++
		}
	}
	if current != 1 {
		t.Fatalf("%d matches painted as the current one, want 1", current)
	}
}

func TestTerminalFindOptionsAndInvalidPattern(t *testing.T) {
	t.Parallel()
	d, tm, _ := findTerminal(t)
	f := &tm.find
	d.Send(cmdKey('f'))
	typeText(d, "NEEDLE")
	d.Settle()
	if len(f.matches) != 3 {
		t.Fatalf("case-insensitive by default: %d matches", len(f.matches))
	}
	d.Send(optKey('c'))
	d.Settle()
	if !f.opts.Case || len(f.matches) != 0 {
		t.Fatalf("match case: %v, %d matches", f.opts.Case, len(f.matches))
	}
	if frame := frameText(d.Frame()); !strings.Contains(frame, "No results") {
		t.Fatalf("no 'No results':\n%s", frame)
	}
	d.Send(optKey('c'))
	d.Send(optKey('r'))
	d.Send(cmdKey('a'))
	typeText(d, "line [0-9]+ n(")
	d.Settle()
	if f.err == nil {
		t.Fatal("an invalid pattern is no error")
	}
	if frame := frameText(d.Frame()); !strings.Contains(frame, "Invalid pattern") {
		t.Fatalf("no 'Invalid pattern':\n%s", frame)
	}
	d.Send(key(flatte.KeyBackspace))
	typeText(d, "e+dle")
	d.Settle()
	if f.err != nil || len(f.matches) != 3 {
		t.Fatalf("regex: err %v, %d matches", f.err, len(f.matches))
	}
}

// New output is searched again (termFindOutput, at most every
// termFindRefresh): the count grows and the shown match stays.
func TestTerminalFindFollowsOutput(t *testing.T) {
	t.Parallel()
	d, tm, _ := findTerminal(t)
	d.Send(cmdKey('f'))
	typeText(d, "needle")
	d.Send(flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModShift}) // the second, pressed before the search lands
	d.Settle()
	s := d.State()
	tm.feed([]byte("another needle\r\n"))
	fx, bodies := queuedEffects(t, s)
	s.termSearch(tm, false, fx)
	runQueued(bodies)
	if len(tm.find.matches) != 4 || tm.find.current != 1 {
		t.Fatalf("after output: %d matches, current %d (the shown one stays)", len(tm.find.matches), tm.find.current)
	}
}

// Closing a terminal ends its bar's search under way and its wait to
// search again after output.
func TestTerminalFindStopsWhenTheTerminalCloses(t *testing.T) {
	t.Parallel()
	d, tm, _ := findTerminal(t)
	d.Send(cmdKey('f'))
	typeText(d, "needle")
	d.Settle()
	s := d.State()
	tm.feed([]byte("another needle\r\n"))
	fx, bodies := queuedEffects(t, s)
	s.termSearch(tm, false, fx)
	s.termFindOutput(tm, fx)
	if !tm.find.searching || !tm.find.refresh.waiting() {
		t.Fatal("no search under way")
	}
	s.closeTerminal(slices.Index(s.terms.list, tm), true)
	if tm.find.searching || tm.find.refresh.waiting() {
		t.Fatalf("after closing: searching %v, waiting %v", tm.find.searching, tm.find.refresh.waiting())
	}
	runQueued(bodies)
}

func TestTerminalFindBarClicks(t *testing.T) {
	t.Parallel()
	d, tm, _ := findTerminal(t)
	d.Send(cmdKey('f'))
	typeText(d, "needle")
	d.Settle()
	press := func(label string) { clickText(t, d, label, treeCols, 0, flatte.MouseLeft, 1) }
	press("↑")
	if tm.find.current != 1 {
		t.Fatalf("↑ button: current %d", tm.find.current)
	}
	press(" W ")
	if !tm.find.opts.Word {
		t.Fatal("W button did not turn whole words on")
	}
	// The bar's ✕, on the row of its ↑ (the tabs have ✕s too).
	_, y := textPos(t, d, "↑", 0, treeCols, 0)
	row := []rune(strings.Split(frameText(d.Frame()), "\n")[y])
	for x := len(row) - 1; x >= 0; x-- {
		if row[x] == '✕' {
			clickXY(d, x, y)
			break
		}
	}
	if tm.find.open || tm.back != 0 {
		t.Fatal("✕ did not close the bar")
	}
}

// Clicking the bar's field takes the keys from the program; clicking the
// screen gives them back… no: while the bar is open the program never
// gets keys, wherever the click.
func TestTerminalFindKeepsKeysAfterAClickOnTheScreen(t *testing.T) {
	t.Parallel()
	d, tm, q := findTerminal(t)
	d.Send(cmdKey('f'))
	r, ok := d.State().termRect(idTermBody)
	if !ok {
		t.Fatal("no terminal body")
	}
	clickXY(d, r.X+3, r.Y+1)
	typeText(d, "ab")
	d.Settle()
	if got := sent(q); got != "" || tm.find.query.Value != "ab" {
		t.Fatalf("program got %q, query %q", got, tm.find.query.Value)
	}
}

// A reflow moves the matches with the text (a window's edge dragged),
// still drawn; past maxFollowedMatches they are searched again.
func TestTerminalFindMatchesFollowAReflow(t *testing.T) {
	t.Parallel()
	d, tm, _ := findTerminal(t)
	d.Send(cmdKey('f'))
	typeText(d, "needle")
	d.Settle()
	tm.resizeScreen(9, 12) // "line 5 needle" wraps after "line 5 ne"
	f := &tm.find
	if f.shown != f.reflows || len(f.matches) != 3 {
		t.Fatalf("matches %v not followed (shown %d, reflows %d)", f.matches, f.shown, f.reflows)
	}
	for _, m := range f.matches {
		if got := tm.screen.SpanText(m); got != "needle" {
			t.Fatalf("match %v after the reflow reads %q", m, got)
		}
	}
	f.matches = append(f.matches, make([]term.Span, maxFollowedMatches)...)
	tm.resizeScreen(30, 12)
	if f.shown == f.reflows {
		t.Fatal("many matches were not searched again")
	}
	fx, bodies := queuedEffects(t, d.State())
	d.State().refindResized(fx) // as the next layout does
	runQueued(bodies)
	if f.shown != f.reflows || len(f.matches) != 3 {
		t.Fatalf("after searching again: %d matches", len(f.matches))
	}
}

// A wheel anywhere on a terminal's pane, its find bar and the line under it
// too, leaves the file beside it where it is.
func TestWheelOverATerminalsFindBar(t *testing.T) {
	t.Parallel()
	d, _, _ := findTerminal(t)
	inWindow(d)
	d.Send(flatte.MenuEvent{ID: mFind})
	d.Settle()
	s := d.State()
	if s.panes[s.pane].terminal() == nil {
		t.Fatal("the terminal does not have the keyboard")
	}
	f, r := s.currentFile(), laidOut(t, d, s.paneView(s.pane).id(idEditorPane))
	for y := r.Y; y < r.Y+r.H; y++ {
		d.Send(flatte.MouseEvent{X: r.X + r.W/2, Y: y, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
	}
	// The line under the bar is thinner than the driver's cells, and the
	// pane's own: a wheel there comes to this.
	s.scrollBy(3)
	d.Frame()
	if f.scroll != 0 {
		t.Fatalf("the file beside scrolled to %d", f.scroll)
	}
}
