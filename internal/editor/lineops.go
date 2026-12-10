package editor

import (
	"slices"
	"sort"
	"strings"

	"github.com/lunguini/penne/internal/buffer"
)

// lineSpan is the block of lines a selection covers, as the line
// operations take it: a selection ending at column 0 of a line reaches only
// the line break before that line, so it does not take it, the way the
// app's selectedLines counts.
func lineSpan(s Sel) (from, to int) {
	f, t := s.Range()
	from, to = f.Line, t.Line
	if from < to && t.Col == 0 {
		to--
	}
	return from, to
}

// firstBlank is the byte column of the first non-blank character of line
// (its end when it is all blank).
func firstBlank(line string) int {
	return len(line) - len(strings.TrimLeft(line, " \t"))
}

// copyAt is text inserted at a position of the text before an edit.
type copyAt struct {
	at   buffer.Pos
	text string
}

// Duplicate copies what each selection covers to right after it: a
// selection's text, else (a plain cursor) its whole line with its line
// break — IntelliJ's ⌘D. The selections stay on the originals (so
// repeating it adds another copy below each time). Returns the Edit.
func (d *View) Duplicate() Edit {
	copies := make([]copyAt, len(d.sels))
	cs := make([]change, len(d.sels))
	copied := map[int]bool{} // lines a caret copies: two carets on one copy it once
	for i, sel := range d.sels {
		from, to := sel.Range()
		switch {
		case sel.Empty() && copied[from.Line]:
			line := d.text.Line(from.Line)
			copies[i] = copyAt{at: buffer.Pos{Line: from.Line, Col: len(line)}}
			cs[i] = change{from: copies[i].at, to: copies[i].at, noop: true}
			continue
		case sel.Empty():
			copied[from.Line] = true
			line := d.text.Line(from.Line)
			// After the whole line, so the copy is a line of its own below.
			copies[i] = copyAt{at: buffer.Pos{Line: from.Line, Col: len(line)}, text: "\n" + line}
		default:
			copies[i] = copyAt{at: to, text: d.text.Slice(from, to)}
		}
		cs[i] = change{from: copies[i].at, to: copies[i].at, s: copies[i].text}
	}
	return d.applyPlaced(cs, groupNone, false, func(before []Sel) []Sel {
		return placeCopies(before, copies)
	})
}

// placeCopies is where the selections end up once each one's copy is
// inserted: a selection stays on its original text, so it moves past the
// copies before it but not past its own. Copies at one position go in
// selection order, so a selection starting there moves past the earlier
// copies while a caret stays before them all.
func placeCopies(sels []Sel, copies []copyAt) []Sel {
	type end struct {
		p     buffer.Pos
		sel   int
		start bool
	}
	ends := make([]end, 0, 2*len(sels))
	for i, s := range sels {
		ends = append(ends, end{p: s.Anchor, sel: i, start: true}, end{p: s.Cursor, sel: i})
	}
	// Bottom-up, as the changes apply: each insertion point is still where
	// it was in the old text when its turn comes.
	order := make([]int, len(copies))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return copies[order[a]].at.Less(copies[order[b]].at) })
	for k := len(order) - 1; k >= 0; k-- {
		j := order[k]
		c := copies[j]
		for e := range ends {
			if ends[e].sel == j {
				continue // a selection does not move past its own copy
			}
			if ends[e].p.Less(c.at) {
				continue
			}
			// A caret stays before the copies at its position; a selection
			// starting there moves past the earlier ones' copies.
			if ends[e].p == c.at && (!ends[e].start || sels[ends[e].sel].Empty()) {
				continue
			}
			ends[e].p = insertedAt(ends[e].p, c.at, c.text)
		}
	}
	out := make([]Sel, len(sels))
	for i := range out {
		out[i].goal = -1
	}
	for _, e := range ends {
		if e.start {
			out[e.sel].Anchor = e.p
		} else {
			out[e.sel].Cursor = e.p
		}
	}
	return out
}

// insertedAt moves p, a position at or after at, past text inserted at at:
// the lines the text adds, and on its line the bytes after at.
func insertedAt(p, at buffer.Pos, s string) buffer.Pos {
	n := strings.Count(s, "\n")
	if p.Line == at.Line {
		if n == 0 {
			p.Col += len(s)
		} else {
			p.Col = len(s[strings.LastIndex(s, "\n")+1:]) + p.Col - at.Col
			p.Line += n
		}
		return p
	}
	p.Line += n
	return p
}

// DeleteLines removes every line a selection touches — the lines a line
// operation takes: a selection ending at column 0 of a line does not take
// that line; one ending mid-line takes it — as one undo step (IntelliJ's
// ⌘⌫). Each caret lands at the first non-blank character of the line that
// took its place (the last line when nothing is below; the one empty line
// when the document had a single line). The primary stays the primary
// selection's. Multi-cursor: every selection's lines go; carets merge when
// they land together.
func (d *View) DeleteLines() Edit {
	oldLines := d.text.Lines()
	last := oldLines - 1
	spans := make([][2]int, len(d.sels))
	deleted := make([]bool, oldLines)
	cs := make([]change, len(d.sels))
	for i, sel := range d.sels {
		from, to := lineSpan(sel)
		spans[i] = [2]int{from, to}
		for l := from; l <= to; l++ {
			deleted[l] = true
		}
	}
	// Selections whose lines meet or overlap delete one run of lines: the
	// first selection of each run removes it, so the line breaks around it
	// are counted once.
	for i := range d.sels {
		from, to := spans[i][0], spans[i][1]
		if i > 0 && from <= spans[i-1][1]+1 {
			cs[i] = change{noop: true}
			continue
		}
		for to < last && deleted[to+1] {
			to++
		}
		switch {
		case to < last: // the line break after the block goes with it
			cs[i] = change{from: buffer.Pos{Line: from}, to: buffer.Pos{Line: to + 1}}
		case from == 0: // the whole document: one empty line stays
			cs[i] = change{from: buffer.Pos{}, to: buffer.Pos{Line: last, Col: len(d.text.Line(last))}}
		default: // nothing below: the line break before the block goes too
			cs[i] = change{
				from: buffer.Pos{Line: from - 1, Col: len(d.text.Line(from - 1))},
				to:   buffer.Pos{Line: last, Col: len(d.text.Line(last))},
			}
		}
		if cs[i].from == cs[i].to && cs[i].s == "" {
			cs[i].noop = true // a document that was one empty line
		}
	}
	return d.applyPlaced(cs, groupNone, false, func(before []Sel) []Sel {
		newLast := d.text.Lines() - 1
		out := make([]Sel, len(before))
		for i := range before {
			// The line that took this block's place is the first one below
			// it that survives, at its index in the text as it is now.
			line := spans[i][1] + 1
			for line < oldLines && deleted[line] {
				line++
			}
			line = min(line-deletedBefore(deleted, line), newLast)
			out[i] = caret(buffer.Pos{Line: line, Col: firstBlank(d.text.Line(line))})
		}
		return out
	})
}

// deletedBefore counts the deleted lines before line.
func deletedBefore(deleted []bool, line int) int {
	n := 0
	for l := 0; l < line && l < len(deleted); l++ {
		if deleted[l] {
			n++
		}
	}
	return n
}

// MoveLines moves the block of lines the selections touch (from the first
// touched line to the last; several carets move one block spanning them) up
// or down by one line, swapping it with the neighbouring line, as
// IntelliJ's ⌥⇧↑/⌥⇧↓ do. The selections move with their text: a caret
// inside the block moves with it, and so does the position after the
// block's last line break, so a selection that runs to the start of the
// neighbouring line stays on the block. At the document's edge nothing
// happens: a zero Edit.
func (d *View) MoveLines(up bool) Edit {
	first, last := -1, -1
	for _, sel := range d.sels {
		from, to := lineSpan(sel)
		if first < 0 || from < first {
			first = from
		}
		last = max(last, to)
	}
	if first < 0 {
		return Edit{}
	}
	if up {
		return d.SwapLines(first, last, first-1)
	}
	return d.SwapLines(first, last, last+1)
}

// SwapLines moves the lines first–last over the lines next to them, as one
// undo step: over other..first-1 when other is above, over last+1..other
// when it is below. The selections move with their text, as MoveLines' do;
// the position after the block's last line break moves with the block. A
// range off the text moves nothing: a zero Edit.
func (d *View) SwapLines(first, last, other int) Edit {
	if other < first {
		return d.SwapBlocks(first, last, other, first-1)
	}
	return d.SwapBlocks(first, last, last+1, other)
}

// SwapBlocks changes the places of the lines first–last and other..otherLast,
// one block wholly above the other, as one undo step: the lines between
// them (the blank lines between two statements) stay where they are. The
// selections move with their text; the position after the first block's
// last line break moves with it. A range off the text, or one not wholly
// above the other, moves nothing: a zero Edit.
func (d *View) SwapBlocks(first, last, other, otherLast int) Edit {
	if first > last || other > otherLast || first < 0 || last >= d.text.Lines() || other < 0 || otherLast >= d.text.Lines() {
		return Edit{}
	}
	if first <= other && other <= last || first <= otherLast && otherLast <= last {
		return Edit{}
	}
	block := d.text.LinesRange(nil, first, last+1)
	lo, hi := first, last
	var lines []string
	delta := 0
	neighbour := d.text.LinesRange(nil, other, otherLast+1)
	switch {
	case otherLast < first: // over the block above; the lines between stay between
		lo = other
		lines = append(append([]string(nil), block...), append(d.text.LinesRange(nil, otherLast+1, first), neighbour...)...)
		delta = other - first
	default:
		hi = otherLast
		lines = append(append([]string(nil), neighbour...), append(d.text.LinesRange(nil, last+1, other), block...)...)
		delta = otherLast - last
	}
	cs := []change{{
		from: buffer.Pos{Line: lo},
		to:   buffer.Pos{Line: hi, Col: len(d.text.Line(hi))},
		s:    strings.Join(lines, "\n"),
	}}
	return d.applyPlaced(cs, groupNone, false, func(before []Sel) []Sel {
		out := make([]Sel, len(before))
		for i, sel := range before {
			out[i] = Sel{
				Anchor: swapPos(sel.Anchor, first, last, other, otherLast, delta),
				Cursor: swapPos(sel.Cursor, first, last, other, otherLast, delta),
				goal:   -1,
			}
		}
		return out
	})
}

// swapPos is where a position of the swapped blocks lands: one of the
// block's lines (or the start of the line after it) moves by delta, and
// the other block's lines take the room the block leaves; the lines
// between stay.
func swapPos(p buffer.Pos, first, last, other, otherLast, delta int) buffer.Pos {
	switch {
	case p.Line >= first && p.Line <= last, p.Line == last+1 && p.Col == 0:
		p.Line += delta
	case p.Line >= other && p.Line <= otherLast:
		if otherLast < first {
			p.Line += last - first + 1
		} else {
			p.Line -= last - first + 1
		}
	}
	return p
}

// SelectAllOccurrences selects every occurrence of the primary selection's
// text (with a plain cursor: the word at the caret, as SelectNextMatch
// does), as IntelliJ's ⌃⌘G does: one selection per occurrence in text
// order, each covering the occurrence, the one covering the primary
// selection (the original) remaining the primary. ok is false when there
// is no word, or every occurrence is already selected; then nothing
// changes. Case-sensitive, a whole-text search including the multi-line
// selection's text.
func (d *View) SelectAllOccurrences() bool {
	p := d.sels[d.primary]
	var from, to buffer.Pos
	if p.Empty() {
		line := d.text.Line(p.Cursor.Line)
		c1, c2 := WordAt(line, p.Cursor.Col)
		if !wordRun(line[c1:c2]) {
			return false
		}
		from, to = buffer.Pos{Line: p.Cursor.Line, Col: c1}, buffer.Pos{Line: p.Cursor.Line, Col: c2}
	} else {
		from, to = p.Range()
	}
	occ := d.occurrences(d.text.Slice(from, to))
	primary := -1
	for i, o := range occ {
		if o[0] == from && o[1] == to {
			primary = i
			break
		}
	}
	if primary < 0 { // a selection not on a match boundary ("aa" in "aaa")
		primary = sort.Search(len(occ), func(i int) bool { return !occ[i][0].Less(from) })
		occ = slices.Insert(occ, primary, [2]buffer.Pos{from, to})
	}
	if len(occ) == len(d.sels) {
		same := true
		for i, o := range occ {
			f, t := d.sels[i].Range()
			if f != o[0] || t != o[1] {
				same = false
				break
			}
		}
		if same {
			return false // every occurrence is already selected
		}
	}
	sels := make([]Sel, len(occ))
	for i, o := range occ {
		sels[i] = Sel{Anchor: o[0], Cursor: o[1], goal: -1}
	}
	d.sels, d.primary, d.group = sels, primary, groupNone
	d.normalize()
	return true
}

// occurrences lists every match of needle in the text, in order, each after
// the one before (so they do not overlap).
func (d *View) occurrences(needle string) [][2]buffer.Pos {
	var out [][2]buffer.Pos
	start := buffer.Pos{}
	for start.Line < d.text.Lines() {
		from, to, ok := d.find(needle, start)
		if !ok || !from.Less(to) {
			break
		}
		out = append(out, [2]buffer.Pos{from, to})
		start = to
	}
	return out
}

// wordRun reports whether s, a run WordAt returned, is a word: a caret on
// punctuation or whitespace has no occurrence to select.
func wordRun(s string) bool {
	gs := graphemes(s)
	return len(gs) > 0 && gs[0].class == classWord
}

// SelectColumns leaves one selection on each line from from.Line to to.Line
// (inclusive, in either order), each between the display columns of from
// and to (tabs and wide characters counted as drawn), each end on a
// grapheme boundary of its line no further right than its column; the
// selection on to.Line is the primary, with its cursor at to: a
// rectangular selection dragged from from to to (IntelliJ's column
// selection).
func (d *View) SelectColumns(from, to buffer.Pos) {
	lo, hi := min(from.Line, to.Line), max(from.Line, to.Line)
	lo, hi = max(lo, 0), min(hi, d.text.Lines()-1)
	if lo > hi {
		return
	}
	dcFrom, dcTo := d.columnOf(from), d.columnOf(to)
	c1, c2 := min(dcFrom, dcTo), max(dcFrom, dcTo)
	sels := make([]Sel, 0, hi-lo+1)
	primary := 0
	for line := lo; line <= hi; line++ {
		text := d.text.Line(line)
		if line == to.Line {
			primary = len(sels)
			sels = append(sels, Sel{
				Anchor: buffer.Pos{Line: line, Col: d.tabs.ColAt(text, dcFrom)},
				Cursor: buffer.Pos{Line: line, Col: d.tabs.ColAt(text, dcTo)},
				goal:   -1,
			})
			continue
		}
		sels = append(sels, Sel{
			Anchor: buffer.Pos{Line: line, Col: d.tabs.ColAt(text, c1)},
			Cursor: buffer.Pos{Line: line, Col: d.tabs.ColAt(text, c2)},
			goal:   -1,
		})
	}
	d.sels, d.primary, d.group = sels, primary, groupNone
	d.normalize()
}

// columnOf is p's display column; a column past its line's end counts one
// cell for each byte beyond it.
func (d *View) columnOf(p buffer.Pos) int {
	line := d.text.Line(p.Line)
	return d.tabs.DisplayCol(line, p.Col) + max(p.Col-len(line), 0)
}
