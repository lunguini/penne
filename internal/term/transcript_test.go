package term

import (
	"context"
	"fmt"
	"image/color"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// find is every match of re in the transcript, as spans.
func find(t *testing.T, s *Screen, re string) []Span {
	t.Helper()
	x, err := s.Transcript().Lines(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []Span
	for i, line := range x.Text {
		for _, m := range regexp.MustCompile(re).FindAllStringIndex(line, -1) {
			out = append(out, x.Span(i, m[0], m[1]))
		}
	}
	return out
}

func TestTranscriptJoinsSoftWrappedRows(t *testing.T) {
	t.Parallel()
	s := NewScreen(6, 3, NewQueue())
	defer s.Close()
	s.Feed([]byte("one\r\nabcdefghij\r\nlast"))
	x, err := s.Transcript().Lines(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"one", "abcdefghij", "last"}; !slices.Equal(x.Text, want) {
		t.Fatalf("lines = %q, want %q", x.Text, want)
	}
	// A match across the wrap covers the end of one row and the start of
	// the next.
	got := find(t, s, "efgh")
	if len(got) != 1 || got[0] != (Span{From: Pos{1, 4}, To: Pos{2, 2}}) {
		t.Fatalf("efgh = %+v", got)
	}
	if text := s.SpanText(got[0]); text != "efgh" {
		t.Fatalf("its text = %q", text)
	}
}

func TestTranscriptKeepsHardBreaksAtFullRows(t *testing.T) {
	t.Parallel()
	s := NewScreen(4, 3, NewQueue())
	defer s.Close()
	s.Feed([]byte("abcd\r\nefgh\r\n"))
	x, _ := s.Transcript().Lines(context.Background())
	if want := []string{"abcd", "efgh", ""}; !slices.Equal(x.Text, want) {
		t.Fatalf("lines = %q, want %q", x.Text, want)
	}
	if got := find(t, s, "de"); len(got) != 0 {
		t.Fatalf("a match across a newline: %+v", got)
	}
}

func TestTranscriptWideCharacters(t *testing.T) {
	t.Parallel()
	s := NewScreen(10, 2, NewQueue())
	defer s.Close()
	s.Feed([]byte("a世界b"))
	got := find(t, s, "界b")
	if len(got) != 1 || got[0] != (Span{From: Pos{0, 3}, To: Pos{0, 6}}) {
		t.Fatalf("界b = %+v", got)
	}
	got = find(t, s, "世")
	if len(got) != 1 || got[0] != (Span{From: Pos{0, 1}, To: Pos{0, 3}}) {
		t.Fatalf("世 = %+v (both its cells)", got)
	}
}

func TestTranscriptSearchesTheScrollback(t *testing.T) {
	t.Parallel()
	s := NewScreen(20, 2, NewQueue())
	defer s.Close()
	for i := range 100 {
		s.Feed([]byte(strings.Repeat("x", i%7) + "needle\r\n"))
	}
	got := find(t, s, "needle")
	if len(got) != 100 {
		t.Fatalf("%d matches, want 100", len(got))
	}
	if got[0].From.Line != 0 || got[99].From.Line != 99 {
		t.Fatalf("first %v last %v", got[0], got[99])
	}
}

func TestTranscriptStopsWhenCancelled(t *testing.T) {
	t.Parallel()
	s := NewScreen(20, 2, NewQueue())
	defer s.Close()
	s.Feed([]byte("a\r\nb\r\n"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Transcript().Lines(ctx); err == nil {
		t.Fatal("a cancelled search went on")
	}
}

func TestTranscriptIsUnchangedByLaterOutput(t *testing.T) {
	t.Parallel()
	s := NewScreen(10, 2, NewQueue())
	defer s.Close()
	s.Feed([]byte("old\r\n"))
	tr := s.Transcript()
	s.Feed([]byte("\x1b[Hnew"))
	x, _ := tr.Lines(context.Background())
	if x.Text[0] != "old" {
		t.Fatalf("taken transcript changed: %q", x.Text)
	}
}

func TestRenderPaintedDrawsLaterPaintsOver(t *testing.T) {
	t.Parallel()
	s := NewScreen(10, 2, NewQueue())
	defer s.Close()
	s.Feed([]byte("abcdef"))
	red, blue := color.RGBA{R: 255, A: 255}, color.RGBA{B: 255, A: 255}
	out := s.RenderPainted(0, []Paint{
		{Span: Span{From: Pos{0, 0}, To: Pos{0, 4}}, Bg: red},
		{Span: Span{From: Pos{0, 2}, To: Pos{0, 3}}, Bg: blue},
	})
	if !strings.Contains(out, "48;2;255;0;0mab") || !strings.Contains(out, "48;2;0;0;255mc") || !strings.Contains(out, "48;2;255;0;0md") {
		t.Fatalf("painted = %q", out)
	}
	if s.RenderPainted(0, []Paint{{Span: Span{From: Pos{9, 0}, To: Pos{9, 1}}, Bg: red}}) != s.Render() {
		t.Fatal("a paint out of the history changed the render")
	}
}

// BenchmarkTranscript is taking a full scrollback's transcript, as the
// find bar does every 250 ms while output flows.
func BenchmarkTranscript(b *testing.B) {
	s := NewScreen(80, 24, NewQueue())
	defer s.Close()
	var out strings.Builder
	for i := range 12_000 {
		fmt.Fprintf(&out, "line %d\r\n", i)
	}
	s.Feed([]byte(out.String()))
	b.ReportAllocs()
	for b.Loop() {
		_ = s.Transcript()
	}
}
