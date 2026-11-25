package term

import "testing"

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
