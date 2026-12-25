package app

import (
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/diff"
)

// Walking a review: Next Unreviewed Change goes through the changes not
// accepted in the page's order, across files: first, once, those new since
// the user last looked (reviewnew.go), and those with something to look at
// (reviewneedles.go); then those that need judgement before the mechanical ones, those of files the session's tools did not change
// last, and round once. The change it lands on is picked, as a click picks it, so what Accept Change and Go to Next is about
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
	return cl != nil && cl.isReview()
}

// reviewStops are cl's changes, accepted or not, in the page's order, the
// folded files' too. dv, the diff shown (nil: none), knows its own file's
// before the list has read it.
func (cl *changeList) reviewStops(dv *diffView) []reviewStop {
	var out []reviewStop
	add := func(row int) {
		r := cl.reviewOf(row)
		if r == nil && dv != nil && dv.computed && cl.rows[row].path == dv.path && (cl.branch == nil || !cl.loaded || dv.rev == cl.reviewRev()) {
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
	for _, row := range cl.pageOrder() {
		add(row)
	}
	return out
}

// pageOrder is cl's rows in the page's order: what it is narrowed to first,
// then the rest, then the files the session's tools did not change.
func (cl *changeList) pageOrder() []int {
	var out []int
	for _, narrowed := range []bool{true, false} {
		for _, it := range cl.all {
			if cl.shows(it.row) == narrowed {
				out = append(out, it.row)
			}
		}
	}
	for i, r := range cl.rows {
		if r.more {
			out = append(out, i)
		}
	}
	return out
}

// reviewList is the open list dv's review was opened from; one of dv's file
// alone when it is closed.
func (s *State) reviewList(dv *diffView) (cl *changeList, whole bool) {
	for _, cl := range s.changes {
		if cl.reviewID() == dv.review && cl.loaded && (cl.branch != nil || cl.reviewRev() == dv.rev &&
			slices.ContainsFunc(cl.rows, func(r changeRow) bool { return r.has(dv.path) })) { // a branch may have moved on: the walk goes on in what it is now
			return cl, true
		}
	}
	return onlyReview(dv.review, dv.path), false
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
	if cl == nil || !cl.isReview() || !cl.loaded {
		return
	}
	from := -1
	if it, ok := cl.selected(); ok && cl.touched {
		if f := cl.needleOf(it.needle); f != nil {
			from = cl.rowOf(f.path)
		} else if from = it.row; it.fold {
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

// reviewAt is where the walk is in dv (currentChange), the last change when
// all are above the view.
func (dv *diffView) reviewAt(s *State) (index int, on bool) {
	index, on = s.currentChange(dv)
	if n := len(dv.hunks()); index == n {
		return n - 1, false
	}
	return index, on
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
	if whole && cl.branch != nil && dv.rev != cl.reviewRev() { // the branch moved on: from this file's first change there
		index, on = 0, true
	}
	stops := cl.reviewStops(dv)
	start := -1
	for i, st := range stops {
		if cl.rows[st.row].has(dv.path) && (start < 0 || st.index <= index) {
			start = i
		}
	}
	if start >= 0 && !on {
		start++
	}
	s.goToStop(cl, stops, max(start, 0), whole, fx)
}

// goToStop shows the first change not accepted from start on, round once: a
// new one (nextNew), else one with something to look at, else one to judge, else a mechanical one, else one of a
// file the session's tools did not change, which lists those files.
func (s *State) goToStop(cl *changeList, stops []reviewStop, start int, whole bool, fx flatte.Effects[State]) {
	if i := s.nextNew(cl, stops, start); i >= 0 {
		s.showStop(cl, stops[i], whole, fx)
		return
	}
	if i := s.nextFound(cl, stops, start); i >= 0 {
		s.showStop(cl, stops[i], whole, fx)
		return
	}
	for _, pass := range []reviewStop{{}, {proven: true}, {more: true}} {
		for i := range stops {
			st := stops[(start+i)%len(stops)]
			path := cl.rows[st.row].path
			if st.proven != pass.proven || st.more != pass.more || st.key != "" && s.agents.accepted[acceptedKey(cl.reviewID(), path)][st.key] {
				continue
			}
			s.showStop(cl, st, whole, fx)
			return
		}
	}
	s.notice = s.walkedAll(cl, whole)
}

// nextNew is the first of stops from start on, round once, that is new since
// the last look, to judge and not accepted (-1: none). It gives each once: a
// new change passed over does not hold the walk from the others.
func (s *State) nextNew(cl *changeList, stops []reviewStop, start int) int {
	row, isNew := -1, (func(string) bool)(nil)
	return s.nextOnce(cl, stops, start, func(st reviewStop) bool {
		if st.row != row {
			row, isNew = st.row, s.newIn(cl, cl.reviewID(), cl.rows[st.row].path)
		}
		return isNew != nil && !st.proven && !st.more && isNew(st.key)
	})
}

// nextFound is nextNew for the changes with something to look at.
func (s *State) nextFound(cl *changeList, stops []reviewStop, start int) int {
	if len(cl.needles.open)+len(cl.needles.asked) == 0 {
		return -1
	}
	found := cl.needleStops()
	return s.nextOnce(cl, stops, start, func(st reviewStop) bool { return found[cl.rows[st.row].path+"\x00"+st.key] })
}

// nextOnce is the first of stops from start on, round once, that is wanted,
// not accepted, and was not gone to this way before.
func (s *State) nextOnce(cl *changeList, stops []reviewStop, start int, wanted func(reviewStop) bool) int {
	for i := range stops {
		at := (start + i) % len(stops)
		st := stops[at]
		key := acceptedKey(cl.reviewID(), cl.rows[st.row].path)
		if st.key == "" || !wanted(st) || s.agents.accepted[key][st.key] || s.agents.shownNew[key+"\x00"+st.key] {
			continue
		}
		if s.agents.shownNew == nil {
			s.agents.shownNew = map[string]bool{}
		}
		s.agents.shownNew[key+"\x00"+st.key] = true
		return at
	}
	return -1
}

// showStop goes to st, a change of cl (whole: a page's, not of one file).
func (s *State) showStop(cl *changeList, st reviewStop, whole bool, fx flatte.Effects[State]) {
	path := cl.rows[st.row].path
	if dv := s.shownDiff(); dv != nil && dv.path == path && dv.computed && st.key != "" && (cl.branch == nil || !whole || dv.rev == cl.reviewRev()) {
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
}

// walkedAll says that no change of cl (whole: of a session's list, else of
// one file) is left to walk to, and what it does not speak for.
func (s *State) walkedAll(cl *changeList, whole bool) string {
	if len(cl.rows) == 0 {
		if cl.unlisted > 0 {
			return cl.nothing()
		}
		return "No changes to review"
	}
	files := func(n int) string { return strconv.Itoa(n) + " " + pluralWord(n, "file", "files") }
	if !whole {
		says := "Every change to " + baseName(cl.rows[0].path) + " is reviewed"
		if dv := s.shownDiff(); dv != nil && dv.path == cl.rows[0].path && s.unseenUnder(cl.reviewID(), dv.path, dv.under) {
			says += ", except those only on disk"
		}
		return says
	}
	if cl.err != nil {
		return "Every change listed is reviewed, but the list could not be refreshed: " + cl.err.Error()
	}
	not := s.notReviewed(cl, true)
	if not.unread > 0 {
		return files(not.unread) + " changed just now: go on in a moment"
	}
	says := "Every change is reviewed"
	if n := cl.moreTotal - (len(cl.rows) - cl.own()) + cl.unlisted; n > 0 {
		says = "Every listed change is reviewed; " + strconv.Itoa(n) + " more " + pluralWord(n, "file is", "files are") + " not listed"
	}
	var except []string
	if not.under > 0 {
		except = append(except, files(not.under)+" that "+pluralWord(not.under, "differs", "differ")+" on disk")
	}
	if not.uncompared > 0 {
		except = append(except, files(not.uncompared)+" Penne cannot compare")
	}
	if len(except) > 0 {
		says += ", except " + strings.Join(except, " and ")
	}
	return says
}

// showReviewHunk picks dv's change i, and only that, and shows it.
func (s *State) showReviewHunk(dv *diffView, i int) {
	dv.pickChange(i)
	s.showCurrent(dv)
}

// landReview shows the change dv was opened for, once it is compared. When
// that one is no longer there (the agent went on), the first not accepted
// takes its place, else the walk goes on.
func (s *State) landReview(dv *diffView, fx flatte.Effects[State]) {
	if n := len(dv.hunks()); dv.land != 0 && !dv.loading && dv.computed {
		if n > 0 {
			s.showReviewHunk(dv, map[int]int{1: 0, -1: n - 1}[dv.land])
		}
		dv.land = 0
	}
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
