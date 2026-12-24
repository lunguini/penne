package app

import (
	"math"
	"slices"
	"sort"
	"strconv"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/diff"
)

// Walking a review: Next Unreviewed Change goes through the changes not
// accepted in the page's order, across files, those that need judgement
// before the mechanical ones, those of files the session's tools did not
// change last, and round once. The change it lands on is
// picked, as a click picks it, so what Accept Change and Go to Next is about
// is what the diff marks, never a guess.

// reviewStop is a change of a review: a key "" is a file not read yet.
type reviewStop struct {
	row    int // into changeList.rows
	index  int // among the file's changes
	key    string
	proven bool
	more   bool // of a file the session's tools did not change
}

// canWalkReview reports whether a review is shown: its list, or a diff of
// it.
func (s *State) canWalkReview() bool {
	if dv := s.shownDiff(); dv != nil {
		return dv.reviewing()
	}
	cl := s.shownChanges()
	return cl != nil && cl.agent != ""
}

// reviewStops are cl's changes, accepted or not, in the page's order, the
// folded files' too. dv, the diff shown (nil: none), knows its own file's
// before the list has read it.
func (cl *changeList) reviewStops(dv *diffView) []reviewStop {
	var out []reviewStop
	add := func(row int) {
		r := cl.reviewOf(row)
		if r == nil && dv != nil && dv.computed && dv.path == cl.rows[row].path {
			r = &fileReview{keys: dv.hunkKeys()}
		}
		if r == nil {
			if cl.rows[row].Added >= 0 {
				out = append(out, reviewStop{row: row, more: cl.rows[row].more})
			}
			return
		}
		for i, key := range r.keys {
			out = append(out, reviewStop{row: row, index: i, key: key, proven: r.proven(i), more: cl.rows[row].more})
		}
	}
	for _, it := range cl.items {
		if it.fold || it.comment != "" {
			break // its files follow it when it is open; comments are last
		}
		add(it.row)
	}
	for _, it := range cl.mechanical {
		add(it.row)
	}
	for i, r := range cl.rows {
		if r.more {
			add(i)
		}
	}
	return out
}

// reviewList is the open list dv's review was opened from; one of dv's file
// alone when it is closed.
func (s *State) reviewList(dv *diffView) (cl *changeList, whole bool) {
	for _, cl := range s.changes {
		if cl.agent == dv.review && cl.loaded && cl.reviewRev() == dv.rev &&
			slices.ContainsFunc(cl.rows, func(r changeRow) bool { return r.path == dv.path }) {
			return cl, true
		}
	}
	cl = &changeList{agent: dv.review, rows: []changeRow{{path: dv.path}}}
	cl.arrange()
	return cl, false
}

// nextUnreviewed goes to the next change that is not accepted.
func (s *State) nextUnreviewed(fx flatte.Effects[State]) {
	if dv := s.shownDiff(); dv != nil {
		if dv.reviewing() && !dv.loading && (dv.computed || dv.err != nil) {
			index, on := dv.reviewAt(s)
			s.nextFrom(dv, index, on, fx)
		}
		return
	}
	cl := s.shownChanges()
	if cl == nil || cl.agent == "" || !cl.loaded {
		return
	}
	from := -1
	if it, ok := cl.selected(); ok && cl.touched {
		if from = it.row; it.fold {
			if it.more {
				from = cl.own() // the first of them
			} else {
				from = cl.mechanical[0].row
			}
		}
	}
	stops := cl.reviewStops(nil)
	start := max(slices.IndexFunc(stops, func(st reviewStop) bool { return st.row == from }), 0)
	s.goToStop(cl, stops, start, true, fx)
}

// reviewAt is where the walk is in dv: at the last picked change, else (on)
// before the first one that is not above the view.
func (dv *diffView) reviewAt(s *State) (index int, on bool) {
	hs := dv.hunks()
	for i := len(hs) - 1; i >= 0; i-- {
		if dv.hunkPicked(hs[i]) {
			return i, false
		}
	}
	rows := s.diffRows(dv)
	for i := max(int(math.Ceil(dv.pos)), 0); i < len(rows); i++ {
		if at := dv.hunkAt(hs, rows[i]); at >= 0 {
			return at, true
		}
	}
	return len(hs) - 1, false
}

// hunkAt is which of hs, dv's changes, the changed row r is in (-1: an
// unchanged one).
func (dv *diffView) hunkAt(hs []reviewHunk, r diff.Row) int {
	switch r.Kind {
	case diff.Removed, diff.Changed, diff.Added, diff.FormattingFold:
	default:
		return -1
	}
	return sort.Search(len(hs), func(i int) bool {
		op := dv.ops[hs[i].from]
		if r.Kind == diff.Added {
			return op.B0 > r.B
		}
		return op.A0 > r.A
	}) - 1
}

// nextFrom goes on from dv's change index (on: that one counts too).
func (s *State) nextFrom(dv *diffView, index int, on bool, fx flatte.Effects[State]) {
	cl, whole := s.reviewList(dv)
	stops := cl.reviewStops(dv)
	start := -1
	for i, st := range stops {
		if cl.rows[st.row].path == dv.path && (start < 0 || st.index <= index) {
			start = i
		}
	}
	if start >= 0 && !on {
		start++
	}
	s.goToStop(cl, stops, max(start, 0), whole, fx)
}

// goToStop shows the first change not accepted from start on, round once:
// one to judge, else a mechanical one, else one of a file the session's
// tools did not change, which lists those files.
func (s *State) goToStop(cl *changeList, stops []reviewStop, start int, whole bool, fx flatte.Effects[State]) {
	for _, pass := range []reviewStop{{}, {proven: true}, {more: true}} {
		for i := range stops {
			st := stops[(start+i)%len(stops)]
			path := cl.rows[st.row].path
			if st.proven != pass.proven || st.more != pass.more || st.key != "" && s.agents.accepted[acceptedKey(cl.agent, path)][st.key] {
				continue
			}
			if dv := s.shownDiff(); dv != nil && dv.path == path && dv.computed && st.key != "" {
				s.showReviewHunk(dv, st.index)
				return
			}
			if st.more && !cl.moreOpen {
				s.toggleMore(cl, fx)
				s.notice = "Next: files that changed since the session began, but not by its file tools"
			}
			s.openChangeTab(cl, st.row, false, fx) // a preview: a walk leaves no tab behind for every file
			if dv := s.diffs[diffKey(path, cl.reviewRev())]; dv != nil {
				dv.next = &st.key
				s.landReview(dv, fx)
			}
			return
		}
	}
	switch {
	case len(cl.rows) == 0:
		s.notice = "No changes to review"
		return
	case !whole:
		s.notice = "Every change to " + baseName(cl.rows[0].path) + " is reviewed"
		return
	}
	s.notice = "Every change is reviewed"
	uncompared := 0
	for i, r := range cl.rows {
		if review := cl.reviewOf(i); r.Added < 0 || review != nil && review.uncompared() {
			uncompared++
		}
	}
	if n := cl.moreTotal - (len(cl.rows) - cl.own()); n > 0 {
		s.notice = "Every listed change is reviewed; " + strconv.Itoa(n) + " more " + pluralWord(n, "file is", "files are") + " not listed"
	}
	if uncompared > 0 {
		s.notice += ", except " + strconv.Itoa(uncompared) + " " + pluralWord(uncompared, "file", "files") + " Penne cannot compare"
	}
}

// showReviewHunk picks dv's change i and scrolls to it.
func (s *State) showReviewHunk(dv *diffView, i int) {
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
	if dv.semantic != nil && dv.hideFormatting {
		if dv.semanticOpen == nil {
			dv.semanticOpen = map[int]bool{}
		}
		dv.semanticOpen[i] = true
		dv.foldVersion++
	}
	if len(as) > 0 {
		s.jumpToDiffLine(dv, as[0], false)
	} else {
		s.jumpToDiffLine(dv, bs[0], true)
	}
}

// landReview shows the change dv was opened for, once it is compared. When
// that one is no longer there (the agent went on), the first not accepted
// takes its place, else the walk goes on.
func (s *State) landReview(dv *diffView, fx flatte.Effects[State]) {
	if dv.next == nil || dv.loading || !dv.computed {
		return
	}
	key, keys, acc := *dv.next, dv.hunkKeys(), s.reviewAccepted(dv)
	dv.next = nil
	i := slices.Index(keys, key)
	if i < 0 {
		i = slices.IndexFunc(keys, func(k string) bool { return !acc[k] })
	}
	switch {
	case i >= 0:
		s.showReviewHunk(dv, i)
	case s.shownDiff() == dv:
		s.nextFrom(dv, len(keys), false, fx)
	}
}

// acceptNext accepts the picked changes and goes on. With none picked, or
// none of them on screen, it accepts nothing: it shows what the next press
// is about.
func (s *State) acceptNext(fx flatte.Effects[State]) {
	dv := s.shownDiff()
	if dv == nil || !dv.reviewing() || !dv.computed {
		s.nextUnreviewed(fx)
		return
	}
	hs := dv.hunks()
	first := slices.IndexFunc(hs, dv.hunkPicked)
	if first < 0 {
		s.nextUnreviewed(fx)
		return
	}
	rows := s.diffRows(dv)
	top := min(max(int(math.Ceil(dv.pos)), 0), len(rows))
	seen := slices.ContainsFunc(rows[top:min(top+max(s.editorRows, 1), len(rows))], func(r diff.Row) bool {
		i := dv.hunkAt(hs, r)
		return i >= 0 && r.Kind != diff.FormattingFold && dv.hunkPicked(hs[i])
	})
	if !seen {
		op := dv.ops[hs[first].from]
		if op.Kind == diff.Delete {
			s.jumpToDiffLine(dv, op.A0, false)
		} else {
			s.jumpToDiffLine(dv, op.B0, true)
		}
		return
	}
	at, on := dv.reviewAt(s)
	s.acceptChanges(dv, false)
	s.nextFrom(dv, at, on, fx)
}
