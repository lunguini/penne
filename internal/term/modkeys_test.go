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
		// Unmodified, and Alt alone, stay the emulator's.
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
