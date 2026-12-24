package app

import (
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/diff"
)

// What a screen reader is told of a diff. The lines are one drawing for the
// eye, so in a window they are cut into a group per change, whose removed and
// added lines are elements of their own.

// changeName is change i of n, as a screen reader says it.
func changeName(i, n int) string { return "Change " + strconv.Itoa(i+1) + " of " + strconv.Itoa(n) }

// diffNode is the diff's drawn lines, those of rows, scrolled frac of a line.
func (s *State) diffNode(dv *diffView, rows []diff.Row, lines []string, frac float64) layout.Node {
	if s.line <= 0 { // a terminal has no screen reader's tree
		return layout.Text{String: strings.Join(lines, "\n"), OffsetY: frac}
	}
	hs := dv.hunks()
	var acc map[string]bool
	if dv.reviewing() && dv.computed {
		acc = s.reviewAccepted(dv)
	}
	var kids []layout.Node
	for i := 0; i < len(rows); {
		at := dv.changeOf(hs, rows[i])
		end := i + 1
		for end < len(rows) && dv.changeOf(hs, rows[end]) == at && (at >= 0 || rows[end].Kind == rows[i].Kind) {
			end++
		}
		if at < 0 {
			kids = append(kids, dv.linesNode(rows[i:end], lines[i:end]))
			i = end
			continue
		}
		var parts []layout.Node
		for from := i; from < end; {
			to := from + 1
			for to < end && rows[to].Kind == rows[from].Kind {
				to++
			}
			parts = append(parts, dv.linesNode(rows[from:to], lines[from:to]))
			from = to
		}
		var state []string
		if dv.hunkPicked(hs[at]) {
			state = append(state, "picked")
		}
		if len(acc) > 0 && at < len(dv.keys) && acc[dv.keys[at]] {
			state = append(state, "reviewed")
		}
		kids = append(kids, layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), NoPadding: true,
			Access: layout.Access{Role: layout.AccessGroup, Label: changeName(at, len(hs)), Value: strings.Join(state, ", "), Selected: dv.at == at+1 && !dv.ahead}}, Children: parts})
		i = end
	}
	return layout.Scroll{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, OffsetPoints: frac * s.line,
		Child: layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), NoPadding: true}, Children: kids}}
}

// changeOf is which of dv's changes hs a row is a line of, or -1.
func (dv *diffView) changeOf(hs []reviewHunk, r diff.Row) int {
	var i int
	switch r.Kind {
	case diff.Removed, diff.Changed:
		i = sort.Search(len(hs), func(i int) bool { return dv.ops[hs[i].to-1].A1 > r.A })
	case diff.Added:
		i = sort.Search(len(hs), func(i int) bool { return dv.ops[hs[i].to-1].B1 > r.B })
	default:
		return -1
	}
	if i == len(hs) {
		return -1
	}
	return i
}

// linesNode is drawn lines of one kind, with what they are and their text
// without the numbers and signs beside it.
func (dv *diffView) linesNode(rows []diff.Row, lines []string) layout.Node {
	n := layout.Text{String: strings.Join(lines, "\n")}
	text := func(of []string, line func(diff.Row) int) string {
		var out []string
		for _, r := range rows {
			if i := line(r); i >= 0 && i < len(of) {
				out = append(out, of[i])
			}
		}
		return strings.Join(out, "\n")
	}
	old, now := func(r diff.Row) int { return r.A }, func(r diff.Row) int { return r.B }
	switch rows[0].Kind {
	case diff.Same:
		n.Access = layout.Access{Label: "Unchanged " + linesName(rows[0].B, len(rows)), Value: text(dv.work, now)}
	case diff.Removed:
		n.Access = layout.Access{Label: "Removed " + linesName(rows[0].A, len(rows)), Value: text(dv.base.Lines, old)}
	case diff.Added:
		n.Access = layout.Access{Label: "Added " + linesName(rows[0].B, len(rows)), Value: text(dv.work, now)}
	case diff.Changed: // side by side: the two in one drawing
		n.Access = layout.Access{Label: "Changed " + linesName(rows[0].B, len(rows)), Value: "Removed:\n" + text(dv.base.Lines, old) + "\nAdded:\n" + text(dv.work, now)}
	default:
		return n
	}
	if slices.Contains([]string{"", "\n"}, n.Access.Value) { // blank lines: the label alone would lose them
		n.Access.Value = "blank"
	}
	return n
}
