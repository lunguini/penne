package term

import (
	"fmt"
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
)

// drain collects what the screen sent to the program within d.
func drain(t *testing.T, q *Queue, want string) string {
	t.Helper()
	got := make(chan string, 1)
	go func() {
		var b strings.Builder
		for !strings.Contains(b.String(), want) {
			p, ok := q.Pop()
			if !ok {
				break
			}
			b.Write(p)
		}
		got <- b.String()
	}()
	select {
	case s := <-got:
		return s
	case <-time.After(2 * time.Second):
		q.Close()
		return <-got
	}
}

func TestScreenDrawsOutput(t *testing.T) {
	s := NewScreen(20, 4, NewQueue())
	defer s.Close()
	s.Feed([]byte("hello\r\n\x1b[1;31mred\x1b[0m\x1b]0;my title\x07"))
	if got := s.Text(); !strings.HasPrefix(got, "hello\nred") {
		t.Fatalf("text = %q", got)
	}
	if s.Title() != "my title" {
		t.Fatalf("title = %q", s.Title())
	}
	if x, y, ok := s.Cursor(); x != 3 || y != 1 || !ok {
		t.Fatalf("cursor = %d,%d %v", x, y, ok)
	}
	if !strings.Contains(s.Render(), "\x1b[") {
		t.Fatal("render carries no styles")
	}
	s.Feed([]byte("\x1b[?25l\x1b[?1049h"))
	if _, _, ok := s.Cursor(); ok || !s.AltScreen() {
		t.Fatalf("hidden cursor / alt screen not tracked: ok=%v alt=%v", ok, s.AltScreen())
	}
	s.Feed([]byte("\x1b[?1000h"))
	if !s.MouseMode() {
		t.Fatal("mouse mode not tracked")
	}
	s.Feed([]byte("\x1b[?1000l"))
	if s.MouseMode() {
		t.Fatal("mouse mode not cleared")
	}
}

func TestScreenEncodesKeys(t *testing.T) {
	for _, c := range []struct {
		k    flatte.KeyEvent
		want string
	}{
		{flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'a'}, "a"},
		{flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'é'}, "é"},
		{flatte.KeyEvent{Key: flatte.KeyEnter}, "\r"},
		{flatte.KeyEvent{Key: flatte.KeyBackspace}, "\x7f"},
		{flatte.KeyEvent{Key: flatte.KeyUp}, "\x1b[A"},
		{flatte.KeyEvent{Key: flatte.KeyCtrlC}, "\x03"},
		{flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'd', Mod: flatte.ModCtrl}, "\x04"},
		{flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'b', Mod: flatte.ModAlt}, "\x1bb"},
		{flatte.KeyEvent{Key: flatte.KeyTab}, "\t"},
		// Shift+Enter is a newline in claude and other line editors: sent
		// as Alt+Enter, as terminals without the kitty protocol do.
		{flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModShift}, "\x1b\r"},
		{flatte.KeyEvent{Key: flatte.KeyEnter, Mod: flatte.ModAlt}, "\x1b\r"},
		{flatte.KeyEvent{Key: flatte.KeyTab, Mod: flatte.ModShift}, "\x1b[Z"},
	} {
		q := NewQueue()
		s := NewScreen(10, 2, q)
		if !s.Key(c.k) {
			t.Fatalf("%+v: no encoding", c.k)
		}
		if got := drain(t, q, c.want); got != c.want {
			t.Errorf("%+v → %q, want %q", c.k, got, c.want)
		}
		s.Close()
	}
	// Application cursor mode changes the arrows.
	q := NewQueue()
	s := NewScreen(10, 2, q)
	defer s.Close()
	s.Feed([]byte("\x1b[?1h"))
	s.Key(flatte.KeyEvent{Key: flatte.KeyUp})
	if got := drain(t, q, "A"); got != "\x1bOA" {
		t.Fatalf("app cursor up = %q", got)
	}
}

// A screen's keys go to the queue it was made with, or to a later one: a
// terminal that reattached its program sends keys to the new process.
func TestScreenSetOutput(t *testing.T) {
	q := NewQueue()
	s := NewScreen(10, 2, q)
	defer s.Close()
	s.Key(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'a'})
	if got := drain(t, q, "a"); got != "a" {
		t.Fatalf("the first queue got %q", got)
	}
	next := NewQueue()
	s.SetOutput(next)
	s.Key(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'b'})
	if got := drain(t, next, "b"); got != "b" {
		t.Fatalf("the new queue got %q", got)
	}
	q.Close()
	if p, _ := q.Pop(); len(p) != 0 {
		t.Fatalf("the old queue still got %q", p)
	}
}

// The emulator answers queries (cursor position report) through the same
// queue; feeding must not block even though nobody reads the queue yet.
func TestScreenRepliesWithoutBlocking(t *testing.T) {
	q := NewQueue()
	s := NewScreen(10, 5, q)
	defer s.Close()
	done := make(chan struct{})
	go func() {
		for range 100 {
			s.Feed([]byte("ab\x1b[6n"))
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("feeding blocked on unread replies")
	}
	if got := drain(t, q, "R"); !strings.HasPrefix(got, "\x1b[1;3R") {
		t.Fatalf("cursor report = %q", got)
	}
}

func TestScreenBracketsPastes(t *testing.T) {
	q := NewQueue()
	s := NewScreen(10, 2, q)
	defer s.Close()
	s.Paste("x")
	if got := drain(t, q, "x"); got != "x" {
		t.Fatalf("plain paste = %q", got)
	}
	s.Feed([]byte("\x1b[?2004h"))
	s.Paste("y\nz")
	if got := drain(t, q, "201~"); got != "\x1b[200~y\nz\x1b[201~" {
		t.Fatalf("bracketed paste = %q", got)
	}
}

func TestQueueNeverBlocksPush(t *testing.T) {
	q := NewQueue()
	for range 10_000 {
		q.Push([]byte("0123456789"))
	}
	p, ok := q.Pop()
	if !ok || len(p) != 100_000 {
		t.Fatalf("pop = %d bytes %v", len(p), ok)
	}
	q.Close()
	if _, ok := q.Pop(); ok {
		t.Fatal("pop after close returned data")
	}
}

// Lines scrolled off the top stay readable: RenderBack shows them, and the
// alternate screen has none.
func TestScreenScrollback(t *testing.T) {
	q := NewQueue()
	s := NewScreen(20, 3, q)
	defer s.Close()
	for i := 1; i <= 10; i++ {
		s.Feed([]byte(fmt.Sprintf("line %d\r\n", i)))
	}
	// Rows: line 9, line 10, the empty prompt line; 8 lines scrolled off.
	if got := s.Scrollback(); got != 8 {
		t.Fatalf("Scrollback = %d, want 8", got)
	}
	if got := s.TextBack(0); got != "line 9\nline 10\n" {
		t.Fatalf("live = %q", got)
	}
	if got := s.TextBack(2); got != "line 7\nline 8\nline 9" {
		t.Fatalf("back 2 = %q", got)
	}
	if got := s.TextBack(100); got != "line 1\nline 2\nline 3" {
		t.Fatalf("back past the top = %q", got)
	}
	if styled := s.RenderBack(2, Span{}, nil); !strings.Contains(styled, "line 7") || strings.Count(styled, "\n") != 2 {
		t.Fatalf("RenderBack = %q", styled)
	}
	s.Feed([]byte("\x1b[?1049h")) // a full-screen program
	if s.Scrollback() != 0 {
		t.Fatal("the alternate screen shows the main screen's scrollback")
	}
	s.Feed([]byte("\x1b[?1049l"))
	s.ClearScrollback()
	if s.Scrollback() != 0 {
		t.Fatal("ClearScrollback left lines")
	}
}

// A program that asked for the mouse gets presses, releases and the
// wheel, SGR-encoded when it asked for that.
func TestScreenSendsMouseWhenAsked(t *testing.T) {
	q := NewQueue()
	s := NewScreen(20, 5, q)
	defer s.Close()
	if s.MouseMode() {
		t.Fatal("mouse mode before the program asked")
	}
	s.Feed([]byte("\x1b[?1000h\x1b[?1006h"))
	if !s.MouseMode() {
		t.Fatal("mouse mode not seen")
	}
	s.Mouse(3, 1, flatte.MouseLeft, flatte.MousePress, 0)
	if got := drain(t, q, "\x1b[<0;4;2M"); !strings.Contains(got, "\x1b[<0;4;2M") {
		t.Fatalf("sent %q, want %q", got, "\x1b[<0;4;2M")
	}
	s.Mouse(3, 1, flatte.MouseLeft, flatte.MouseRelease, 0)
	if got := drain(t, q, "\x1b[<0;4;2m"); !strings.Contains(got, "\x1b[<0;4;2m") {
		t.Fatalf("sent %q, want %q", got, "\x1b[<0;4;2m")
	}
	s.Mouse(0, 0, flatte.MouseWheelUp, flatte.MousePress, 0)
	if got := drain(t, q, "\x1b[<64;1;1M"); !strings.Contains(got, "\x1b[<64;1;1M") {
		t.Fatalf("sent %q, want %q", got, "\x1b[<64;1;1M")
	}
}

// A selection is in history positions: its text reads across lines and
// into the scrollback, and output scrolling past keeps it on its text.
func TestScreenSelection(t *testing.T) {
	q := NewQueue()
	s := NewScreen(20, 3, q)
	defer s.Close()
	for i := 1; i <= 5; i++ {
		s.Feed([]byte(fmt.Sprintf("line %d\r\n", i)))
	}
	// History: line 1..3 scrolled off, then line 4, line 5, "".
	from := s.At(0, 2, 0) // "ne 4"
	to := s.At(0, 4, 1)   // up to "line"
	sp := SpanOf(to, from)
	if got := s.SpanText(sp); got != "ne 4\nline" {
		t.Fatalf("SpanText = %q", got)
	}
	s.Feed([]byte("more\r\nmore\r\n"))
	if got := s.SpanText(sp); got != "ne 4\nline" {
		t.Fatalf("after output scrolled: %q", got)
	}
	back := s.At(3, 0, 0) // scrolled back 3: the view's top is line 3... plus 2
	if got := s.SpanText(Span{From: back, To: Pos{Line: back.Line, Col: 6}}); got != "line 3" {
		t.Fatalf("scrolled-back position reads %q", got)
	}
	bg := color.RGBA{1, 2, 3, 255}
	if r := s.RenderBack(s.Scrollback()-sp.From.Line, sp, bg); !strings.Contains(r, "48;2;1;2;3") {
		t.Fatalf("selection not drawn on bg: %q", r)
	}
	if !(Span{}).Empty() || sp.Empty() {
		t.Fatal("Empty")
	}
}

func TestPastesCarryNoControls(t *testing.T) {
	q := NewQueue()
	s := NewScreen(20, 3, q)
	s.Feed([]byte("\x1b[?2004h"))
	s.Paste("a\x1b[201~b\u009b201~\x03\x7f\tc\rd")
	s.Close()
	q.Close()
	var got []byte
	for p, ok := q.Pop(); ok; p, ok = q.Pop() {
		got = append(got, p...)
	}
	if want := "\x1b[200~a[201~b201~\tc\rd\x1b[201~"; string(got) != want {
		t.Fatalf("pasted %q, want %q", got, want)
	}
}

func TestQueueIsBounded(t *testing.T) {
	q := NewQueue()
	reply := make([]byte, 1<<20)
	for range 100 {
		q.Push(reply)
	}
	if p, _ := q.Pop(); len(p) > maxQueued+len(reply) {
		t.Fatalf("queued %d bytes", len(p))
	}
	q.Push([]byte("x"))
	if p, _ := q.Pop(); string(p) != "x" {
		t.Fatal("nothing is queued after a flood")
	}
}
