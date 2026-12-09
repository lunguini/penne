package diff

// Pick is a with some of a script's changes made: line i of a goes when
// it is deleted and del[i], line j of b comes in when it is inserted and
// ins[j]. What a change keeps of a comes before what it takes of b. With
// every change picked it is b; with none, a. It stages part of a file
// (a the index, b the working copy) or unstages part (a HEAD, b the
// index, picking the changes to keep).
func Pick(a, b []string, ops []Op, del, ins func(int) bool) []string {
	out := make([]string, 0, max(len(a), len(b)))
	for _, op := range ops {
		switch op.Kind {
		case Equal:
			out = append(out, a[op.A0:op.A1]...)
		case Delete:
			for i := op.A0; i < op.A1; i++ {
				if !del(i) {
					out = append(out, a[i])
				}
			}
		case Insert:
			for j := op.B0; j < op.B1; j++ {
				if ins(j) {
					out = append(out, b[j])
				}
			}
		}
	}
	return out
}

// Hunk is the run of changes (deletions and insertions with no unchanged
// line between) around op i: ops[from:to].
func Hunk(ops []Op, i int) (from, to int) {
	if i < 0 || i >= len(ops) || ops[i].Kind == Equal {
		return i, i
	}
	from, to = i, i+1
	for from > 0 && ops[from-1].Kind != Equal {
		from--
	}
	for to < len(ops) && ops[to].Kind != Equal {
		to++
	}
	return from, to
}
