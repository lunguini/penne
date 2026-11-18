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
