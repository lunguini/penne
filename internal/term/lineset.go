package term

import (
	"math/bits"
	"slices"
)

// lineSet is a set of history lines (the rows a newline ended), kept as
// bits from base: a transcript copies it a word per 64 lines, where a map
// cost an entry per line.
type lineSet struct {
	base int // the line of bits[0]'s first bit, a multiple of 64
	bits []uint64
}

func (l *lineSet) add(line int) {
	if line < 0 {
		return
	}
	if len(l.bits) == 0 {
		l.base = line &^ 63
	}
	if line < l.base { // before the first word: words in front
		base := line &^ 63
		l.bits = append(make([]uint64, (l.base-base)/64), l.bits...)
		l.base = base
	}
	i := (line - l.base) / 64
	if i >= len(l.bits) {
		l.bits = append(l.bits, make([]uint64, i+1-len(l.bits))...)
	}
	l.bits[i] |= 1 << uint((line-l.base)%64)
}

func (l lineSet) has(line int) bool {
	i := line - l.base
	return i >= 0 && i/64 < len(l.bits) && l.bits[i/64]&(1<<uint(i%64)) != 0
}

// dropBelow takes out the lines before first.
func (l *lineSet) dropBelow(first int) {
	if first <= l.base || len(l.bits) == 0 {
		return
	}
	k := min((first-l.base)/64, len(l.bits))
	l.bits = slices.Delete(l.bits, 0, k)
	l.base += k * 64
	if len(l.bits) > 0 && first > l.base {
		l.bits[0] &^= 1<<uint(first-l.base) - 1
	}
}

func (l *lineSet) reset() { *l = lineSet{} }

func (l lineSet) clone() lineSet { return lineSet{base: l.base, bits: slices.Clone(l.bits)} }

// count is how many lines are in the set.
func (l lineSet) count() int {
	n := 0
	for _, w := range l.bits {
		n += bits.OnesCount64(w)
	}
	return n
}
