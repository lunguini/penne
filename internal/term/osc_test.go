package term

import (
	"image/color"
	"strings"
	"testing"

	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/testwait"
)

func popReply(t *testing.T, q *Queue, want string) string {
	t.Helper()
	var reply strings.Builder
	for reply.Len() < len(want) { // a misordered reply fails the compare, not the deadline
		got := make(chan struct {
			b  []byte
			ok bool
		}, 1)
		go func() {
			b, ok := q.Pop()
			got <- struct {
				b  []byte
				ok bool
			}{b, ok}
		}()
		item, ok := testwait.RecvOK(got)
		if !ok {
			q.Close()
			<-got
			t.Fatal("terminal did not answer the color query")
			return reply.String()
		}
		if !item.ok {
			t.Fatal("terminal queue closed before its color reply")
			return reply.String()
		}
		reply.Write(item.b)
	}
	return reply.String()
}

func testTerminalPalette() theme.Palette {
	return theme.Palette{
		Text:    color.NRGBA{R: 0x1f, G: 0x1d, B: 0x1a, A: 0xff},
		Content: color.NRGBA{R: 0xfe, G: 0xfd, B: 0xfb, A: 0xff},
		ANSI: [16]color.NRGBA{
			{R: 0x24, G: 0x29, B: 0x2f, A: 0xff},
			{R: 0xcf, G: 0x22, B: 0x2e, A: 0xff},
		},
	}
}

func TestDefaultColorQueriesUsePalette(t *testing.T) {
	q := NewQueue()
	s := NewScreen(40, 2, q)
	defer s.Close()
	s.SetPalette(testTerminalPalette())
	s.Feed([]byte("\x1b]10;?\a\x1b]11;?\a"))

	const want = "\x1b]10;rgb:1f1f/1d1d/1a1a\a\x1b]11;rgb:fefe/fdfd/fbfb\a"
	if got := popReply(t, q, want); got != want {
		t.Fatalf("color replies = %q, want %q", got, want)
	}
}

func TestDefaultColorResetsFollowPalette(t *testing.T) {
	q := NewQueue()
	s := NewScreen(40, 2, q)
	defer s.Close()
	palettes := theme.Default()
	dark, light := palettes.Dark, palettes.Light
	s.SetPalette(dark)
	s.Feed([]byte("\x1b]10;#ff0000\a\x1b]11;#00ff00\a"))
	s.SetPalette(light)
	s.Feed([]byte("\x1b]10;?\a\x1b]11;?\a"))
	const explicit = "\x1b]10;rgb:ffff/0000/0000\a\x1b]11;rgb:0000/ffff/0000\a"
	if got := popReply(t, q, explicit); got != explicit {
		t.Fatalf("explicit colors = %q, want %q", got, explicit)
	}

	s.Feed([]byte("\x1b]110\a\x1b]111\a"))
	s.SetPalette(dark)
	s.Feed([]byte("\x1b]10;?\a\x1b]11;?\a"))
	const reset = "\x1b]10;rgb:f5f5/f2f2/ecec\a\x1b]11;rgb:2121/2020/1d1d\a"
	if got := popReply(t, q, reset); got != reset {
		t.Fatalf("reset colors = %q, want %q", got, reset)
	}
}

func TestPaletteQueriesReturnCurrentANSIColors(t *testing.T) {
	q := NewQueue()
	s := NewScreen(40, 2, q)
	defer s.Close()
	s.SetPalette(testTerminalPalette())
	s.Feed([]byte("\x1b]4;0;?;1;?;16;?\a"))

	const want = "\x1b]4;0;rgb:2424/2929/2f2f\x1b\\\x1b]4;1;rgb:cfcf/2222/2e2e\x1b\\\x1b]4;16;rgb:0000/0000/0000\x1b\\"
	if got := popReply(t, q, want); got != want {
		t.Fatalf("palette replies = %q, want %q", got, want)
	}
}

// The palette replies Penne writes and the default-color replies the
// emulator writes reach the program in the order it asked for them.
func TestColorRepliesKeepQueryOrder(t *testing.T) {
	q := NewQueue()
	s := NewScreen(40, 2, q)
	defer s.Close()
	s.SetPalette(testTerminalPalette())
	const one = "\x1b]11;rgb:fefe/fdfd/fbfb\a\x1b]4;0;rgb:2424/2929/2f2f\x1b\\\x1b]10;rgb:1f1f/1d1d/1a1a\a"
	for range 200 {
		s.Feed([]byte("\x1b]11;?\a\x1b]4;0;?\a\x1b]10;?\a"))
	}
	want := strings.Repeat(one, 200)
	if got := popReply(t, q, want); got != want {
		t.Fatalf("color replies out of order: first difference at byte %d", firstDiff(got, want))
	}
}

func firstDiff(a, b string) int {
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			return i
		}
	}
	return min(len(a), len(b))
}

func TestPaletteQueryRejectsInvalidRequests(t *testing.T) {
	s := NewScreen(40, 2, NewQueue())
	defer s.Close()
	for _, request := range []string{"4;0", "4;256;?", "4;0;#112233", "4;0;?;1"} {
		if s.paletteQuery([]byte(request)) {
			t.Errorf("palette query accepted %q", request)
		}
	}
	request := "4;" + strings.TrimSuffix(strings.Repeat("0;?;", maxPaletteQueries+1), ";")
	if s.paletteQuery([]byte(request)) {
		t.Error("oversized palette query was accepted")
	}
}

// Claude Code's title begins with ✳ (E2 9C B3): the 9C is not the string's
// end, however the output is cut up.
func TestTitleWithC1ByteInACharacter(t *testing.T) {
	for _, end := range []string{"\x07", "\x1b\\", "\x9c"} {
		out := "a\x1b]0;✳ Fix œ the lexer" + end + "b✳c"
		for _, step := range []int{1, 2, 3, len(out)} {
			s := NewScreen(40, 2, NewQueue())
			for i := 0; i < len(out); i += step {
				s.Feed([]byte(out[i:min(i+step, len(out))]))
			}
			if s.Title() != "✳ Fix œ the lexer" {
				t.Errorf("end %q, %d at a time: title %q", end, step, s.Title())
			}
			if got := s.Text(); got != "ab✳c\n" {
				t.Errorf("end %q, %d at a time: screen %q", end, step, got)
			}
			s.Close()
		}
	}
}

func TestTitles(t *testing.T) {
	for out, want := range map[string]string{
		"\x1b]2;two\x07":                   "two",
		"\x1b]1;icon\x07":                  "",
		"\x1b]0;a\x07\x1b]0;\x07":          "",
		"\x1b]0;a\x07\x1b]0;cancelled\x18": "a",
		"\x1b]0;bad \xe2 byte\x07":         "bad  byte",
		"\x1b\x1b]0;x\x07":                 "x",
	} {
		s := NewScreen(40, 2, NewQueue())
		s.Feed([]byte(out))
		if s.Title() != want {
			t.Errorf("%q: title %q, want %q", out, s.Title(), want)
		}
		s.Close()
	}
	// The caller's bytes stay as they were.
	p := []byte("\x1b]0;✳\x07")
	s := NewScreen(40, 2, NewQueue())
	defer s.Close()
	s.Feed(p)
	if string(p) != "\x1b]0;✳\x07" {
		t.Errorf("fed bytes changed: %q", p)
	}
}

func TestWorkingDirectoryWithC1ByteInACharacter(t *testing.T) {
	const dir = "file:///tmp/✳❳"
	for _, end := range []string{"\x07", "\x1b\\", "\x9c"} {
		out := "a\x1b]7;" + dir + end + "b"
		for _, step := range []int{1, 2, 3, len(out)} {
			s := NewScreen(40, 2, NewQueue())
			for i := 0; i < len(out); i += step {
				s.Feed([]byte(out[i:min(i+step, len(out))]))
			}
			if got := s.Dir(); got != dir {
				t.Errorf("end %q, %d at a time: working directory %q, want %q", end, step, got, dir)
			}
			if got := s.Text(); got != "ab\n" {
				t.Errorf("end %q, %d at a time: screen %q", end, step, got)
			}
			s.Close()
		}
	}
}

func TestWorkingDirectoryIgnoresOtherStrings(t *testing.T) {
	s := NewScreen(40, 2, NewQueue())
	defer s.Close()
	s.Feed([]byte("\x9d7;file:///tmp/✳\x9c\x1bPq\x9d7;file:///tmp/other\x07\x1b\\"))
	if got := s.Dir(); got != "file:///tmp/✳" {
		t.Errorf("working directory = %q", got)
	}
}
