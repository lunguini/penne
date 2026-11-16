package term

import (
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
