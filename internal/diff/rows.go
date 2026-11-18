package diff

// RowKind is what a display row shows.
type RowKind uint8

const (
	Same    RowKind = iota // line A of a is line B of b
	Removed                // line A of a is gone (B is -1)
	Added                  // line B of b is new (A is -1)
	Changed                // line A of a became line B of b (side by side)
	Fold                   // N unchanged lines from A and B, folded away
)

// Row is one line of a diff view.
type Row struct {
	Kind RowKind
	A, B int // line indexes; -1 for the side a row has no line on
	N    int // a Fold's line count
}

// Rows lays a script out for display. Side by side (paired), a change's
// removed and added lines share rows as Changed while both last; unified,
// its removed lines come first, then its added ones. Unchanged runs keep
// context lines next to each change and fold the rest; a fold of under two
// lines saves nothing, so those stay. A negative context folds nothing.
func Rows(ops []Op, context int, paired bool) []Row {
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
				both = min(nd, ni)
				for k := range both {
					rows = append(rows, Row{Kind: Changed, A: del.A0 + k, B: ins.B0 + k})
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

// Changes are the indexes of the rows where each change starts: the stops
// for next/previous change.
func Changes(rows []Row) []int {
	var out []int
	for i, r := range rows {
		if r.Kind == Same || r.Kind == Fold {
			continue
		}
		if i == 0 || rows[i-1].Kind == Same || rows[i-1].Kind == Fold {
			out = append(out, i)
		}
	}
	return out
}
