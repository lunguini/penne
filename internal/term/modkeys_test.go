package term

import (
	"testing"

	"github.com/lunguini/flatte"
)

func TestModifiedKeysUseXtermEncoding(t *testing.T) {
	cases := []struct {
		k    flatte.KeyEvent
		want string
	}{
		{flatte.KeyEvent{Key: flatte.KeyUp, Mod: flatte.ModShift}, "\x1b[1;2A"},
		{flatte.KeyEvent{Key: flatte.KeyDown, Mod: flatte.ModShift}, "\x1b[1;2B"},
		{flatte.KeyEvent{Key: flatte.KeyLeft, Mod: flatte.ModCtrl}, "\x1b[1;5D"},
		{flatte.KeyEvent{Key: flatte.KeyRight, Mod: flatte.ModCtrl | flatte.ModShift}, "\x1b[1;6C"},
		{flatte.KeyEvent{Key: flatte.KeyHome, Mod: flatte.ModShift | flatte.ModAlt}, "\x1b[1;4H"},
		{flatte.KeyEvent{Key: flatte.KeyDelete, Mod: flatte.ModCtrl}, "\x1b[3;5~"},
		{flatte.KeyEvent{Key: flatte.KeyF5, Mod: flatte.ModShift}, "\x1b[15;2~"},
		{flatte.KeyEvent{Key: flatte.KeyF1, Mod: flatte.ModCtrl}, "\x1b[1;5P"},
		{flatte.KeyEvent{Key: flatte.KeyTab, Mod: flatte.ModShift}, "\x1b[Z"},
		// Alt alone adds an ESC prefix to the plain cursor sequence.
		{flatte.KeyEvent{Key: flatte.KeyUp}, "\x1b[A"},
		{flatte.KeyEvent{Key: flatte.KeyUp, Mod: flatte.ModAlt}, "\x1b\x1b[A"},
	}
	for _, c := range cases {
		q := NewQueue()
		s := NewScreen(80, 24, q)
		if !s.Key(c.k) {
			t.Fatalf("%+v not sent", c.k)
		}
		s.Close()
		q.Close()
		var got []byte
		for {
			p, ok := q.Pop()
			got = append(got, p...)
			if !ok {
				break
			}
		}
		if string(got) != c.want {
			t.Errorf("%+v sent %q, want %q", c.k, got, c.want)
		}
	}
}

func TestEditingKeysSendWhatMacTerminalsSend(t *testing.T) {
	cases := []struct {
		k    flatte.KeyEvent
		want string
	}{
		{flatte.KeyEvent{Key: flatte.KeyBackspace, Mod: flatte.ModCtrl}, "\x17"},
		{flatte.KeyEvent{Key: flatte.KeyBackspace, Mod: flatte.ModAlt}, "\x1b\x7f"},
		{flatte.KeyEvent{Key: flatte.KeyBackspace, Mod: flatte.ModSuper}, "\x15"},
		{flatte.KeyEvent{Key: flatte.KeyLeft, Mod: flatte.ModAlt}, "\x1bb"},
		{flatte.KeyEvent{Key: flatte.KeyRight, Mod: flatte.ModAlt}, "\x1bf"},
		{flatte.KeyEvent{Key: flatte.KeyLeft, Mod: flatte.ModSuper}, "\x01"},
		{flatte.KeyEvent{Key: flatte.KeyRight, Mod: flatte.ModSuper}, "\x05"},
		{flatte.KeyEvent{Key: flatte.KeyBackspace}, "\x7f"},
	}
	for _, c := range cases {
		q := NewQueue()
		s := NewScreen(80, 24, q)
		s.Key(c.k)
		s.Close()
		q.Close()
		var got []byte
		for {
			p, ok := q.Pop()
			got = append(got, p...)
			if !ok {
				break
			}
		}
		if string(got) != c.want {
			t.Errorf("%+v sent %q, want %q", c.k, got, c.want)
		}
	}
}

func TestURLAt(t *testing.T) {
	s := NewScreen(40, 5, NewQueue())
	t.Cleanup(s.Close)
	s.Feed([]byte("see https://example.com/a_(b)c?x=1. ok\r\n"))
	s.Feed([]byte("\x1b]8;;https://go.dev/doc\x1b\\docs\x1b]8;;\x1b\\ and /tmp/a.go\r\n"))
	s.Feed([]byte("wrapped https://example.com/" + "0123456789012345678901234" + "end\r\n"))
	at := func(line, col int) string { return s.URLAt(s.At(0, col, line)) }
	if got := at(0, 10); got != "https://example.com/a_(b)c?x=1" {
		t.Errorf("plain = %q", got)
	}
	if got := at(0, 2); got != "" {
		t.Errorf("before = %q", got)
	}
	if got := at(1, 1); got != "https://go.dev/doc" {
		t.Errorf("osc 8 = %q", got)
	}
	if got := at(1, 15); got != "" {
		t.Errorf("a path = %q", got)
	}
	if got := at(3, 5); got != "https://example.com/0123456789012345678901234end" {
		t.Errorf("wrapped = %q", got)
	}
}

func TestTrimURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://a.b/c.":      "https://a.b/c",
		"https://a.b/(c)":     "https://a.b/(c)",
		"https://a.b/c)":      "https://a.b/c",
		"https://a.b/c?d=e),": "https://a.b/c?d=e",
	} {
		if got := trimURL(in); got != want {
			t.Errorf("trimURL(%q) = %q, want %q", in, got, want)
		}
	}
}
