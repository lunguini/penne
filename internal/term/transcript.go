package term

import (
	"context"
	"strings"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"
)

// Transcript is the scrollback and the screen as they were when it was
// taken: cheap to take on the loop (the scrollback's rows are never
// changed once pushed, so it keeps them, and copies the screen's), read
// on any goroutine after.
type Transcript struct {
	first int // the history line of rows[0]
	width int
	rows  []uv.Line
	hard  map[int]bool // rows ended by a newline
}

// Transcript takes the history's rows now.
func (s *Screen) Transcript() Transcript {
	n, h := s.Scrollback(), s.emu.Height()
	t := Transcript{first: s.firstLine, width: s.emu.Width(), rows: make([]uv.Line, 0, n+h), hard: make(map[int]bool, len(s.hardBreaks))}
	for i := range n + h {
		t.rows = append(t.rows, s.lineAt(s.firstLine+i))
	}
	for line := range s.hardBreaks {
		t.hard[line] = true
	}
	return t
}

func (t Transcript) row(line int) uv.Line {
	if i := line - t.first; i >= 0 && i < len(t.rows) {
		return t.rows[i]
	}
	return nil
}

// Lines is the transcript as text: soft-wrapped rows joined into the line
// the program wrote, a wide character once, trailing spaces cut. ctx
// stops it early (with ctx's error).
func (t Transcript) Lines(ctx context.Context) (TranscriptText, error) {
	var x TranscriptText
	x.t = t
	for i := 0; i < len(t.rows); {
		if i%1024 == 0 && ctx.Err() != nil {
			return TranscriptText{}, ctx.Err()
		}
		first := t.first + i
		last := first
		for last+1 < t.first+len(t.rows) && !t.hard[last] && runsOn(t.row(last), t.row(last+1), t.width) {
			last++
		}
		text, _, _ := cellText(t.row, first, last, Pos{Line: -1})
		x.Text = append(x.Text, strings.TrimRight(string(text), " "))
		x.rows = append(x.rows, [2]int{first, last})
		i = last - t.first + 1
	}
	return x, nil
}

// TranscriptText is a transcript's lines as text, and where each came
// from.
type TranscriptText struct {
	Text []string
	t    Transcript
	rows [][2]int // each line's first and last history line
}

// Span is the cells bytes [from, to) of line i cover; empty when out of
// range.
func (x TranscriptText) Span(i, from, to int) Span {
	if i < 0 || i >= len(x.Text) || from < 0 || to > len(x.Text[i]) || from >= to {
		return Span{}
	}
	text, cells, _ := cellText(x.t.row, x.rows[i][0], x.rows[i][1], Pos{Line: -1})
	// The line's bytes as runes: text is the line before trimming, so the
	// same runes start it.
	r0 := utf8.RuneCountInString(x.Text[i][:from])
	r1 := utf8.RuneCountInString(x.Text[i][:to])
	if r1 > len(text) || r0 >= r1 {
		return Span{}
	}
	end := cells[r1-1]
	width := 1
	if row := x.t.row(end.Line); end.Col < len(row) {
		width = max(row[end.Col].Width, 1)
	}
	return Span{From: cells[r0], To: Pos{Line: end.Line, Col: end.Col + width}}
}
