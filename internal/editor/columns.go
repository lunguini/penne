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
func (d *docCore) columnsOf(i int, line string) *lineColumns {
	c := d.columns[i]
	switch {
	case c == nil:
		if d.columns == nil || len(d.columns) >= markLines {
			d.columns = map[int]*lineColumns{}
		}
		c = &lineColumns{line: line, tabs: d.tabs, marks: []columnMark{{}}, width: -1}
		d.columns[i] = c
	case c.tabs != d.tabs:
		c.line, c.tabs, c.marks, c.width = line, d.tabs, c.marks[:1], -1
	case c.line != line: // the same string is told by its address
		k := 1
		for ; k < len(c.marks); k++ {
			// Where graphemes part depends on the character after, too.
			from, to := c.marks[k-1].at, c.marks[k].at+utf8.UTFMax
			if to > min(len(line), len(c.line)) || line[from:to] != c.line[from:to] {
				break
			}
			d.measured += to - from
		}
		c.line, c.marks, c.width = line, c.marks[:k], -1
	}
	return c
}

// extend adds marks to c up to byte end or past column dc.
func (d *docCore) extend(c *lineColumns, end, dc int) {
	for {
		last := c.marks[len(c.marks)-1]
		if last.at+markEvery > end || last.col > dc {
			return
		}
		m := c.tabs.walk(c.line, last, last.at+markEvery, math.MaxInt)
		d.measured += m.at - last.at
		c.marks = append(c.marks, m)
	}
}

// DisplayColAt is the display column of byte b of line i (Tabs.DisplayCol),
// for a long line without reading it from its start.
func (d *docCore) DisplayColAt(i, b int) int {
	line := d.text.Line(i)
	if len(line) < LongLine {
		return d.tabs.DisplayCol(line, b)
	}
	b = min(max(b, 0), len(line))
	c := d.columnsOf(i, line)
	d.extend(c, b, math.MaxInt)
	k := sort.Search(len(c.marks), func(k int) bool { return c.marks[k].at > b }) - 1
	m := c.tabs.walk(line[:b], c.marks[k], b, math.MaxInt)
	d.measured += m.at - c.marks[k].at
	if b == len(line) {
		c.width = m.col
	}
	return m.col
}

// ByteAtCol is the byte of line i nearest display column dc without passing
// it (Tabs.ColAt), for a long line without reading it from its start.
func (d *docCore) ByteAtCol(i, dc int) int {
	line := d.text.Line(i)
	if len(line) < LongLine {
		return d.tabs.ColAt(line, dc)
	}
	dc = max(dc, 0)
	c := d.columnsOf(i, line)
	d.extend(c, len(line), dc)
	k := sort.Search(len(c.marks), func(k int) bool { return c.marks[k].col > dc }) - 1
	m := c.tabs.walk(line, c.marks[k], len(line), dc)
	d.measured += m.at - c.marks[k].at
	if m.at == len(line) {
		c.width = m.col
	}
	return m.at
}

// LineWidth is how many columns line i takes. Of a long line, what was not
// measured yet counts a column a byte: exact for plain ASCII, and put right
// once a view gets there.
func (d *docCore) LineWidth(i int) int {
	line := d.text.Line(i)
	if len(line) < LongLine {
		return d.tabs.DisplayCol(line, len(line))
	}
	c := d.columnsOf(i, line)
	if c.width >= 0 {
		return c.width
	}
	last := c.marks[len(c.marks)-1]
	return last.col + len(line) - last.at
}

// Measured is how many bytes of long lines were read to find columns: the
// work a test holds a frame to.
func (d *docCore) Measured() int { return d.measured }
