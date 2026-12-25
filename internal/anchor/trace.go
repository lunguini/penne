package anchor

import (
	"strconv"

	"github.com/lunguini/penne/internal/diff"
)

// How much a Trace holds: the lines on each side of the ones it is of, and
// the most of those themselves. traceRoom is the most lines looked through
// for what they became.
const (
	traceAround = 40
	traceMost   = 200
	traceRoom   = 2000
)

// Trace is some lines with what stood around them at one time, to tell later
// what became of them there: a Place says where they are, and follows what is
// around them, so it cannot. It holds hashes only.
type Trace struct {
	Lines []uint64 `json:"lines,omitempty"` // around and with them
	At    int      `json:"at"`              // where they begin in Lines
	N     int      `json:"n"`
	Top   bool     `json:"top,omitempty"` // Lines begin the text,
	End   bool     `json:"end,omitempty"` // or end it
}

// Fate is what became of the lines a Trace is of.
type Fate uint8

const (
	Untold  Fate = iota // nothing there tells
	Same                // they are there, and what is right beside them
	Beside              // they are there; a line right beside them is another
	Altered             // others are there
	Removed             // they went, and nothing came for them
)

// Trace is n lines at line as they are now (none: the place between two);
// one of too many lines is empty, and tells nothing.
func (t *Text) Trace(line, n int) Trace {
	if n < 0 || n > traceMost || line < 0 || line+n > len(t.hashes) {
		return Trace{}
	}
	from, to := max(line-traceAround, 0), min(line+n+traceAround, len(t.hashes))
	return Trace{Lines: append([]uint64(nil), t.hashes[from:to]...), At: line - from, N: n, Top: from == 0, End: to == len(t.hashes)}
}

// index is where each line is, made the first time Fate asks: a text's
// lines do not change, and Fate is asked of each comment at each refresh.
func (t *Text) index() {
	if t.where != nil {
		return
	}
	t.where = make(map[uint64]lineWhere, len(t.hashes))
	for i, h := range t.hashes {
		w := t.where[h]
		t.where[h] = lineWhere{w.n + 1, i}
	}
}

// Fate is what became in t of the lines tr is of, and where that is.
func (t *Text) Fate(tr Trace) (Fate, Span) {
	if len(tr.Lines) == 0 || tr.N < 0 || tr.At < 0 || tr.At+tr.N > len(tr.Lines) {
		return Untold, Span{State: Gone}
	}
	if len(t.hashes) == 0 {
		if tr.N == 0 {
			return Altered, Span{State: Changed}
		}
		return Removed, Span{State: Gone}
	}
	// Lines there are once in both, the nearest around them in one order,
	// bound where to look.
	t.index()
	once := map[uint64]int{}
	for _, h := range tr.Lines {
		once[h]++
	}
	known := func(i int) (int, bool) {
		h := tr.Lines[i]
		w := t.where[h]
		return w.at, once[h] == 1 && w.n == 1
	}
	from, to, lo, hi, found := 0, len(tr.Lines), 0, len(t.hashes), false
	better := func(f, e, l, h int) {
		if !found || e-f < to-from {
			from, to, lo, hi, found = f, e, l, h, true
		}
	}
	for u := tr.At - 1; u >= -1; u-- {
		ju, ok := -1, tr.Top
		if u >= 0 {
			ju, ok = known(u)
		}
		if !ok {
			continue
		}
		for d := tr.At + tr.N; d <= len(tr.Lines); d++ {
			jd, ok := len(t.hashes), tr.End
			if d < len(tr.Lines) {
				jd, ok = known(d)
			}
			if ok && ju < jd {
				better(max(u, 0), min(d+1, len(tr.Lines)), max(ju, 0), min(jd+1, len(t.hashes)))
				break
			}
		}
	}
	if !found || hi-lo > traceRoom {
		return Untold, Span{State: Gone}
	}
	words := func(hs []uint64) []string {
		out := make([]string, len(hs))
		for i, h := range hs {
			out[i] = strconv.FormatUint(h, 36)
		}
		return out
	}
	ops := diff.Lines(words(tr.Lines[from:to]), words(t.hashes[lo:hi]))
	a0, a1 := tr.At-from, tr.At-from+tr.N
	fate, first, last, kept, came := Same, -1, -1, 0, 0
	for i := 0; i < len(ops); {
		op := ops[i]
		if op.Kind == diff.Equal {
			for k := op.A0; k < op.A1; k++ {
				if k >= a0 && k < a1 {
					j := op.B0 + k - op.A0
					if kept++; first < 0 {
						first = j
					}
					last = j + 1
				}
			}
			if tr.N == 0 && first < 0 && op.A0 <= a0 && a0 <= op.A1 {
				first = op.B0 + a0 - op.A0
				last = first
			}
			i++
			continue
		}
		f, e := diff.Hunk(ops, i)
		i = e
		x0, x1, y0, y1 := ops[f].A0, ops[e-1].A1, ops[f].B0, ops[e-1].B1
		in := x0 < a1 && a0 < x1 || x0 == x1 && a0 < x0 && x0 < a1 || tr.N == 0 && (x0 == x1 && x0 == a0 || x0 < a0 && a0 < x1)
		switch {
		case in:
			if came += y1 - y0; first < 0 || tr.N == 0 {
				first = y0
			}
			fate, last = Altered, y1
		case x1 == a0 || x0 == a1:
			if fate == Same {
				fate = Beside
			}
		}
	}
	if fate == Altered && tr.N > 0 && kept == 0 && came == 0 {
		return Removed, Span{Gone, lo + first, 0}
	}
	if first < 0 {
		return Untold, Span{State: Gone}
	}
	s := Span{Here, lo + first, last - first}
	if fate == Altered {
		s.State = Changed
	}
	return fate, s
}
