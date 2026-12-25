// Package anchor keeps a place in a text that others go on changing: some
// lines, found again by what they say and what is around them, never by
// their number alone. When it cannot tell which lines they are, it says so.
package anchor

import (
	"hash/fnv"
	"strings"
)

// around is how many lines on each side tell lines alike apart.
const around = 3

// shortText is how many characters lines need to be known by themselves,
// with nothing around them the same.
const shortText = 12

// Place is N lines at Line of a text (from 0), with what finds them again.
// It holds hashes only, so it is small however long the lines are.
type Place struct {
	Line int    `json:"line"`
	N    int    `json:"n"`
	Rest int    `json:"rest,omitempty"` // how many lines follow them
	Sum  uint64 `json:"sum"`
	// Above and Below are all the text before and after them: while either
	// is as it was, the place is certain.
	Above uint64 `json:"above,omitempty"`
	Below uint64 `json:"below,omitempty"`
	// Before and After are the nearest lines around them, nearest first.
	Before [around]uint64 `json:"before"`
	After  [around]uint64 `json:"after"`
	// Rival is how many of those the most similar other place with the same
	// lines had too (-1: no other had the lines): evidence no better than
	// that does not tell the two apart.
	Rival int  `json:"rival"`
	Short bool `json:"short,omitempty"`
	// BeforeOnly and AfterOnly: no other lines had the same before or after
	// them, so those neighbours alone say where it was.
	BeforeOnly bool `json:"beforeOnly,omitempty"`
	AfterOnly  bool `json:"afterOnly,omitempty"`
}

// State is what became of a place.
type State uint8

const (
	Here    State = iota // the lines are there, at Span
	Changed              // other lines stand between the same neighbours, at Span
	Gone                 // neither is found; Span.Line is where they were, about
)

// Span is where a place is now.
type Span struct {
	State State `json:"state,omitempty"`
	Line  int   `json:"line"`
	N     int   `json:"n"`
}

// Text is a text read to find places in.
type Text struct {
	lines  []string
	hashes []uint64
	sums   []uint64 // sums[i] is the rolling hash of the first i lines
	where  map[uint64]lineWhere
}

// lineWhere is where a line's hash is in a Text: how many times, and where
// the last of them is (the one there is, when n is 1).
type lineWhere struct {
	n, at int
}

// Lines are the text's lines from to to.
func (t *Text) Lines(from, to int) []string { return t.lines[from:to] }

const base = 0x9E3779B97F4A7C15 // odd: a line's weight never vanishes

// Read reads lines, which must not change after.
func Read(lines []string) *Text {
	t := &Text{lines: lines, hashes: make([]uint64, len(lines)), sums: make([]uint64, len(lines)+1)}
	h := fnv.New64a()
	for i, l := range lines {
		h.Reset()
		_, _ = h.Write([]byte(l))
		t.hashes[i] = h.Sum64() | 1 // never edge
		t.sums[i+1] = t.sums[i]*base + t.hashes[i]
	}
	return t
}

func pow(n int) uint64 {
	out, b := uint64(1), uint64(base)
	for ; n > 0; n >>= 1 {
		if n&1 == 1 {
			out *= b
		}
		b *= b
	}
	return out
}

// sum is the hash of lines from to to; weight is pow(to-from).
func (t *Text) sum(from, to int, weight uint64) uint64 { return t.sums[to] - t.sums[from]*weight }

// line is line i's hash, edge past either end.
func (t *Text) line(i int) uint64 {
	const edge = 2
	if i < 0 || i >= len(t.hashes) {
		return edge
	}
	return t.hashes[i]
}

// At is the place of n lines at line.
func (t *Text) At(line, n int) Place {
	line = min(max(line, 0), len(t.lines))
	n = min(max(n, 0), len(t.lines)-line)
	end := line + n
	p := Place{Line: line, N: n, Rest: len(t.lines) - end, Sum: t.sum(line, end, pow(n)), Above: t.sums[line], Rival: -1}
	p.Below = t.sum(end, len(t.lines), pow(p.Rest))
	for i := range around {
		p.Before[i], p.After[i] = t.line(line-1-i), t.line(end+i)
	}
	letters := 0
	for _, l := range t.lines[line:end] {
		if letters += len(strings.TrimSpace(l)); letters >= shortText {
			break
		}
	}
	p.Short = letters < shortText
	t.same(p, func(at int) {
		if at != line {
			p.Rival = max(p.Rival, t.alike(p, at))
		}
	})
	_, p.BeforeOnly = t.only(p.Before, -1)
	_, p.AfterOnly = t.only(p.After, 1)
	return p
}

// same calls f for each line p's lines are found at.
func (t *Text) same(p Place, f func(at int)) {
	weight := pow(p.N)
	for at := 0; p.N > 0 && at+p.N <= len(t.lines); at++ {
		if t.sum(at, at+p.N, weight) == p.Sum {
			f(at)
		}
	}
}

// alike counts the lines around p that are around the lines at at too.
func (t *Text) alike(p Place, at int) int {
	n := 0
	for i := 0; i < around && t.line(at-1-i) == p.Before[i]; i++ {
		n++
	}
	for i := 0; i < around && t.line(at+p.N+i) == p.After[i]; i++ {
		n++
	}
	return n
}

// Find is where p is in t, and the place to look for from now on: the lines
// as they are around it here when it was found, else p.
func (t *Text) Find(p Place) (Span, Place) {
	n, weight := len(t.lines), pow(p.N)
	// near follows small steps on both sides: what is around the lines now
	// is what they are found by next.
	near := func(at int) (Span, Place) {
		q := p
		q.Line, q.Rest, q.Above = at, n-at-p.N, t.sums[at]
		q.Below = t.sum(at+p.N, n, pow(q.Rest))
		changed := false
		for i := range around {
			before, after := t.line(at-1-i), t.line(at+p.N+i)
			changed = changed || before != q.Before[i] || after != q.After[i]
			q.Before[i], q.After[i] = before, after
		}
		if changed {
			q = t.At(at, p.N)
		}
		return Span{Here, at, p.N}, q
	}
	above := p.Line <= n && t.sums[p.Line] == p.Above
	end := n - p.Rest
	below := end >= 0 && t.sum(end, n, pow(p.Rest)) == p.Below
	if above && p.Line+p.N <= n && t.sum(p.Line, p.Line+p.N, weight) == p.Sum {
		return near(p.Line)
	}
	if at := end - p.N; below && at >= 0 && t.sum(at, end, weight) == p.Sum {
		return near(at)
	}
	best, second, at := -1, -1, 0
	t.same(p, func(i int) {
		if a := t.alike(p, i); a > best {
			best, second, at = a, best, i
		} else {
			second = max(second, a)
		}
	})
	if best > second && best > p.Rival && (best > 0 || !p.Short) {
		return near(at)
	}
	// The lines are not there: what stands between their neighbours is.
	from, fromOK := p.Line, above
	if !above {
		from, fromOK = t.only(p.Before, -1)
		fromOK = fromOK && p.BeforeOnly
	}
	to, toOK := end, below
	if !below {
		to, toOK = t.only(p.After, 1)
		toOK = toOK && p.AfterOnly
	}
	switch {
	case fromOK && toOK && to > from:
		return Span{Changed, from, to - from}, p
	case fromOK:
		return Span{Gone, from, 0}, p
	case toOK:
		return Span{Gone, to, 0}, p
	}
	return Span{Gone, min(p.Line, n), 0}, p
}

// only is the one position of t whose lines on side d (-1 before it, 1
// after) are lines; ok is false when there is none, or another.
func (t *Text) only(lines [around]uint64, d int) (at int, ok bool) {
	for i := 0; i <= len(t.lines); i++ {
		match := true
		for k := 0; k < around && match; k++ {
			j := i + k
			if d < 0 {
				j = i - 1 - k
			}
			match = t.line(j) == lines[k]
		}
		if !match {
			continue
		}
		if ok {
			return 0, false
		}
		at, ok = i, true
	}
	return at, ok
}
