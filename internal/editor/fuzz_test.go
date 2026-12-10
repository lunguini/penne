package editor

import (
	"testing"
	"unicode/utf8"

	"github.com/lunguini/penne/internal/buffer"
)

// FuzzEditing runs a sequence of editing commands over arbitrary text and
// checks what must always hold: every selection sits inside the text on a
// rune boundary, undoing everything gives the original text back, redoing
// everything gives the edited text, and wrapping any line yields ordered
// rows.
func FuzzEditing(f *testing.F) {
	for _, s := range []struct {
		text string
		ops  []byte
	}{
		{"", []byte{0, 1, 2, 3}},
		{"a\r\nb", []byte{4, 5, 6, 7, 8}},
		{"é́x 👨‍👩‍👧 中文\tשלום", []byte{1, 1, 1, 9, 2, 2, 10, 11, 12, 13}},
		{"one two\nthree\n\nfour", []byte{14, 15, 16, 17, 18, 19, 20, 21, 22, 23}},
		{"x x x\nx", []byte{24, 25, 26, 27, 28, 29, 30, 31}},
	} {
		f.Add(s.text, s.ops)
	}
	f.Fuzz(func(t *testing.T, s string, ops []byte) {
		if !utf8.ValidString(s) || len(ops) > 64 {
			return
		}
		d := doc(s)
		for i, op := range ops {
			fuzzOp(d, op, i)
			fuzzSels(t, d, op)
		}
		for d.Redo() {
		}
		edited := d.Text().String()
		for d.Undo() {
			fuzzSels(t, d, 255)
		}
		if got := d.Text().String(); got != s {
			t.Fatalf("undo all: %q, want %q", got, s)
		}
		for d.Redo() {
			fuzzSels(t, d, 254)
		}
		if got := d.Text().String(); got != edited {
			t.Fatalf("redo all: %q, want %q", got, edited)
		}
		var tabs Tabs
		for l := range d.Lines() {
			line := d.Line(l)
			for _, w := range []int{1, 2, 3, 7} {
				rows, _ := tabs.Wrap(line, w)
				for k := 1; k < len(rows); k++ {
					if rows[k].Start <= rows[k-1].Start || rows[k].Start > len(line) {
						t.Fatalf("wrap %q at %d: rows %v", line, w, rows)
					}
				}
			}
		}
	})
}

func fuzzOp(d *View, op byte, i int) {
	ext := op&0x80 != 0
	switch op % 32 {
	case 0:
		d.Insert("x")
	case 1:
		d.Right(ext)
	case 2:
		d.Left(ext)
	case 3:
		d.Backspace()
	case 4:
		d.Delete()
	case 5:
		d.Newline()
	case 6:
		d.Vertical(1, ext)
	case 7:
		d.Vertical(-1, ext)
	case 8:
		d.Undo()
	case 9:
		d.Redo()
	case 10:
		d.WordLeft(ext)
	case 11:
		d.WordRight(ext)
	case 12:
		d.DeleteWordBackward()
	case 13:
		d.DeleteWordForward()
	case 14:
		d.Home(ext)
	case 15:
		d.End(ext)
	case 16:
		d.AddCursorVertical(1)
	case 17:
		d.AddCursorVertical(-1)
	case 18:
		d.SelectNextMatch()
	case 19:
		d.SelectAllOccurrences()
	case 20:
		d.Duplicate()
	case 21:
		d.DeleteLines()
	case 22:
		d.MoveLines(true)
	case 23:
		d.MoveLines(false)
	case 24:
		d.Cut()
	case 25:
		d.Insert("é\n中")
	case 26:
		d.SelectAll()
	case 27:
		d.DeleteToLineStart()
	case 28:
		d.DeleteToLineEnd()
	case 29:
		d.SelectWord(buffer.Pos{Line: i % d.Lines(), Col: i})
	case 30:
		d.InsertSpacesToTab()
	case 31:
		d.SelectColumns(buffer.Pos{Line: 0, Col: i % 5}, buffer.Pos{Line: i % 4, Col: i % 7})
	}
}

func fuzzSels(t *testing.T, d *View, op byte) {
	t.Helper()
	sels, primary := d.Sels()
	if primary < 0 || primary >= len(sels) {
		t.Fatalf("op %d: primary %d of %d", op, primary, len(sels))
	}
	for _, s := range sels {
		for _, p := range []buffer.Pos{s.Anchor, s.Cursor} {
			if p.Line < 0 || p.Line >= d.Lines() {
				t.Fatalf("op %d: line %v outside %d lines", op, p, d.Lines())
			}
			line := d.Line(p.Line)
			if p.Col < 0 || p.Col > len(line) {
				t.Fatalf("op %d: col %v outside %q", op, p, line)
			}
			if p.Col < len(line) && !utf8.RuneStart(line[p.Col]) {
				t.Fatalf("op %d: %v inside a rune of %q", op, p, line)
			}
		}
	}
}
