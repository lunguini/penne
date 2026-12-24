// Package diff compares texts line by line: the L0 layer of review, and
// the source of truth the richer layers refine.
//
// Lines is a histogram diff (the algorithm of git's --histogram): it
// anchors on the rarest lines the two sides share, so changes read the way
// a person made them — a new function is one insertion, not braces matched
// across two functions. Regions with no rare line fall back to Myers.
package diff

import (
	"context"
	"sort"
)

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

// maxD caps the Myers fallback's edit distance.
const maxD = 1024

// Lines diffs a against b.
func Lines(a, b []string) []Op {
	return LinesContext(context.Background(), a, b)
}

// LinesContext diffs a against b, returning nil when ctx is canceled.
func LinesContext(ctx context.Context, a, b []string) []Op {
	if ctx.Err() != nil {
		return nil
	}
	ids := make(map[string]int32, len(a))
	intern := func(ls []string) []int32 {
		out := make([]int32, len(ls))
		for i, l := range ls {
			if i%256 == 0 && ctx.Err() != nil {
				return nil
			}
			id, ok := ids[l]
			if !ok {
				id = int32(len(ids))
				ids[l] = id
			}
			out[i] = id
		}
		return out
	}
	d := differ{ctx: ctx, a: intern(a), b: intern(b)}
	if ctx.Err() != nil {
		return nil
	}
	d.anchorWork = workBudget(len(a)+len(b), 128)
	d.diff(0, len(a), 0, len(b), 0)
	if ctx.Err() != nil {
		return nil
	}
	ops := d.script()
	if ctx.Err() != nil {
		return nil
	}
	return ops
}

// Limit both passes: wide or skewed searches can replace the remaining gap.
func workBudget(lines, perLine int) int {
	const maxWork = 8_000_000
	return max(4096, min(lines, maxWork/perLine)*perLine)
}

// differ collects the matching blocks of a and b (interned lines), in
// order; the script is the gaps between them.
type differ struct {
	ctx        context.Context
	a, b       []int32
	matches    []block
	positions  map[int32][]int
	anchorWork int
	myersWork  int
	frontiers  [2][]int
}

type block struct{ a, b, n int }

func (d *differ) spend(budget *int) bool {
	*budget -= 1
	return *budget >= 0 && (*budget%256 != 0 || !d.canceled())
}

func (d *differ) canceled() bool { return d.ctx != nil && d.ctx.Err() != nil }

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

func (d *differ) trim(aLo, aHi, bLo, bHi int) (prefix, suffix int) {
	for aLo+prefix < aHi && bLo+prefix < bHi && d.a[aLo+prefix] == d.b[bLo+prefix] {
		if prefix%256 == 0 && d.canceled() {
			return 0, 0
		}
		prefix++
	}
	for aLo+prefix < aHi-suffix && bLo+prefix < bHi-suffix && d.a[aHi-1-suffix] == d.b[bHi-1-suffix] {
		if suffix%256 == 0 && d.canceled() {
			return 0, 0
		}
		suffix++
	}
	return prefix, suffix
}

func (d *differ) diff(aLo, aHi, bLo, bHi, depth int) {
	if d.canceled() {
		return
	}
	p, s := d.trim(aLo, aHi, bLo, bHi)
	d.match(aLo, bLo, p)
	aLo, bLo, aHi, bHi = aLo+p, bLo+p, aHi-s, bHi-s
	if aLo < aHi && bLo < bHi {
		if depth < 32 && d.anchorWork > 0 {
			if ra, rb, n, ok := d.anchor(aLo, aHi, bLo, bHi); ok {
				d.diff(aLo, ra, bLo, rb, depth+1)
				d.match(ra, rb, n)
				d.diff(ra+n, aHi, rb+n, bHi, depth+1)
				d.match(aHi, bHi, s)
				return
			}
		}
		d.myers(aLo, aHi, bLo, bHi)
	}
	d.match(aHi, bHi, s)
}

// anchor finds the matching region with the line that is rarest in a's
// region, wherever in it that is, longest on a tie: rated by its first line, a
// long one that begins with a blank line would lose to a stray match. For large
// ties, prefer a balanced split.
func (d *differ) anchor(aLo, aHi, bLo, bHi int) (ra, rb, rn int, ok bool) {
	if d.positions == nil {
		d.positions = make(map[int32][]int, aHi-aLo)
		for i := aLo; i < aHi; i++ {
			if !d.spend(&d.anchorWork) {
				return 0, 0, 0, false
			}
			d.positions[d.a[i]] = append(d.positions[d.a[i]], i)
		}
	}
	within := func(line int32) []int { // where a's region has it
		occ := d.positions[line]
		occ = occ[sort.SearchInts(occ, aLo):]
		return occ[:sort.SearchInts(occ, aHi)]
	}
	best, balance := maxChain, 0
	large := aHi-aLo+bHi-bLo >= 256
	for bi := bLo; bi < bHi; {
		if !d.spend(&d.anchorWork) {
			return 0, 0, 0, false
		}
		next := bi + 1
		if occ := within(d.b[bi]); len(occ) > 0 && len(occ) <= best {
			for _, ai := range occ {
				c := len(occ)
				if !d.spend(&d.anchorWork) {
					return 0, 0, 0, false
				}
				as, bs := ai, bi
				for as > aLo && bs > bLo && d.a[as-1] == d.b[bs-1] {
					if !d.spend(&d.anchorWork) {
						return 0, 0, 0, false
					}
					as, bs = as-1, bs-1
					if c > 1 {
						c = min(c, len(within(d.a[as])))
					}
				}
				ae, be := ai+1, bi+1
				for ae < aHi && be < bHi && d.a[ae] == d.b[be] {
					if !d.spend(&d.anchorWork) {
						return 0, 0, 0, false
					}
					if c > 1 {
						c = min(c, len(within(d.a[ae])))
					}
					ae, be = ae+1, be+1
				}
				next = max(next, be)
				n := ae - as
				side := max(as-aLo+bs-bLo, aHi-ae+bHi-be)
				if !ok || c < best || n > rn || large && n == rn && side < balance {
					ra, rb, rn, best, balance, ok = as, bs, n, c, side, true
				}
			}
		}
		bi = next
	}
	return ra, rb, rn, ok
}

// myers bisects a shortest edit path at the overlap of two search
// frontiers. The recursive halves reuse this storage.
func (d *differ) myers(aLo, aHi, bLo, bHi int) {
	if aLo == aHi || bLo == bHi || d.canceled() {
		return
	}
	p, s := d.trim(aLo, aHi, bLo, bHi)
	d.match(aLo, bLo, p)
	aLo, bLo, aHi, bHi = aLo+p, bLo+p, aHi-s, bHi-s
	if aLo < aHi && bLo < bHi {
		if d.frontiers[0] == nil {
			d.frontiers = [2][]int{make([]int, maxD+3), make([]int, maxD+3)}
			d.myersWork = workBudget(len(d.a)+len(d.b), 32)
		}
		x, y, ok := d.bisect(d.a[aLo:aHi], d.b[bLo:bHi])
		if ok {
			d.myers(aLo, aLo+x, bLo, bLo+y)
			d.myers(aLo+x, aHi, bLo+y, bHi)
		}
	}
	d.match(aHi, bHi, s)
}

// bisect finds an interior point on a shortest edit path. A region that
// exceeds either budget stays a single replacement.
func (d *differ) bisect(a, b []int32) (int, int, bool) {
	const off = maxD/2 + 1
	n, m := len(a), len(b)
	delta := n - m
	if delta > maxD || delta < -maxD {
		return 0, 0, false
	}
	for _, v := range d.frontiers {
		v[off+1] = 0
	}
	for depth := 0; depth <= min(maxD/2, (n+m)/2); depth++ {
		for side, v := range d.frontiers {
			other := d.frontiers[1-side]
			otherDepth := depth - (1 - side)
			check := otherDepth >= 0 && (delta&1) == (side^1)
			for k := -depth; k <= depth; k += 2 {
				if !d.spend(&d.myersWork) {
					return 0, 0, false
				}
				at := off + k
				x := v[at-1] + 1
				if k == -depth || k != depth && v[at-1] < v[at+1] {
					x = v[at+1]
				}
				y := x - k
				for x < n && y < m {
					i, j := x, y
					if side == 1 {
						i, j = n-1-x, m-1-y
					}
					if a[i] != b[j] {
						break
					}
					if !d.spend(&d.myersWork) {
						return 0, 0, false
					}
					x, y = x+1, y+1
				}
				v[at] = x
				diag := delta - k
				if !check || diag < -otherDepth || diag > otherDepth || x > n || y > m {
					continue
				}
				ox := other[off+diag]
				oy := ox - diag
				if ox > n || oy > m || x+ox < n {
					continue
				}
				if side == 1 {
					x, y = ox, oy
				}
				if x != 0 || y != 0 {
					if x != n || y != m {
						return x, y, true
					}
				}
			}
		}
	}
	return 0, 0, false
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
	for i, m := range d.matches {
		if i%256 == 0 && d.canceled() {
			return nil
		}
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
		if i%256 == 0 && d.canceled() {
			return nil
		}
		prev, op, next := &ops[i-1], &ops[i], &ops[i+1]
		if prev.Kind != Equal || next.Kind != Equal {
			continue
		}
		last := i+2 == len(ops)
		// Emptying the run below would join this op to the next change,
		// so it stops short of that unless the run ends the script.
		for n := 0; next.A1-next.A0 > 1 || last && next.A0 < next.A1; n++ {
			if n%256 == 0 && d.canceled() {
				return nil
			}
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
