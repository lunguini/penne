package app

import (
	"runtime"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/buffer"
)

// frameWork is what a key and its frame cost in the driver: bytes allocated,
// and bytes of long lines read to find columns.
func frameWork(d *flatest.Driver[State], n int, send func()) (allocated, read int) {
	doc := d.State().currentFile().doc
	var before, after runtime.MemStats
	was := doc.Measured()
	runtime.ReadMemStats(&before)
	for range n {
		send()
		d.Frame()
	}
	runtime.ReadMemStats(&after)
	return int(after.TotalAlloc-before.TotalAlloc) / n, (doc.Measured() - was) / n
}

// A frame of a file with one very long line, and moving the caret in it,
// cost as much however long the line is; so does typing, but for the copy
// of the line an edit makes.
func TestALongLineCostsNoMoreThanItsPart(t *testing.T) {
	// Not parallel: it counts what the process allocates.
	type cost struct{ move, typed, read int }
	costOf := func(size int) (c cost) {
		root := restoreRoot(t, map[string]string{"app.min.js": strings.Repeat("function f(a,b){return a+b};", size/28) + "\n"})
		d := launch(t, root)
		openAll(t, d, "app.min.js")
		doc := d.State().currentFile().doc
		doc.SetCursor(buffer.Pos{Col: 50}, false)
		for range 3 {
			d.Send(key(flatte.KeyRight))
			d.Frame()
		}
		line := len(doc.Line(0))
		c.move, c.read = frameWork(d, 10, func() { d.Send(key(flatte.KeyRight)) })
		typed, read := frameWork(d, 10, func() { d.Send(char('x')) })
		c.typed, c.read = typed-line, max(c.read, read)
		return c
	}
	small, big := costOf(60_000), costOf(6_000_000)
	t.Logf("small %+v, big %+v", small, big)
	if big.move > 2*small.move || big.read > 2*small.read+1024 {
		t.Errorf("moving in a line 100 times longer costs %+v, not %+v", big, small)
	}
	if big.typed > 2*small.typed {
		t.Errorf("typing in a line 100 times longer costs %+v, not %+v", big, small)
	}
}

// Far along a long line the frame shows what is there, and the caret, a
// click and End find their places.
func TestFarAlongALongLine(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	for i := range 20_000 {
		b.WriteString("é\t")
		b.WriteString(strings.Repeat("0123456789"[i%10:i%10+1], 6))
		b.WriteByte(' ')
	}
	line := b.String()
	d := launch(t, restoreRoot(t, map[string]string{"long.txt": line + "\nnext\n"}))
	openAll(t, d, "long.txt")
	s := d.State()
	f := s.currentFile()
	for _, at := range []int{len(line) / 2, len(line), 100} {
		for at < len(line) && line[at] != ' ' {
			at++
		}
		f.doc.SetCursor(buffer.Pos{Col: at}, false)
		s.ensureVisible()
		d.Settle()
		x, y, ok := s.cellOf(f.doc.Cursor())
		if !ok || y != 0 {
			t.Fatalf("byte %d: the caret is at %d, %d (%v)", at, x, y, ok)
		}
		if got := s.posAt(x, y); got != f.doc.Cursor() {
			t.Fatalf("a click on byte %d finds %v", at, got)
		}
		text := frameText(d.Frame())
		if want := line[at-3 : at]; !strings.Contains(text, want) {
			t.Fatalf("byte %d: the frame lacks %q:\n%s", at, want, text)
		}
		if f.left != 0 {
			want := f.doc.Tabs().DisplayCol(line, at)
			if got := x + f.left - s.gutterCols(f.doc.Lines()); got != want {
				t.Fatalf("byte %d is drawn at column %d, want %d", at, got, want)
			}
		}
	}
}
