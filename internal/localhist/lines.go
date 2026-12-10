package localhist

import "github.com/lunguini/penne/internal/diff"

// Touched reports whether lines from..to (0-based, to excluded) of newer
// differ in older, and which lines of older they were.
func Touched(older, newer []string, from, to int) (changed bool, oldFrom, oldTo int) {
	oldFrom, oldTo = len(older), 0
	for _, op := range diff.Lines(older, newer) {
		switch op.Kind {
		case diff.Equal:
			if from >= op.B0 && from < op.B1 {
				oldFrom = op.A0 + from - op.B0
			}
			if to > op.B0 && to <= op.B1 {
				oldTo = op.A0 + to - op.B0
			}
		case diff.Insert:
			changed = changed || op.B0 < to && from < op.B1
			if from >= op.B0 && from < op.B1 {
				oldFrom = op.A0
			}
			if to > op.B0 && to <= op.B1 {
				oldTo = op.A0
			}
		case diff.Delete:
			changed = changed || from < op.B0 && op.B0 < to
		}
	}
	return changed, oldFrom, max(oldTo, oldFrom)
}

// Touching reports for each version (newest first, older than cur) whether
// the lines from..to of cur, followed back through the versions after it,
// differ in it from the version after it: the versions where those lines
// changed.
func Touching(cur []string, from, to int, versions [][]string) []bool {
	out := make([]bool, len(versions))
	newer := cur
	for i, v := range versions {
		out[i], from, to = Touched(v, newer, from, to)
		newer = v
	}
	return out
}
