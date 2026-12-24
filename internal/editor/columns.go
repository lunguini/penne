package editor

import (
	"math"
	"sort"
	"unicode/utf8"
)

// LongLine is the bytes from which a line's columns are found from kept
// marks, not from its start: minified code, a data dump.
const LongLine = 2048

const (
	markEvery = 1024 // the bytes between two marks
	markLines = 512  // the long lines whose marks are kept
)

// columnMark is a place in a line between two graphemes: its byte and its
// display column.
type columnMark struct{ at, col int }

// lineColumns is a long line's marks, from its start as far as was asked.
type lineColumns struct {
	line  string
	tabs  Tabs
	marks []columnMark
	width int // the whole line's, once it was measured to its end (-1)
}

// Columns is the kept marks of long lines by their place in a text: a
// document's (Doc.DisplayColAt, ByteAtCol, LineWidth), a diff side's, a
// merge's. Each mark is checked against its line's text, so one is never
// read for another line. The zero value is ready.
type Columns struct {
	lines    map[int]*lineColumns
	measured int
}

// walk goes through line's graphemes from m to byte end, stopping before
// one that would pass column dc.
func (t Tabs) walk(line string, m columnMark, end, dc int) columnMark {
	for m.at < end {
		g := graphemeAt(line, m.at)
		next := m.col + 1
		if len(g) > 1 || g[0] < ' ' || g[0] >= 0x7f {
			next = t.Advance(m.col, g)
		}
		if next > dc {
			break
		}
		m = columnMark{m.at + len(g), next}
	}
	return m
}

// columnsOf is the marks of long line i, whose text is line. After an edit
// those before it stand, so typing measures nothing again but what is asked
// past it.
func (c *Columns) columnsOf(tabs Tabs, i int, line string) *lineColumns {
	lc := c.lines[i]
	switch {
	case lc == nil:
		if c.lines == nil || len(c.lines) >= markLines {
			c.lines = map[int]*lineColumns{}
		}
		lc = &lineColumns{line: line, tabs: tabs, marks: []columnMark{{}}, width: -1}
		c.lines[i] = lc
	case lc.tabs != tabs:
		lc.line, lc.tabs, lc.marks, lc.width = line, tabs, lc.marks[:1], -1
	case lc.line != line: // the same string is told by its address
		k := 1
		for ; k < len(lc.marks); k++ {
			// Where graphemes part depends on the character after, too.
			from, to := lc.marks[k-1].at, lc.marks[k].at+utf8.UTFMax
			if to > min(len(line), len(lc.line)) || line[from:to] != lc.line[from:to] {
				break
			}
			c.measured += to - from
		}
		lc.line, lc.marks, lc.width = line, lc.marks[:k], -1
	}
	return lc
}

// extend adds marks to lc up to byte end or past column dc.
func (c *Columns) extend(lc *lineColumns, end, dc int) {
	for {
		last := lc.marks[len(lc.marks)-1]
		if last.at+markEvery > end || last.col > dc {
			return
		}
		m := lc.tabs.walk(lc.line, last, last.at+markEvery, math.MaxInt)
		c.measured += m.at - last.at
		lc.marks = append(lc.marks, m)
	}
}

// DisplayColAt is the display column of byte b of line i (Tabs.DisplayCol),
// for a long line without reading it from its start. line is line i's text.
func (c *Columns) DisplayColAt(tabs Tabs, i int, line string, b int) int {
	if len(line) < LongLine {
		return tabs.DisplayCol(line, b)
	}
	b = min(max(b, 0), len(line))
	lc := c.columnsOf(tabs, i, line)
	c.extend(lc, b, math.MaxInt)
	k := sort.Search(len(lc.marks), func(k int) bool { return lc.marks[k].at > b }) - 1
	m := lc.tabs.walk(line[:b], lc.marks[k], b, math.MaxInt)
	c.measured += m.at - lc.marks[k].at
	if b == len(line) {
		lc.width = m.col
	}
	return m.col
}

// ByteAtCol is the byte of line i nearest display column dc without passing
// it (Tabs.ColAt), for a long line without reading it from its start. line
// is line i's text.
func (c *Columns) ByteAtCol(tabs Tabs, i int, line string, dc int) int {
	if len(line) < LongLine {
		return tabs.ColAt(line, dc)
	}
	dc = max(dc, 0)
	lc := c.columnsOf(tabs, i, line)
	c.extend(lc, len(line), dc)
	k := sort.Search(len(lc.marks), func(k int) bool { return lc.marks[k].col > dc }) - 1
	m := lc.tabs.walk(line, lc.marks[k], len(line), dc)
	c.measured += m.at - lc.marks[k].at
	if m.at == len(line) {
		lc.width = m.col
	}
	return m.at
}

// Width is how many columns line i takes (a document's LineWidth). Of a long
// line, what was not measured yet counts a column a byte: exact for plain
// ASCII, and put right once a view gets there.
func (c *Columns) Width(tabs Tabs, i int, line string) int {
	if len(line) < LongLine {
		return tabs.DisplayCol(line, len(line))
	}
	lc := c.columnsOf(tabs, i, line)
	if lc.width >= 0 {
		return lc.width
	}
	last := lc.marks[len(lc.marks)-1]
	return last.col + len(line) - last.at
}

// Part is the part of line i to draw from display column left over cols
// cells: bytes from to to, the first at display column col. A short line is
// all of it, from 0.
func (c *Columns) Part(tabs Tabs, i int, line string, left, cols int) (from, to, col int) {
	if len(line) < LongLine {
		return 0, len(line), 0
	}
	from = c.ByteAtCol(tabs, i, line, left)
	return from, c.ByteAtCol(tabs, i, line, left+cols), c.DisplayColAt(tabs, i, line, from)
}

// Measured is how many bytes of long lines were read to find columns: the
// work a test holds a frame to.
func (c *Columns) Measured() int { return c.measured }

// DisplayColAt is the display column of byte b of line i, for a long line
// without reading it from its start (Columns.DisplayColAt).
func (d *docCore) DisplayColAt(i, b int) int {
	return d.columns.DisplayColAt(d.tabs, i, d.text.Line(i), b)
}

// ByteAtCol is the byte of line i nearest display column dc without passing
// it, for a long line without reading it from its start.
func (d *docCore) ByteAtCol(i, dc int) int {
	return d.columns.ByteAtCol(d.tabs, i, d.text.Line(i), dc)
}

// LineWidth is how many columns line i takes (Columns.Width).
func (d *docCore) LineWidth(i int) int {
	return d.columns.Width(d.tabs, i, d.text.Line(i))
}

// Part is the part of line i to draw from display column left over cols
// cells (Columns.Part).
func (d *docCore) Part(i, left, cols int) (from, to, col int) {
	return d.columns.Part(d.tabs, i, d.text.Line(i), left, cols)
}

// Measured is how many bytes of long lines were read to find columns: the
// work a test holds a frame to.
func (d *docCore) Measured() int { return d.columns.Measured() }
