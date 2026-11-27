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
	rows = []Row{{}}
	if width <= 0 {
		return rows, 0
	}
	indent = min(t.DisplayCol(line, len(line)-len(trimIndent(line))), max(width-MinWrapCols, 0))
	avail := width
	rs, rc := 0, 0  // the row's start: byte, column
	brk, bc := 0, 0 // the row's last break, after its start (brk > rs)
	after := false  // a break may follow the last grapheme
	for i, col := 0, 0; ; {
		if i == len(line) {
			return rows, indent
		}
		g := graphemeAt(line, i)
		next := col + 1
		if len(g) > 1 || g[0] < ' ' || g[0] >= 0x7f {
			next = t.Advance(col, g)
		}
		space := g == " " || g == "\t"
		if i > rs && (after || space) {
			brk, bc = i, col
		}
		if next-rc > avail && i > rs {
			at, atCol := i, col
			switch {
			case space: // a space at the edge hangs there: no row starts with one
				at, atCol = i+len(g), next
			case brk > rs:
				at, atCol = brk, bc
			}
			if at == len(line) {
				return rows, indent // only hanging space was left
			}
			rows = append(rows, Row{at, atCol})
			rs, rc, brk, avail = at, atCol, 0, width-indent
			i, col, after = at, atCol, false // measure the moved text again
			continue
		}
		after = space || breaksAfter(g)
		i, col = i+len(g), next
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
