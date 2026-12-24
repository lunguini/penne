package editor

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/buffer"
)

// A long line's columns are those Tabs finds from its start, through any
// edits, wide characters, joined ones and tabs.
func TestLongLineColumns(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(1, 2))
	bits := []string{"a", "xyz ", "\t", "界", "e\u0301", "👩‍👩‍👧", "\u0301", "🇷🇴", "\x01", "function(){return 1};"}
	var b strings.Builder
	for b.Len() < 9*LongLine {
		b.WriteString(bits[r.IntN(len(bits))])
	}
	d := New(buffer.New([]string{"short", b.String()}))
	v := d.View(UnshownView)
	for range 300 {
		line := v.Line(1)
		at := r.IntN(len(line) + 1)
		if got, want := v.DisplayColAt(1, at), v.Tabs().DisplayCol(line, at); got != want {
			t.Fatalf("byte %d: column %d, want %d", at, got, want)
		}
		dc := r.IntN(len(line))
		got := v.ByteAtCol(1, dc)
		if want := v.Tabs().ColAt(line, dc); got != want {
			t.Fatalf("column %d: byte %d, want %d", dc, got, want)
		}
		v.SetCursor(buffer.Pos{Line: 1, Col: got}, false)
		if r.IntN(3) == 0 {
			v.Backspace()
		} else {
			v.Insert(bits[r.IntN(len(bits))])
		}
	}
	v.DisplayColAt(1, len(v.Line(1)))
	if got, want := v.LineWidth(1), v.Tabs().DisplayCol(v.Line(1), len(v.Line(1))); got != want {
		t.Fatalf("width %d, want %d", got, want)
	}
	v.SetTabs(7)
	if got, want := v.DisplayColAt(1, 5000), v.Tabs().DisplayCol(v.Line(1), 5000); got != want {
		t.Fatalf("other tab stops: %d, want %d", got, want)
	}
}

// Asking about one place of a long line again, and typing there, reads
// about as much of it however long it is.
func TestLongLineColumnsAreNotReadAgain(t *testing.T) {
	t.Parallel()
	for _, size := range []int{1 << 14, 1 << 22} {
		d := New(buffer.New([]string{strings.Repeat("x", size)}))
		v := d.View(UnshownView)
		if v.LineWidth(0) != size || v.Measured() != 0 {
			t.Fatalf("width %d, read %d", v.LineWidth(0), v.Measured())
		}
		v.SetCursor(buffer.Pos{Col: size / 2}, false)
		v.DisplayColAt(0, size/2)
		was := v.Measured()
		for range 10 {
			v.DisplayColAt(0, size/2+80)
			v.ByteAtCol(0, size/2)
		}
		if read := v.Measured() - was; read > 20*2*markEvery {
			t.Fatalf("%d bytes long: read %d again", size, read)
		}
	}
}
