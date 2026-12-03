package editor

import (
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// MinWrapCols is how many columns a wrapped line's continuation rows keep
// for text at least: their indent gives way before that.
const MinWrapCols = 20

// Row is one screen row of a wrapped line: the byte it starts at, and that
// byte's display column in the line.
type Row struct{ Start, Col int }

// Wrap breaks line into rows that fit width cells. A row ends after the last space or punctuation
// that fits (a space at the edge stays on its row); a word wider than a row is broken where
// the row is full. Rows after the first are drawn indent cells in: the
// line's leading whitespace, less where fewer than MinWrapCols columns
// would stay. A width of 0 or less is no wrapping.
func (t Tabs) Wrap(line string, width int) (rows []Row, indent int) {
	if width <= 0 {
		return []Row{{}}, 0
	}
	indent = t.WrapIndent(line, width)
	next := func(i int, g string, x float64) float64 {
		if len(g) > 1 || g[0] < ' ' || g[0] >= 0x7f {
			return float64(t.Advance(int(x), g))
		}
		return x + 1
	}
	return wrapBy(line, float64(width), float64(indent), next, func(_ int, x float64) int { return int(x) }), indent
}

// WrapIndent is how many cells in Wrap draws a line's rows after its
// first, at width cells: its leading whitespace, less where fewer than
// MinWrapCols columns would stay.
func (t Tabs) WrapIndent(line string, width int) int {
	return min(t.DisplayCol(line, len(line)-len(trimIndent(line))), max(width-MinWrapCols, 0))
}

// WrapX is Wrap for text set at measured advances (proportional type): xs
// is the x of each byte boundary of line (len(line)+1 values, as
// layout.ProseMeasure gives them), width the room in the same unit, and
// indentW the width of the rows after the first's indent. Rows break as
// Wrap's do; their Col is the display column of their start, as Wrap's.
func (t Tabs) WrapX(line string, width, indentW float64, xs []float64) []Row {
	if width <= 0 || len(xs) != len(line)+1 {
		return []Row{{}}
	}
	next := func(i int, g string, _ float64) float64 { return xs[i+len(g)] }
	return wrapBy(line, width, indentW, next, func(at int, _ float64) int { return t.DisplayCol(line, at) })
}

// wrapBy breaks line into rows no wider than width, next(i, g, x) being
// the x after grapheme g at byte i, which starts at x (x runs from 0 at
// the line's start), and indent the width rows after the first lose; col
// gives a row's Col from its start byte and x.
func wrapBy(line string, width, indent float64, next func(i int, g string, x float64) float64, col func(at int, x float64) int) []Row {
	rows := []Row{{}}
	avail := width
	rs, rx := 0, 0.0  // the row's start: byte, x
	brk, bx := 0, 0.0 // the row's last break, after its start (brk > rs)
	after := false    // a break may follow the last grapheme
	for i, x := 0, 0.0; ; {
		if i == len(line) {
			return rows
		}
		g := graphemeAt(line, i)
		nx := next(i, g, x)
		space := g == " " || g == "\t"
		if i > rs && (after || space) {
			brk, bx = i, x
		}
		if nx-rx > avail+1e-9 && i > rs {
			at, atX := i, x
			switch {
			case space: // a space at the edge hangs there: no row starts with one
				at, atX = i+len(g), nx
			case brk > rs:
				at, atX = brk, bx
			}
			if at == len(line) {
				return rows // only hanging space was left
			}
			rows = append(rows, Row{at, col(at, atX)})
			rs, rx, brk, avail = at, atX, 0, width-indent
			i, x, after = at, atX, false // measure the moved text again
			continue
		}
		after = space || breaksAfter(g)
		i, x = i+len(g), nx
	}
}

// trimIndent is line without its leading spaces and tabs.
func trimIndent(line string) string {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	return line[i:]
}

// graphemeAt is the grapheme starting at byte i of s; ASCII not followed
// by a combining character is one byte.
func graphemeAt(s string, i int) string {
	if s[i] < utf8.RuneSelf && (i+1 == len(s) || s[i+1] < utf8.RuneSelf) {
		return s[i : i+1]
	}
	g, _, _, _ := uniseg.FirstGraphemeClusterInString(s[i:], -1)
	return g
}

// breaksAfter reports punctuation a row may end with: not '_', which is
// part of a name.
func breaksAfter(g string) bool {
	r, _ := utf8.DecodeRuneInString(g)
	return r != '_' && (unicode.IsPunct(r) || unicode.IsSymbol(r))
}

// RowOf is the index of the row holding byte col: the last that starts at
// or before it.
func RowOf(rows []Row, col int) int {
	lo, hi := 0, len(rows)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if rows[mid].Start <= col {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}

// RowEnd is the last place on row k of line: the line's end on its last
// row, else the start of the row's last grapheme (its end is the next
// row's start).
func RowEnd(line string, rows []Row, k int) int {
	if k >= len(rows)-1 {
		return len(line)
	}
	end, at := rows[k+1].Start, rows[k].Start
	for i := at; i < end; i += len(graphemeAt(line, i)) {
		at = i
	}
	return at
}

// ColInRow is the byte of row k of line nearest display column dc of the
// row (0 at the row's first character) without passing it, within the row.
func (t Tabs) ColInRow(line string, rows []Row, k, dc int) int {
	start := rows[k].Start
	end := RowEnd(line, rows, k)
	w, col := rows[k].Col, start
	for col < end {
		g := graphemeAt(line, col)
		nw := t.Advance(w, g)
		if nw-rows[k].Col > dc {
			break
		}
		w, col = nw, col+len(g)
	}
	return col
}
