// Package diff compares texts line by line: the L0 layer of review, and
// the source of truth the richer layers refine.
//
// Lines is a histogram diff (the algorithm of git's --histogram): it
// anchors on the rarest lines the two sides share, so changes read the way
// a person made them — a new function is one insertion, not braces matched
// across two functions. Regions with no rare line fall back to Myers.
package diff

import "slices"

// Kind is what an Op does.
type Kind uint8

const (
	Equal  Kind = iota // A[A0:A1] and B[B0:B1] are the same lines
	Delete             // A[A0:A1] is gone (B0 == B1)
	Insert             // B[B0:B1] is new (A0 == A1)
)

// Op is one step of an edit script. A script's ops are contiguous and in
// order, cover both sides exactly, never repeat a kind back to back, and
// put a change's Delete before its Insert.
type Op struct {
	Kind           Kind
	A0, A1, B0, B1 int
}

// maxChain is how often a line may occur in a region and still anchor it;
// commoner lines (blank lines, braces) only match inside anchored regions.
const maxChain = 64

// maxD caps the Myers fallback's edit distance (its memory grows with the
// square); a region that needs more is reported as replaced whole.
const maxD = 1024

// Lines diffs a against b.
func Lines(a, b []string) []Op {
	ids := make(map[string]int32, len(a))
	intern := func(ls []string) []int32 {
		out := make([]int32, len(ls))
		for i, l := range ls {
			id, ok := ids[l]
			if !ok {
				id = int32(len(ids))
				ids[l] = id
			}
			out[i] = id
		}
		return out
	}
	d := differ{a: intern(a), b: intern(b)}
	d.diff(0, len(a), 0, len(b))
	return d.script()
}

// differ collects the matching blocks of a and b (interned lines), in
// order; the script is the gaps between them.
type differ struct {
	a, b    []int32
	matches []block
}

type block struct{ a, b, n int }

func (d *differ) match(a, b, n int) {
	if n == 0 {
		return
	}
	if k := len(d.matches) - 1; k >= 0 {
		if m := &d.matches[k]; m.a+m.n == a && m.b+m.n == b {
			m.n += n
			return
		}
	}
	d.matches = append(d.matches, block{a, b, n})
}

func (d *differ) diff(aLo, aHi, bLo, bHi int) {
	p := 0
	for aLo+p < aHi && bLo+p < bHi && d.a[aLo+p] == d.b[bLo+p] {
		p++
	}
	d.match(aLo, bLo, p)
	aLo, bLo = aLo+p, bLo+p
	s := 0
	for aLo < aHi-s && bLo < bHi-s && d.a[aHi-1-s] == d.b[bHi-1-s] {
		s++
	}
	aHi, bHi = aHi-s, bHi-s
	if aLo < aHi && bLo < bHi {
		if ra, rb, n, ok := d.anchor(aLo, aHi, bLo, bHi); ok {
			d.diff(aLo, ra, bLo, rb)
			d.match(ra, rb, n)
			d.diff(ra+n, aHi, rb+n, bHi)
		} else {
			d.myers(aLo, aHi, bLo, bHi)
		}
	}
	d.match(aHi, bHi, s)
}

// anchor finds the matching region to split on: the one through the line
// that is rarest in a's region, longest on a tie.
func (d *differ) anchor(aLo, aHi, bLo, bHi int) (ra, rb, rn int, ok bool) {
	at := map[int32][]int{}
	for i := aLo; i < aHi; i++ {
		at[d.a[i]] = append(at[d.a[i]], i)
	}
	best := maxChain + 1
	for bi := bLo; bi < bHi; {
		next := bi + 1
		occ := at[d.b[bi]]
		if c := len(occ); c > 0 && c <= best {
			for _, ai := range occ {
				as, bs := ai, bi
				for as > aLo && bs > bLo && d.a[as-1] == d.b[bs-1] {
					as, bs = as-1, bs-1
				}
				ae, be := ai+1, bi+1
				for ae < aHi && be < bHi && d.a[ae] == d.b[be] {
					ae, be = ae+1, be+1
				}
				next = max(next, be)
				if c < best || ae-as > rn {
					ra, rb, rn, best, ok = as, bs, ae-as, c, true
				}
			}
		}
		bi = next
	}
	return ra, rb, rn, ok
}

// myers diffs a region with no rare line by Myers' O(ND) algorithm,
// keeping each round's frontier to trace the path back.
func (d *differ) myers(aLo, aHi, bLo, bHi int) {
	x, y := d.a[aLo:aHi], d.b[bLo:bHi]
	n, m := len(x), len(y)
	limit := min(n+m, maxD)
	off := limit + 1
	v := make([]int32, 2*limit+3)
	var trace [][]int32 // trace[D] is v's band -(D-1)..D-1 as round D began
	for D := 0; D <= limit; D++ {
		if D > 0 {
			trace = append(trace, slices.Clone(v[off-D+1:off+D]))
		} else {
			trace = append(trace, nil)
		}
		for k := -D; k <= D; k += 2 {
			var xx int
			if k == -D || k != D && v[off+k-1] < v[off+k+1] {
				xx = int(v[off+k+1])
			} else {
				xx = int(v[off+k-1]) + 1
			}
			yy := xx - k
			for xx < n && yy < m && x[xx] == y[yy] {
				xx, yy = xx+1, yy+1
			}
			v[off+k] = int32(xx)
			if xx >= n && yy >= m {
				d.trace(trace, D, n, m, aLo, bLo)
				return
			}
		}
	}
	// Too far apart for the fallback: the region is replaced whole.
}

func (d *differ) trace(trace [][]int32, D, x, y, aLo, bLo int) {
	var rev []block
	for ; D > 0; D-- {
		band := trace[D]
		get := func(k int) int { return int(band[k+D-1]) }
		k := x - y
		pk := k - 1
		if k == -D || k != D && get(k-1) < get(k+1) {
			pk = k + 1
		}
		px := get(pk)
		py := px - pk
		// The snake after this round's step starts one step from (px, py):
		// down when it came from diagonal k+1, right from k-1.
		mx, my := px+1, py
		if pk == k+1 {
			mx, my = px, py+1
		}
		if n := x - mx; n > 0 {
			rev = append(rev, block{aLo + mx, bLo + my, n})
		}
		x, y = px, py
	}
	if x > 0 { // round 0's snake from the origin
		rev = append(rev, block{aLo, bLo, x})
	}
	for i := len(rev) - 1; i >= 0; i-- {
		d.match(rev[i].a, rev[i].b, rev[i].n)
	}
}

// script turns the matching blocks into ops: each gap between them is a
// Delete then an Insert.
func (d *differ) script() []Op {
	var ops []Op
	ai, bi := 0, 0
	gap := func(a, b int) {
		if a > ai {
			ops = append(ops, Op{Delete, ai, a, bi, bi})
		}
		if b > bi {
			ops = append(ops, Op{Insert, a, a, bi, b})
		}
	}
	for _, m := range d.matches {
		gap(m.a, m.b)
		ops = append(ops, Op{Equal, m.a, m.a + m.n, m.b, m.b + m.n})
		ai, bi = m.a+m.n, m.b+m.n
	}
	gap(len(d.a), len(d.b))
	return d.slide(ops)
}

// slide moves each pure insertion or deletion (one between unchanged
// runs) as far down as the same lines allow, as git does: of the equally
// short scripts, the one that inserts ", c" after "b" rather than "b, "
// before it.
func (d *differ) slide(ops []Op) []Op {
	for i := 1; i+1 < len(ops); i++ {
		prev, op, next := &ops[i-1], &ops[i], &ops[i+1]
		if prev.Kind != Equal || next.Kind != Equal {
			continue
		}
		last := i+2 == len(ops)
		// Emptying the run below would join this op to the next change,
		// so it stops short of that unless the run ends the script.
		for next.A1-next.A0 > 1 || last && next.A0 < next.A1 {
			switch {
			case op.Kind == Insert && d.b[op.B0] == d.b[op.B1]:
				op.B0, op.B1 = op.B0+1, op.B1+1
				op.A0, op.A1 = op.A0+1, op.A1+1
			case op.Kind == Delete && d.a[op.A0] == d.a[op.A1]:
				op.A0, op.A1 = op.A0+1, op.A1+1
				op.B0, op.B1 = op.B0+1, op.B1+1
			default:
				goto done
			}
			prev.A1, prev.B1 = prev.A1+1, prev.B1+1
			next.A0, next.B0 = next.A0+1, next.B0+1
		}
	done:
	}
	out := ops[:0]
	for _, op := range ops {
		if op.A0 == op.A1 && op.B0 == op.B1 {
			continue
		}
		if n := len(out); n > 0 && out[n-1].Kind == op.Kind {
			out[n-1].A1, out[n-1].B1 = op.A1, op.B1
			continue
		}
		out = append(out, op)
	}
	return out
}
