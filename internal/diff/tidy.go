package diff

import "strings"

// Tidy dissolves matches that only happen to be: a run of up to three
// bracket and blank lines between two changes, one of which adds or removes
// lines on balance, says nothing is unchanged there (the "}" of one block
// matched with another's), and cuts each block in two. a is the old side.
func Tidy(a []string, ops []Op) []Op {
	var out []Op
	for i := 0; i < len(ops); i++ {
		op := ops[i]
		if op.Kind == Equal && op.A1-op.A0 <= 3 && i > 0 && i < len(ops)-1 && trivial(a[op.A0:op.A1]) && (lopsided(ops, i-1, -1) || lopsided(ops, i+1, 1)) {
			out = append(out, Op{Kind: Delete, A0: op.A0, A1: op.A1}, Op{Kind: Insert, B0: op.B0, B1: op.B1})
			continue
		}
		out = append(out, op)
	}
	return joined(out)
}

// lopsided reports whether the change at ops[i], read in direction d, has at
// least three more lines on one side.
func lopsided(ops []Op, i, d int) bool {
	n := 0
	for ; i >= 0 && i < len(ops) && ops[i].Kind != Equal; i += d {
		n += ops[i].A1 - ops[i].A0 - (ops[i].B1 - ops[i].B0)
	}
	return n >= 3 || n <= -3
}

func trivial(lines []string) bool {
	for _, l := range lines {
		if strings.Trim(l, " \t\r{}[](),;") != "" {
			return false
		}
	}
	return true
}

// joined rebuilds ops with each change one Delete and one Insert at most.
func joined(ops []Op) []Op {
	var out []Op
	a, b := 0, 0
	for i := 0; i < len(ops); {
		if ops[i].Kind == Equal {
			out = append(out, ops[i])
			a, b = ops[i].A1, ops[i].B1
			i++
			continue
		}
		nd, ni := 0, 0
		for ; i < len(ops) && ops[i].Kind != Equal; i++ {
			if ops[i].Kind == Delete {
				nd += ops[i].A1 - ops[i].A0
			} else {
				ni += ops[i].B1 - ops[i].B0
			}
		}
		if nd > 0 {
			out = append(out, Op{Kind: Delete, A0: a, A1: a + nd, B0: b, B1: b})
		}
		if ni > 0 {
			out = append(out, Op{Kind: Insert, A0: a + nd, A1: a + nd, B0: b, B1: b + ni})
		}
		a, b = a+nd, b+ni
	}
	return out
}
