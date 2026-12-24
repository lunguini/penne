package diff

import (
	"fmt"
	"strings"
)

// numberedLine is how much of a line Numbered gives, in bytes.
const numberedLine = 1000

// Numbered is the changes of ops as text for a reader who has to name lines:
// each line with its number in b, then "+" (new), "-" (gone, no number) or a
// space, with context unchanged lines around each change and "…" where some
// are left out. shown are the lines of b in it, from 1, both ends included.
func Numbered(a, b []string, ops []Op, context int) (text string, shown [][2]int) {
	var out strings.Builder
	line := func(n int, mark byte, l string) {
		if len(l) > numberedLine {
			l = strings.ToValidUTF8(l[:numberedLine], "") + "…"
		}
		if n > 0 {
			fmt.Fprintf(&out, "%6d %c%s\n", n, mark, l)
		} else {
			fmt.Fprintf(&out, "%6s %c%s\n", "", mark, l)
		}
	}
	lines := func(from, to int, mark byte) {
		if from >= to {
			return
		}
		for i := from; i < to; i++ {
			line(i+1, mark, b[i])
		}
		if n := len(shown); n > 0 && shown[n-1][1] == from {
			shown[n-1][1] = to
		} else {
			shown = append(shown, [2]int{from + 1, to})
		}
	}
	for i, op := range ops {
		switch op.Kind {
		case Delete:
			for _, l := range a[op.A0:op.A1] {
				line(0, '-', l)
			}
		case Insert:
			lines(op.B0, op.B1, '+')
		case Equal:
			head, tail := op.B0, op.B1 // what ends the change before, and begins the next
			if i > 0 {
				head = min(op.B0+context, op.B1)
			}
			if i < len(ops)-1 {
				tail = max(op.B1-context, head)
			}
			lines(op.B0, head, ' ')
			if head < tail && len(ops) > 1 {
				out.WriteString("…\n")
			}
			lines(tail, op.B1, ' ')
		}
	}
	return out.String(), shown
}
