package app

import (
	"math"
	"slices"

	"github.com/lunguini/penne/internal/diff"
)

// Stepping through a diff's changes, the one rule for every diff: a plain
// one, a staging one, an agent's review. There is a current change. Next
// and Previous Change go on from it, pick the one they land on, as Next
// Unreviewed Change does, and scroll only when it is not all in view. A
// step replaces what a step picked; what the user picked stays, and the
// current change then has a thinner mark of its own.

// lineRun is the lines from up to (not including) to.
type lineRun struct{ from, to int }

func (r lineRun) has(i int) bool { return i >= r.from && i < r.to }

// setCurrent makes change i the current one.
func (dv *diffView) setCurrent(i int) {
	if i < 0 || i >= len(dv.keys) {
		return
	}
	dv.at, dv.atKey, dv.ahead = i+1, dv.keys[i], false
}

// pickChange makes change i the current one, and picks it alone.
func (dv *diffView) pickChange(i int) {
	h := dv.hunks()[i]
	dv.clearPicks()
	dv.chosen, dv.remark = nil, ""
	dv.pickA, dv.pickB = map[int]bool{}, map[int]bool{}
	as, bs := opLines(dv.ops[h.from:h.to])
	for _, a := range as {
		dv.pickA[a] = true
	}
	for _, b := range bs {
		dv.pickB[b] = true
	}
	dv.setCurrent(i)
	dv.stepped = true
}

// keepCurrent finds the current change in a comparison just made: the
// same one, picked again if a step had picked it, else the change now in
// its place, which a step on lands on. Lines picked by hand are dropped,
// the comparison they were made on being gone, and in a review a step's
// too: accepting is for changes seen as they are.
func (dv *diffView) keepCurrent() {
	stepped, key := dv.stepped, dv.atKey
	dv.clearPicks()
	if dv.at == 0 {
		return
	}
	if i := slices.Index(dv.keys, key); i >= 0 {
		dv.setCurrent(i)
		if stepped && !dv.reviewing() {
			dv.pickChange(i)
			return
		}
	}
	dv.at, dv.ahead = min(dv.at, len(dv.keys)+1), true
}

// currentChange is where a step in dv starts: the current change while it
// is picked or in view, else (on: a step on lands on it) the first change
// not above the view, len(dv.hunks()) when all are.
func (s *State) currentChange(dv *diffView) (index int, on bool) {
	hs, rows := dv.hunks(), s.diffRows(dv)
	if i := dv.at - 1; i >= 0 && i <= len(hs) {
		if i == len(hs) || dv.hunkPicked(hs[i]) {
			return i, dv.ahead
		}
		if from, to := dv.changeRows(rows, i); from >= 0 && float64(to) > dv.pos && float64(from) < dv.pos+float64(max(s.editorRows, 1)) {
			return i, dv.ahead
		}
	}
	for i := len(hs) - 1; i >= 0; i-- {
		if dv.hunkPicked(hs[i]) {
			return i, false
		}
	}
	for i := max(int(math.Ceil(dv.pos)), 0); i < len(rows); i++ {
		if at := dv.hunkAt(hs, rows[i]); at >= 0 {
			return at, true
		}
	}
	return len(hs), true
}

// changeRows are the rows [from, to) that show change i, from -1 when none
// do.
func (dv *diffView) changeRows(rows []diff.Row, i int) (from, to int) {
	hs := dv.hunks()
	from = slices.IndexFunc(rows, func(r diff.Row) bool { return dv.hunkAt(hs, r) == i })
	if from < 0 {
		return -1, -1
	}
	to = from + 1
	for k := to; k < len(rows); k++ {
		if at := dv.hunkAt(hs, rows[k]); at == i {
			to = k + 1
		} else if at >= 0 || rows[k].Kind == diff.Same || rows[k].Kind == diff.Fold {
			break
		}
	}
	return from, to
}

// currentLines are the lines of the current change on each side.
func (dv *diffView) currentLines() (out [2]lineRun) {
	hs := dv.hunks()
	if dv.at < 1 || dv.at > len(hs) || dv.ahead {
		return out
	}
	for _, op := range dv.ops[hs[dv.at-1].from:hs[dv.at-1].to] {
		if op.Kind == diff.Delete {
			out[0] = lineRun{op.A0, op.A1}
		} else {
			out[1] = lineRun{op.B0, op.B1}
		}
	}
	return out
}

// showCurrent scrolls dv to its current change, with its note and some
// context above, unless all of it is in view.
func (s *State) showCurrent(dv *diffView) {
	i := dv.at - 1
	if dv.reviewing() && dv.semantic != nil && dv.hideFormatting { // what is to be judged is seen
		if dv.semanticOpen == nil {
			dv.semanticOpen = map[int]bool{}
		}
		dv.semanticOpen[i] = true
		dv.foldVersion++
	}
	rows := s.diffRows(dv)
	from, to := dv.changeRows(rows, i)
	if from < 0 {
		return
	}
	top := from
	for top > 0 && rows[top-1].Kind == diff.Note {
		top--
	}
	if float64(top) >= dv.pos && float64(to) <= dv.pos+float64(max(s.editorRows, 1)) {
		return
	}
	s.navigationWatch.jump = true // Go Back returns from it, when far
	dv.pos = float64(max(min(top, from-diffContext), 0))
	s.clampDiff(dv)
}

// stepChange goes to the next (d 1) or previous (-1) change of the diff
// shown, or of the file (changemarks.go).
func (s *State) stepChange(d int) {
	dv := s.shownDiff()
	if dv == nil {
		s.stepLineChange(d)
		return
	}
	if dv.loading || !dv.computed {
		return
	}
	n := len(dv.hunks())
	i, on := s.currentChange(dv)
	if d < 0 || !on {
		i += d
	}
	switch {
	case n == 0:
		s.notice = "No changes"
	case i < 0:
		s.notice = "No more changes above"
	case i >= n:
		s.notice = "No more changes below"
	case dv.pickCount() > 0 && !dv.stepped && (dv.picking() || dv.reviewing()): // the user's picks stay
		dv.setCurrent(i)
		s.showCurrent(dv)
	default:
		s.showReviewHunk(dv, i)
	}
}
