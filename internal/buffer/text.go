// Package buffer is Penne's text storage: an immutable, persistent sequence
// of lines. Every edit returns a new Text and leaves the old one intact;
// versions share every chunk an edit did not touch, so keeping old versions
// (undo history, the snapshot View reads) costs little.
//
// Lines are stored without their line endings. Positions are (line, byte
// column) pairs; grapheme-aware movement belongs to the editor layer.
package buffer

import (
	"sort"
	"strings"
)

// Chunk sizes, in lines. An edit copies the chunks it touches (at most a
// few hundred lines each) plus the chunk list, so its cost is about
// chunkMax + Lines/chunkTarget pointer copies regardless of file size.
const (
	chunkTarget = 512
	chunkMax    = 1024
	chunkMin    = 128
)

// Pos is a position: a line index and a byte offset within that line.
type Pos struct{ Line, Col int }

// Less reports whether p comes before q.
func (p Pos) Less(q Pos) bool { return p.Line < q.Line || p.Line == q.Line && p.Col < q.Col }

// Text is an immutable sequence of lines. It always has at least one line
// (an empty text is one empty line). The zero Text is empty and valid.
type Text struct {
	chunks [][]string // each non-empty, at most chunkMax lines
	starts []int      // starts[i] = index of chunks[i]'s first line
	lines  int
	bytes  int // sum of line lengths (line endings excluded)

	crlf, final bool
	ends        [][]bool // alternate endings, chunked like lines; nil for uniform text
}

// New returns a Text holding lines (copied). No lines means one empty line.
func New(lines []string) Text {
	return NewFile(lines, false, false, nil)
}

// NewFile records the default ending and any lines using the other ending.
func NewFile(lines []string, crlf, final bool, alternate []bool) Text {
	if len(lines) == 0 {
		lines = []string{""}
	}
	t := Text{crlf: crlf, final: final}
	t.chunks = chunk(append([]string(nil), lines...))
	t.index()
	if len(alternate) > 0 {
		t.ends = splitEndings(append([]bool(nil), alternate...), t.chunks)
	}
	for _, l := range lines {
		t.bytes += len(l)
	}
	return t
}

// FromString splits s on "\n" (a trailing "\r" stays part of its line; the
// caller decides line-ending policy).
func FromString(s string) Text { return New(strings.Split(s, "\n")) }

// Lines is the number of lines (at least 1).
func (t Text) Lines() int {
	if t.lines == 0 {
		return 1
	}
	return t.lines
}

// Len is the number of bytes, line endings excluded.
func (t Text) Len() int { return t.bytes }

// CRLF reports the default ending used for a new line.
func (t Text) CRLF() bool { return t.crlf }

// Line returns line i, or "" when i is out of range.
func (t Text) Line(i int) string {
	if i < 0 || i >= t.lines {
		return ""
	}
	c := sort.Search(len(t.starts), func(k int) bool { return t.starts[k] > i }) - 1
	return t.chunks[c][i-t.starts[c]]
}

// LinesRange appends lines [from, to) to dst, clamped to the text.
func (t Text) LinesRange(dst []string, from, to int) []string {
	from, to = max(from, 0), min(to, t.lines)
	for i := from; i < to; i++ {
		dst = append(dst, t.Line(i))
	}
	return dst
}

// String joins the lines with "\n".
func (t Text) String() string {
	var b strings.Builder
	b.Grow(t.bytes + t.lines)
	for i, c := range t.chunks {
		for j, l := range c {
			if i > 0 || j > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(l)
		}
	}
	return b.String()
}

// FileString joins lines with their original endings where present.
func (t Text) FileString() string {
	var b strings.Builder
	b.Grow(t.bytes + t.lines)
	for i, c := range t.chunks {
		for j, line := range c {
			b.WriteString(line)
			if t.final || t.starts[i]+j+1 < t.lines {
				alternate := t.ends != nil && t.ends[i][j]
				if t.crlf != alternate {
					b.WriteByte('\r')
				}
				b.WriteByte('\n')
			}
		}
	}
	return b.String()
}

// Clamp moves p to the nearest valid position: the line into [0, Lines),
// the column into [0, len(line)].
func (t Text) Clamp(p Pos) Pos {
	p.Line = min(max(p.Line, 0), t.Lines()-1)
	p.Col = min(max(p.Col, 0), len(t.Line(p.Line)))
	return p
}

// Slice returns the text between from and to (clamped and ordered), lines
// joined with "\n".
func (t Text) Slice(from, to Pos) string {
	from, to = t.Clamp(from), t.Clamp(to)
	if to.Less(from) {
		from, to = to, from
	}
	if from.Line == to.Line {
		return t.Line(from.Line)[from.Col:to.Col]
	}
	var b strings.Builder
	b.WriteString(t.Line(from.Line)[from.Col:])
	for i := from.Line + 1; i < to.Line; i++ {
		b.WriteByte('\n')
		b.WriteString(t.Line(i))
	}
	b.WriteByte('\n')
	b.WriteString(t.Line(to.Line)[:to.Col])
	return b.String()
}

// Replace replaces the text between from and to (clamped and ordered) with
// s, which may span lines ("\n"-separated), and returns the new text and
// the position just after the inserted text. Insertion is from == to;
// deletion is s == "".
func (t Text) Replace(from, to Pos, s string) (Text, Pos) {
	if t.lines == 0 {
		t = New(nil)
	}
	from, to = t.Clamp(from), t.Clamp(to)
	if to.Less(from) {
		from, to = to, from
	}
	ins := strings.Split(s, "\n")
	head, tail := t.Line(from.Line)[:from.Col], t.Line(to.Line)[to.Col:]
	end := Pos{Line: from.Line + len(ins) - 1, Col: len(ins[len(ins)-1])}
	if len(ins) == 1 {
		end.Col += len(head)
	}
	ins[0] = head + ins[0]
	ins[len(ins)-1] += tail
	return t.splice(from.Line, to.Line+1, ins), end
}

// splice replaces lines [lo, hi) (lo < hi <= Lines) with repl (non-empty),
// copying only the chunks that hold those lines.
func (t Text) splice(lo, hi int, repl []string) Text {
	a := sort.Search(len(t.starts), func(k int) bool { return t.starts[k] > lo }) - 1
	b := sort.Search(len(t.starts), func(k int) bool { return t.starts[k] >= hi }) // first chunk after the range
	// Absorb a small neighbor so chunks do not fragment under many edits.
	if b < len(t.chunks) && len(t.chunks[b]) < chunkMin {
		b++
	}
	if a > 0 && len(t.chunks[a-1]) < chunkMin {
		a--
	}
	// The affected chunks, flattened: lines [first, last).
	first, last := t.starts[a], t.lines
	if b < len(t.chunks) {
		last = t.starts[b]
	}
	seg := make([]string, 0, last-first-(hi-lo)+len(repl))
	var ends []bool
	if t.ends != nil {
		ends = make([]bool, 0, cap(seg))
	}
	removed, added := 0, 0
	for c := a; c < b; c++ {
		for j, l := range t.chunks[c] {
			i := t.starts[c] + j
			switch {
			case i == lo:
				seg = append(seg, repl...)
				if t.ends != nil {
					// Only the last replacement line retains an existing break.
					c := sort.Search(len(t.starts), func(k int) bool { return t.starts[k] >= hi }) - 1
					ends = ends[:len(ends)+len(repl)]
					ends[len(ends)-1] = t.ends[c][hi-1-t.starts[c]]
				}
				fallthrough
			case i > lo && i < hi:
				removed += len(l)
			default:
				seg = append(seg, l)
				if t.ends != nil {
					ends = append(ends, t.ends[c][j])
				}
			}
		}
	}
	for _, l := range repl {
		added += len(l)
	}
	changed := chunk(seg)
	out := Text{bytes: t.bytes - removed + added, chunks: make([][]string, 0, len(t.chunks)+len(seg)/chunkTarget+1), crlf: t.crlf, final: t.final}
	out.chunks = append(out.chunks, t.chunks[:a]...)
	out.chunks = append(out.chunks, changed...)
	out.chunks = append(out.chunks, t.chunks[b:]...)
	if t.ends != nil {
		out.ends = make([][]bool, 0, len(out.chunks))
		out.ends = append(out.ends, t.ends[:a]...)
		out.ends = append(out.ends, splitEndings(ends, changed)...)
		out.ends = append(out.ends, t.ends[b:]...)
	}
	out.index()
	return out
}

// WithLines is t with lines as its text; lines at its start and end that
// stay keep their endings.
func (t Text) WithLines(lines []string) Text {
	if len(lines) == 0 {
		lines = []string{""}
	}
	n, most := t.Lines(), min(t.Lines(), len(lines))
	a := 0
	for a < most-1 && t.Line(a) == lines[a] {
		a++
	}
	z := 0
	for z < most-1-a && t.Line(n-1-z) == lines[len(lines)-1-z] {
		z++
	}
	return t.splice(a, n-z, lines[a:len(lines)-z])
}

func splitEndings(ends []bool, chunks [][]string) [][]bool {
	out := make([][]bool, 0, len(chunks))
	for _, c := range chunks {
		out = append(out, ends[:len(c):len(c)])
		ends = ends[len(c):]
	}
	return out
}

// chunk splits lines into chunks of about chunkTarget lines, none above
// chunkMax and (when there is more than one) none below chunkMin.
func chunk(lines []string) [][]string {
	if len(lines) == 0 {
		return nil
	}
	n := max((len(lines)+chunkTarget/2)/chunkTarget, 1)
	out := make([][]string, 0, n)
	for i := range n {
		lo, hi := i*len(lines)/n, (i+1)*len(lines)/n
		out = append(out, lines[lo:hi:hi])
	}
	return out
}

func (t *Text) index() {
	t.starts = make([]int, len(t.chunks))
	t.lines = 0
	for i, c := range t.chunks {
		t.starts[i] = t.lines
		t.lines += len(c)
	}
}

// Diff reports how b differs from a by lines: lines [from, aEnd) of a
// became lines [from, bEnd) of b, around the longest common prefix and
// suffix; same is true when the texts are equal. Versions of one text
// share their unchanged chunks, so those are skipped whole and the cost
// follows the change, not the file.
func Diff(a, b Text) (from, aEnd, bEnd int, same bool) {
	al, bl := a.Lines(), b.Lines()
	// Common prefix: shared chunks first, then lines.
	p := 0
	for i := 0; i < len(a.chunks) && i < len(b.chunks) && sameChunk(a.chunks[i], b.chunks[i]); i++ {
		p += len(a.chunks[i])
	}
	for p < al && p < bl && a.Line(p) == b.Line(p) {
		p++
	}
	if p == al && p == bl {
		return 0, 0, 0, true
	}
	// Common suffix, not overlapping the prefix.
	s, limit := 0, min(al, bl)-p
	for i, j := len(a.chunks)-1, len(b.chunks)-1; i >= 0 && j >= 0 && sameChunk(a.chunks[i], b.chunks[j]) && s+len(a.chunks[i]) <= limit; i, j = i-1, j-1 {
		s += len(a.chunks[i])
	}
	for s < limit && a.Line(al-1-s) == b.Line(bl-1-s) {
		s++
	}
	return p, al - s, bl - s, false
}

// sameChunk reports two chunks that are one shared slice.
func sameChunk(x, y []string) bool { return len(x) == len(y) && len(x) > 0 && &x[0] == &y[0] }

// Final reports whether the last line ends with a line break.
func (t Text) Final() bool { return t.final }

// WithFinal is t with its last line ending in a line break (final) or not.
func (t Text) WithFinal(final bool) Text {
	t.final = final
	return t
}

// AlternateEndings lists the lines whose ending differs from the first's
// (nil when they are uniform), as a file read has them.
func (t Text) AlternateEndings() []bool {
	if t.ends == nil {
		return nil
	}
	var out []bool
	for _, c := range t.ends {
		out = append(out, c...)
	}
	return out
}
