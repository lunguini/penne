package diff

import (
	"slices"
	"strconv"
)

// RowKind is what a display row shows.
type RowKind uint8

const (
	Same           RowKind = iota // line A of a is line B of b
	Removed                       // line A of a is gone (B is -1)
	Added                         // line B of b is new (A is -1)
	Changed                       // line A of a became line B of b (side by side)
	Fold                          // N unchanged lines from A and B, folded away
	Note                          // a quiet note about the change below it
	FormattingFold                // a formatting-only change folded away
	Remark                        // a line of a comment on the lines above it (A and B are -1)
)

// Tone colors a semantic row while keeping the removed/added sign.
type Tone uint8

const (
	ToneNone Tone = iota
	ToneQuiet
	ToneMoved
)

// Row is one line of a diff view.
type Row struct {
	Kind RowKind
	A, B int // line indexes; -1 for the side a row has no line on
	N    int // a Fold's line count
	Text string
	Tone Tone
	// Change is the semantic change index for a note or formatting fold.
	Change int
	// HasJump marks a note that jumps to JumpTo on the side JumpB selects.
	HasJump bool
	JumpTo  int
	JumpB   bool
	// Mark is which comment a Remark is of (the caller's index), N which of
	// its lines, and JumpB the side it is on.
	Mark int
	// Outside marks a Note that stands for the N changes above or below the
	// part of the file that is shown.
	Outside bool
}

// Rows lays a script out for display. Side by side (paired), a change's
// removed and added lines share rows as Changed while both last; unified,
// its removed lines come first, then its added ones. Unchanged runs keep
// context lines next to each change and fold the rest; a fold of under two
// lines saves nothing, so those stay. A negative context folds nothing.
// When pairing is supplied, its old-to-new line indexes replace the default
// positional pairing inside each change.
func Rows(ops []Op, context int, paired bool, pairing ...map[int]int) []Row {
	var rows []Row
	for i := 0; i < len(ops); i++ {
		op := ops[i]
		switch op.Kind {
		case Equal:
			n := op.A1 - op.A0
			keepHead, keepTail := context, context
			if i == 0 {
				keepHead = 0
			}
			if i == len(ops)-1 {
				keepTail = 0
			}
			if context < 0 || n-keepHead-keepTail < 2 {
				for k := range n {
					rows = append(rows, Row{Kind: Same, A: op.A0 + k, B: op.B0 + k})
				}
				continue
			}
			for k := range keepHead {
				rows = append(rows, Row{Kind: Same, A: op.A0 + k, B: op.B0 + k})
			}
			hidden := n - keepHead - keepTail
			rows = append(rows, Row{Kind: Fold, A: op.A0 + keepHead, B: op.B0 + keepHead, N: hidden})
			for k := n - keepTail; k < n; k++ {
				rows = append(rows, Row{Kind: Same, A: op.A0 + k, B: op.B0 + k})
			}
		default:
			del, ins := Op{}, Op{}
			if op.Kind == Delete {
				del = op
				if i+1 < len(ops) && ops[i+1].Kind == Insert {
					i++
					ins = ops[i]
				}
			} else {
				ins = op
			}
			nd, ni := del.A1-del.A0, ins.B1-ins.B0
			both := 0
			if paired {
				if len(pairing) == 0 {
					both = min(nd, ni)
					for k := range both {
						rows = append(rows, Row{Kind: Changed, A: del.A0 + k, B: ins.B0 + k})
					}
				} else {
					rows = append(rows, pairedRows(del, ins, pairing[0])...)
					continue
				}
			}
			for k := both; k < nd; k++ {
				rows = append(rows, Row{Kind: Removed, A: del.A0 + k, B: -1})
			}
			for k := both; k < ni; k++ {
				rows = append(rows, Row{Kind: Added, A: -1, B: ins.B0 + k})
			}
		}
	}
	return rows
}

type linePair struct{ a, b int }

// pairedRows uses only the supplied line pairs, preserving both sides' order.
func pairedRows(del, ins Op, pairing map[int]int) []Row {
	var pairs []linePair
	lastB := ins.B0 - 1
	for a := del.A0; a < del.A1; a++ {
		b, ok := pairing[a]
		if !ok || b < ins.B0 || b >= ins.B1 || b <= lastB {
			continue
		}
		pairs = append(pairs, linePair{a: a, b: b})
		lastB = b
	}
	rows := make([]Row, 0, del.A1-del.A0+ins.B1-ins.B0)
	a, b := del.A0, ins.B0
	for _, pair := range pairs {
		for a < pair.a {
			rows = append(rows, Row{Kind: Removed, A: a, B: -1})
			a++
		}
		for b < pair.b {
			rows = append(rows, Row{Kind: Added, A: -1, B: b})
			b++
		}
		rows = append(rows, Row{Kind: Changed, A: pair.a, B: pair.b})
		a, b = pair.a+1, pair.b+1
	}
	for a < del.A1 {
		rows = append(rows, Row{Kind: Removed, A: a, B: -1})
		a++
	}
	for b < ins.B1 {
		rows = append(rows, Row{Kind: Added, A: -1, B: b})
		b++
	}
	return rows
}

// Changes are the indexes of the rows where each change starts: the stops
// for next/previous change.
func Changes(rows []Row) []int {
	var out []int
	inChange := false
	for i, r := range rows {
		if r.Kind == Note || r.Kind == Remark {
			continue
		}
		if r.Kind == Same || r.Kind == Fold {
			inChange = false
			continue
		}
		if !inChange {
			out = append(out, i)
			inChange = true
		}
	}
	return out
}

// Part is the rows about the lines keep has, with the whole of a change that
// reaches into them and context lines around. What is above and below is one
// Note each, where there are changes in it.
func Part(rows []Row, context int, keep func(Row) bool) []Row {
	from := slices.IndexFunc(rows, keep)
	if from < 0 {
		return rows
	}
	to := from + 1
	for i := to; i < len(rows); i++ {
		if keep(rows[i]) {
			to = i + 1
		}
	}
	changed := func(r Row) bool { return r.Kind == Removed || r.Kind == Added || r.Kind == Changed }
	if changed(rows[from]) {
		for from > 0 && changed(rows[from-1]) {
			from--
		}
	}
	if changed(rows[to-1]) {
		for to < len(rows) && changed(rows[to]) {
			to++
		}
	}
	for n := 0; n < context && from > 0 && rows[from-1].Kind == Same; n++ {
		from--
	}
	for n := 0; n < context && to < len(rows) && rows[to].Kind == Same; n++ {
		to++
	}
	above, below := len(Changes(rows[:from])), len(Changes(rows[to:]))
	var out []Row
	note := func(n int, where string) Row {
		text := strconv.Itoa(n) + " changes "
		if n == 1 {
			text = "1 change "
		}
		return Row{Kind: Note, A: -1, B: -1, N: n, Text: "⋯  " + text + where, Outside: true}
	}
	if above > 0 {
		out = append(out, note(above, "above"))
	} else {
		from = 0
	}
	if below == 0 {
		return append(out, rows[from:]...)
	}
	return append(append(out, rows[from:to]...), note(below, "below"))
}
