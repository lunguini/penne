package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/term"
)

// withTerminal opens the panel on a process-less terminal whose input
// bytes go to the returned queue.
func withTerminal(t *testing.T, d *flatest.Driver[State]) (*terminal, *term.Queue) {
	t.Helper()
	s := d.State()
	q := term.NewQueue()
	tm := &terminal{screen: term.NewScreen(80, 10, q)}
	t.Cleanup(tm.screen.Close)
	s.terms.list = append(s.terms.list, tm)
	s.terms.open = true
	s.focus.Select(int(PaneTerminal))
	d.Settle()
	return tm, q
}

func termWheel(s *State, b flatte.MouseButton, mod flatte.Mod) flatte.MouseEvent {
	r := s.rects[idTermBody]
	return flatte.MouseEvent{X: r.X + 3, Y: r.Y + 1, Button: b, Action: flatte.MousePress, Mod: mod}
}

func TestTerminalWheelScrollsBack(t *testing.T) {
	d, _ := editing(t, "long.txt")
	s := d.State()
	tm, _ := withTerminal(t, d)
	for i := 1; i <= 100; i++ {
		tm.feed([]byte(fmt.Sprintf("out %d\r\n", i)))
	}
	if tm.screen.Scrollback() == 0 {
		t.Fatal("no scrollback")
	}
	d.Send(termWheel(s, flatte.MouseWheelUp, 0))
	if tm.back != wheelLines {
		t.Fatalf("wheel up: back %d, want %d", tm.back, wheelLines)
	}
	shown := frameText(d.Frame())
	// New output while scrolled back keeps the same lines in view.
	tm.feed([]byte("out 101\r\nout 102\r\n"))
	if got := frameText(d.Frame()); got != shown {
		t.Fatalf("output moved a scrolled-back view:\n%s\nwas\n%s", got, shown)
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyPageUp, Mod: flatte.ModShift})
	if tm.back <= wheelLines+2 {
		t.Fatalf("Shift+PageUp: back %d", tm.back)
	}
	d.Send(termWheel(s, flatte.MouseWheelDown, 0))
	before := tm.back
	d.Send(key(flatte.KeyDown)) // typing returns to the output
	if before == 0 || tm.back != 0 {
		t.Fatalf("typing: back %d (was %d)", tm.back, before)
	}
	d.Send(cmdKey('k'))
	if tm.screen.Scrollback() != 0 {
		t.Fatal("⌘K kept the scrollback")
	}
}

func TestTerminalViewStaysOnItsLinesAtScrollbackLimit(t *testing.T) {
	tm := &terminal{screen: term.NewScreen(20, 3, term.NewQueue())}
	defer tm.screen.Close()
	tm.screen.SetScrollback(10)
	for i := 1; i <= 30; i++ {
		tm.feed([]byte(fmt.Sprintf("line %d\r\n", i)))
	}
	tm.scrollBack(5)
	shown := tm.screen.TextBack(tm.back)
	tm.anchor = tm.screen.At(tm.back, 0, 0)
	tm.sel = term.SpanOf(tm.anchor, tm.screen.At(tm.back, 7, 0))
	want := tm.screen.SpanText(tm.sel)
	tm.feed([]byte("line 31\r\nline 32\r\nline 33\r\nline 34\r\n"))
	if got := tm.screen.TextBack(tm.back); got != shown {
		t.Errorf("view = %q, want %q", got, shown)
	}
	if got := tm.screen.SpanText(tm.sel); got != want {
		t.Errorf("selection = %q, want %q", got, want)
	}
	if tm.screen.At(tm.back, 0, 0) != tm.anchor {
		t.Error("scrollback moved the drag anchor")
	}
	tm.feed([]byte("line 35\r\nline 36\r\n"))
	if got := tm.screen.TextBack(tm.back); got != "line 25\nline 26\nline 27" {
		t.Errorf("view after its first line was lost = %q", got)
	}
	if !tm.sel.Empty() {
		t.Errorf("selection survived eviction: %q", tm.screen.SpanText(tm.sel))
	}
}

func TestTerminalHistoryResetClearsSelection(t *testing.T) {
	for _, reset := range []string{"\x1b[3J", "\x1b[?1049h\x1b[?1049l"} {
		tm := &terminal{screen: term.NewScreen(20, 3, term.NewQueue())}
		t.Cleanup(tm.screen.Close)
		tm.feed([]byte("first\r\nsecond\r\nthird\r\n"))
		tm.scrollBack(1)
		tm.anchor = tm.screen.At(tm.back, 0, 0)
		tm.sel = term.SpanOf(tm.anchor, tm.screen.At(tm.back, 5, 0))
		tm.feed([]byte(reset + "new\r\nmore\r\noutput\r\n"))
		if tm.back != 0 || !tm.sel.Empty() {
			t.Errorf("%q: back = %d, selection = %q, anchor = %v", reset, tm.back, tm.screen.SpanText(tm.sel), tm.anchor)
		}
	}
}

// A program that asked for the mouse gets the wheel and clicks; Shift
// keeps them for scrolling back.
func TestTerminalMouseGoesToTheProgram(t *testing.T) {
	d, _ := editing(t, "long.txt")
	s := d.State()
	tm, q := withTerminal(t, d)
	for i := 1; i <= 50; i++ {
		tm.feed([]byte(fmt.Sprintf("out %d\r\n", i)))
	}
	tm.feed([]byte("\x1b[?1000h\x1b[?1006h"))
	d.Send(termWheel(s, flatte.MouseWheelUp, 0))
	if tm.back != 0 {
		t.Fatal("the wheel scrolled back instead of going to the program")
	}
	r := s.rects[idTermBody]
	d.Send(flatte.MouseEvent{X: r.X + 3, Y: r.Y + 1, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Send(flatte.MouseEvent{X: r.X + 3, Y: r.Y + 1, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	got := readQueue(q, "m")
	for _, want := range []string{"\x1b[<64;3;2M", "\x1b[<0;3;2M", "\x1b[<0;3;2m"} {
		if !strings.Contains(got, want) {
			t.Fatalf("program got %q, missing %q", got, want)
		}
	}
	d.Send(termWheel(s, flatte.MouseWheelUp, flatte.ModShift))
	if tm.back == 0 {
		t.Fatal("Shift+wheel did not scroll back")
	}
}

// A full-screen program without mouse support gets arrow keys for the
// wheel.
func TestTerminalWheelInAFullScreenProgramSendsArrows(t *testing.T) {
	d, _ := editing(t, "long.txt")
	s := d.State()
	tm, q := withTerminal(t, d)
	tm.feed([]byte("\x1b[?1049h"))
	d.Send(termWheel(s, flatte.MouseWheelDown, 0))
	if got := readQueue(q, "\x1b[B\x1b[B\x1b[B"); !strings.Contains(got, "\x1b[B\x1b[B\x1b[B") {
		t.Fatalf("program got %q, want three ↓", got)
	}
}

// readQueue collects what the terminal sent until it contains want (or a
// second passes).
func readQueue(q *term.Queue, want string) string {
	done := make(chan string, 1)
	go func() {
		var b strings.Builder
		for !strings.Contains(b.String(), want) {
			p, ok := q.Pop()
			if !ok {
				break
			}
			b.Write(p)
		}
		done <- b.String()
	}()
	select {
	case s := <-done:
		return s
	case <-time.After(time.Second):
		q.Close()
		return <-done
	}
}

// A drag in the terminal selects text (into the scrollback when it runs
// off the top), a click clears it, and typing clears it too.
func TestTerminalDragSelects(t *testing.T) {
	d, _ := editing(t, "long.txt")
	s := d.State()
	tm, _ := withTerminal(t, d)
	for i := 1; i <= 30; i++ {
		tm.feed([]byte(fmt.Sprintf("row %02d\r\n", i)))
	}
	d.Settle()
	r := s.rects[idTermBody]
	at := func(x, y int, a flatte.MouseAction) {
		d.Send(flatte.MouseEvent{X: r.X + 1 + x, Y: r.Y + y, Button: flatte.MouseLeft, Action: a})
	}
	rowAt := func(y int) string { return strings.Split(tm.screen.TextBack(tm.back), "\n")[y] }
	first, second := rowAt(0), rowAt(1)
	at(0, 0, flatte.MousePress)
	at(6, 1, flatte.MouseMotion)
	at(6, 1, flatte.MouseRelease)
	if got, want := tm.screen.SpanText(tm.sel), first+"\n"+second; got != want {
		t.Fatalf("selected %q, want %q", got, want)
	}
	if !strings.Contains(tm.screen.RenderBack(tm.back, tm.sel, darkPalette().TextSelection), "48;") {
		t.Fatal("selection not highlighted")
	}
	// Dragging above the screen scrolls back and extends into the history.
	at(0, 0, flatte.MousePress)
	at(0, -1, flatte.MouseMotion)
	at(0, -1, flatte.MouseMotion)
	at(0, -1, flatte.MouseRelease)
	if tm.back != 2 || !strings.HasPrefix(tm.screen.SpanText(tm.sel), "row") {
		t.Fatalf("drag above: back %d, selected %q", tm.back, tm.screen.SpanText(tm.sel))
	}
	at(3, 2, flatte.MousePress) // a click alone
	at(3, 2, flatte.MouseRelease)
	if !tm.sel.Empty() {
		t.Fatalf("a click left a selection: %q", tm.screen.SpanText(tm.sel))
	}
	at(0, 0, flatte.MousePress)
	at(3, 0, flatte.MouseMotion)
	at(3, 0, flatte.MouseRelease)
	d.Send(cmdKey('c')) // copies; the selection stays
	if tm.sel.Empty() {
		t.Fatal("⌘C cleared the selection")
	}
	typeText(d, "x")
	if !tm.sel.Empty() || tm.back != 0 {
		t.Fatal("typing kept the selection or the scrolled view")
	}
}

// The terminal's scroll bar drags through the history.
func TestTerminalScrollBarDrags(t *testing.T) {
	d, _ := editing(t, "long.txt")
	s := d.State()
	tm, _ := withTerminal(t, d)
	for i := 1; i <= 200; i++ {
		tm.feed([]byte(fmt.Sprintf("row %d\r\n", i)))
	}
	d.Settle()
	r := s.rects[idTermBar]
	if r.H <= 0 {
		t.Fatal("no terminal scroll bar")
	}
	d.Send(flatte.MouseEvent{X: r.X, Y: r.Y, Button: flatte.MouseLeft, Action: flatte.MousePress, Target: idTermBar})
	if tm.back != tm.screen.Scrollback() {
		t.Fatalf("press at the top: back %d of %d", tm.back, tm.screen.Scrollback())
	}
	d.Send(flatte.MouseEvent{X: r.X, Y: r.Y + r.H + 2, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	if tm.back != 0 {
		t.Fatalf("drag past the bottom: back %d", tm.back)
	}
	d.Send(flatte.MouseEvent{X: r.X, Y: r.Y + r.H/2, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	d.Send(flatte.MouseEvent{Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	if mid := tm.back; mid <= 0 || mid >= tm.screen.Scrollback() {
		t.Fatalf("middle: back %d", mid)
	}
}
