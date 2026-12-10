package term

import (
	"image/color"
	"testing"
)

// FuzzScreen feeds arbitrary program output (escape sequences, wide and
// combining characters, OSC links and titles) in chunks, resizing between
// them, and reads the screen back the ways the app does: nothing a
// program prints may panic the app.
func FuzzScreen(f *testing.F) {
	f.Add([]byte("hi \x1b[31mred\x1b[0m 中文 é 👨‍👩‍👧\r\n\x1b]8;;http://x\x1b\\link\x1b]8;;\x1b\\\n"), []byte{20, 4, 3, 2, 80, 1})
	f.Add([]byte("\x1b[?1049h\x1b[2J\x1b[999;999H\x1b[?1000h\x1b]0;title\x07\x1b]7;file:///tmp\x07"), []byte{1, 1, 200, 50})
	f.Add([]byte("\x1b[1;1r\x1b[5L\x1b[3M\x1b[@\x1b[P\x1b[99X\tA\tB\x08\x08\x1b[3g"), []byte{3, 7, 9, 2})
	f.Fuzz(func(t *testing.T, out, sizes []byte) {
		if len(out) > 1<<14 || len(sizes) > 16 {
			return
		}
		q := NewQueue()
		s := NewScreen(20, 4, q)
		defer s.Close()
		s.SetScrollback(50)
		chunks := max(len(sizes)/2, 1)
		step := len(out)/chunks + 1
		for i := 0; i < len(out); i += step {
			s.Feed(out[i:min(i+step, len(out))])
			if k := 2 * (i / step); k+1 < len(sizes) {
				s.Resize(int(sizes[k]%120), int(sizes[k+1]%60), Pos{Line: 0, Col: 3})
			}
			read(s)
		}
	})
}

// read reads the screen back as the app draws, copies and hovers it.
func read(s *Screen) {
	cols, rows := s.Size()
	_, _ = s.Text(), s.Render()
	_, _, _ = s.Cursor()
	back := s.Scrollback()
	for _, b := range []int{0, back, back + 5} {
		_ = s.TextBack(b)
		sel := SpanOf(s.At(b, 0, 0), s.At(b, cols+3, rows+3))
		_ = s.RenderBack(b, sel, color.Black, sel)
		_ = s.SpanText(sel)
		for y := -1; y <= rows; y++ {
			for x := -1; x <= cols; x += max(cols/3, 1) {
				p := s.At(b, x, y)
				_ = s.HasLine(p)
				_ = s.LinksAt(p)
				_ = s.URLAt(p)
				_, _ = s.LinkSpanAt(p)
			}
		}
	}
}
