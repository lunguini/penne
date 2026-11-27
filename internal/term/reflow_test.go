package term

import "testing"

func TestResizeReflowsSoftWrappedScreenAndScrollback(t *testing.T) {
	s := NewScreen(10, 3, NewQueue())
	defer s.Close()
	s.Feed([]byte("abcdefghijklmnopqrstuvwx"))

	before := s.At(0, 4, 1)
	positions := s.Resize(6, 4, before)
	if got, want := s.TextBack(0), "ghijkl\nmnopqr\nstuvwx\n"; got != want {
		t.Fatalf("live after resize = %q, want %q", got, want)
	}
	if got, want := s.TextBack(s.Scrollback()), "abcdef\nghijkl\nmnopqr\nstuvwx"; got != want {
		t.Fatalf("history after resize = %q, want %q", got, want)
	}
	mapped, ok := positions.Map(before)
	if !ok || mapped != (Pos{Line: 2, Col: 2}) {
		t.Fatalf("mapped %v = %v, %v; want line 2 col 2", before, mapped, ok)
	}
	if x, y, ok := s.Cursor(); !ok || x != 0 || y != 3 {
		t.Fatalf("cursor after resize = %d,%d,%v, want 0,3,true", x, y, ok)
	}
}

func TestResizeKeepsHardBreaksAndWidenedText(t *testing.T) {
	s := NewScreen(5, 4, NewQueue())
	defer s.Close()
	s.Feed([]byte("abcde\r\n"))
	s.Feed([]byte("fghij\r\n"))
	s.Feed([]byte("klm"))
	s.Resize(8, 4)
	if got, want := s.TextBack(s.Scrollback()), "abcde\nfghij\nklm\n"; got != want {
		t.Fatalf("hard lines after widening = %q, want %q", got, want)
	}

	s.Resize(3, 4)
	if got, want := s.TextBack(s.Scrollback()), "abc\nde\nfgh\nij"; got != want {
		t.Fatalf("top after narrowing = %q, want %q", got, want)
	}
	if got, want := s.TextBack(0), "fgh\nij\nklm\n"; got != want {
		t.Fatalf("live after narrowing = %q, want %q", got, want)
	}
}

func TestResizeKeepsLinkCellsAndDetection(t *testing.T) {
	s := NewScreen(10, 4, NewQueue())
	defer s.Close()
	s.Feed([]byte("\x1b]8;;https://go.dev/doc\x1b\\https://go.dev/doc\x1b]8;;\x1b\\"))
	before := Pos{Line: 1, Col: 3}
	if got := s.URLAt(before); got != "https://go.dev/doc" {
		t.Fatalf("URL before resize = %q", got)
	}

	positions := s.Resize(6, 4, before)
	mapped, ok := positions.Map(before)
	if !ok {
		t.Fatal("link position was not mapped")
	}
	if got := s.URLAt(mapped); got != "https://go.dev/doc" {
		t.Fatalf("URL after resize at %v = %q", mapped, got)
	}
	span, ok := s.LinkSpanAt(mapped)
	if !ok || span.From != (Pos{Line: 0, Col: 0}) || span.To.Line < 2 {
		t.Fatalf("link span after resize = %+v, %v", span, ok)
	}
}

func TestResizeLeavesAlternateScreenToRedraw(t *testing.T) {
	s := NewScreen(10, 3, NewQueue())
	defer s.Close()
	s.Feed([]byte("\x1b[?1049habcdefghijk"))
	s.Resize(6, 3)
	if !s.AltScreen() {
		t.Fatal("resize left alternate screen")
	}
	if got := s.Text(); got == "abcdef\nghijk\n" {
		t.Fatalf("alternate screen was reflowed: %q", got)
	}
}

func TestResizeKeepsCursorAfterRightMarginCharacter(t *testing.T) {
	s := NewScreen(5, 3, NewQueue())
	defer s.Close()
	s.Feed([]byte("abcde"))
	s.Resize(3, 3)
	if x, y, ok := s.Cursor(); !ok || x != 2 || y != 1 {
		t.Fatalf("cursor after resize = %d,%d,%v, want 2,1,true", x, y, ok)
	}
	s.Feed([]byte("f"))
	if got, want := s.TextBack(0), "abc\ndef\n"; got != want {
		t.Fatalf("text after typing at resized margin = %q, want %q", got, want)
	}
}

func TestSelectionPositionsMapAcrossReflow(t *testing.T) {
	s := NewScreen(8, 3, NewQueue())
	defer s.Close()
	s.Feed([]byte("abcdefghijkl"))
	selection := Span{From: s.At(0, 2, 0), To: s.At(0, 6, 0)}
	positions := s.Resize(5, 3, selection.From, selection.To)
	selection.From, _ = positions.Map(selection.From)
	selection.To, _ = positions.Map(selection.To)
	if got := s.SpanText(selection); got != "cdef" {
		t.Fatalf("selection after resize = %q, want %q", got, "cdef")
	}
}
