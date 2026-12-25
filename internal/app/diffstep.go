package app

import (
	"maps"
	"math"
	"path/filepath"
	"slices"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/vcs"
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
	dv.at, dv.atKey, dv.ahead, dv.edge = i+1, dv.keys[i], false, 0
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
	if from < 0 && dv.part != nil { // a change outside it
		dv.dropPart()
		rows = s.diffRows(dv)
		from, to = dv.changeRows(rows, i)
	}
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
// shown, or of the file (changemarks.go); past the last one it names the
// next file of the list the diff is in, and again opens it. On a list it
// opens a file, in a merge it goes to a conflict.
func (s *State) stepChange(d int, fx flatte.Effects[State]) {
	if mv := s.shownMerge(); mv != nil {
		s.stepConflict(mv, d)
		return
	}
	dv := s.shownDiff()
	if dv == nil {
		if cl := s.shownChanges(); cl != nil {
			s.stepInto(s.filesOfList(cl, "", fx), d, fx)
			return
		}
		s.stepLineChange(d)
		return
	}
	if dv.loading || !dv.computed && dv.err == nil {
		return
	}
	n := len(dv.hunks())
	i, on := s.currentChange(dv)
	if d < 0 || !on {
		i += d
	}
	switch {
	case n == 0 || i < 0 || i >= n:
		s.stepPast(dv, d, fx)
	case dv.pickCount() > 0 && !dv.stepped && (dv.picking() || dv.reviewing()): // the user's picks stay
		dv.setCurrent(i)
		s.showCurrent(dv)
	default:
		s.showReviewHunk(dv, i)
	}
}

// stepPast is a step past the last change of dv, or before its first.
func (s *State) stepPast(dv *diffView, d int, fx flatte.Effects[State]) {
	run := s.filesBeside(dv, fx)
	to := run.at + d
	switch {
	case run.at >= 0 && to >= 0 && to < run.n && dv.edge == d:
		s.stepTo(run, to, d, fx)
	case run.at >= 0 && to >= 0 && to < run.n:
		dv.edge = d
		s.notice = "Next: "
		if d < 0 {
			s.notice = "Previous: "
		}
		s.notice += baseName(run.path(to))
	case len(dv.hunks()) == 0 && dv.computed:
		s.notice = "No changes"
	case d < 0:
		s.notice = "No more changes above"
	default:
		s.notice = "No more changes below"
	}
}

// stepChangedFile opens the next (d 1) or previous (-1) file of the list
// the diff shown is in.
func (s *State) stepChangedFile(d int, fx flatte.Effects[State]) {
	dv := s.shownDiff()
	if dv == nil {
		return
	}
	run := s.filesBeside(dv, fx)
	switch to := run.at + d; {
	case run.at < 0:
		s.notice = "No list of changed files is open for this diff"
	case to < 0:
		s.notice = "This is the first file"
	case to >= run.n:
		s.notice = "This is the last file"
	default:
		s.stepTo(run, to, 1, fx)
	}
}

// changedFiles are the files of a list, for going from one's diff to the
// next: n of them, the one at hand at (-1: not among them).
type changedFiles struct {
	at, n int
	path  func(i int) string
	open  func(i int) *diffView // in a preview tab
}

// stepTo opens file i, at its first change, or its last for a step up.
func (s *State) stepTo(run changedFiles, i, d int, fx flatte.Effects[State]) {
	if dv := run.open(i); dv != nil {
		dv.land, dv.next = d, nil
		s.landReview(dv, fx)
	}
}

// stepInto opens the file at hand in a list, else its first.
func (s *State) stepInto(run changedFiles, d int, fx flatte.Effects[State]) {
	if run.n == 0 {
		s.notice = "No changes"
		return
	}
	s.stepTo(run, max(run.at, 0), d, fx)
}

// listStepKey is Next or Previous Change with the keyboard in the Commit
// pane's list or the Git Log.
func (s *State) listStepKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	d := 1
	switch {
	case s.is(k, mPrevChange):
		d = -1
	case !s.is(k, mNextChange):
		return false
	}
	if s.focused() == PaneGitLog {
		s.stepInto(s.filesOfCommit("", fx), d, fx)
		return true
	}
	c := &s.commit
	rev, path := indexRev, ""
	if i := c.list.Cursor(); i < len(c.rows) {
		if c.rows[i].area == vcs.Staged {
			rev = stagedRev
		}
		if !c.rows[i].header {
			path = c.rows[i].entry.Path
		}
	}
	run := s.filesToCommit(rev, path, fx)
	if run.n == 0 && rev == indexRev {
		run = s.filesToCommit(stagedRev, path, fx)
	}
	s.stepInto(run, d, fx)
	return true
}

// filesBeside are the files of the list dv is in: the review's or the
// comparison's page, the Commit pane's group, the log's commit.
func (s *State) filesBeside(dv *diffView, fx flatte.Effects[State]) changedFiles {
	switch d := &s.gitLog.detail; {
	case dv.staging():
		if rel, ok := within(realPath(s.commit.work.Top), realPath(onDisk(s.root, dv.path))); ok {
			return s.filesToCommit(dv.rev, filepath.ToSlash(rel), fx)
		}
	case dv.reviewing():
		if cl, whole := s.reviewList(dv); whole {
			return s.filesOfList(cl, dv.path, fx)
		}
	case s.gitLog.open && d.hash != "" && dv.rev == commitRev(d.hash):
		return s.filesOfCommit(dv.path, fx)
	default:
		for _, key := range slices.Sorted(maps.Keys(s.changes)) {
			cl := s.changes[key]
			if cl.isReview() || cl.reviewRev() != dv.rev {
				continue
			}
			if run := s.filesOfList(cl, dv.path, fx); run.at >= 0 {
				return run
			}
		}
	}
	return changedFiles{at: -1}
}

// filesOfList are a page's files in its order; at hand is path's, or with
// none the one the user selected.
func (s *State) filesOfList(cl *changeList, path string, fx flatte.Effects[State]) changedFiles {
	rows := slices.DeleteFunc(cl.pageOrder(), func(i int) bool { return cl.rows[i].more && !cl.moreOpen })
	at := slices.IndexFunc(rows, func(i int) bool { return path != "" && cl.rows[i].has(path) })
	if it, ok := cl.selected(); path == "" && ok && cl.touched && it.isFile() {
		at = slices.Index(rows, it.row)
	}
	return changedFiles{
		at: at, n: len(rows),
		path: func(i int) string { return cl.rows[rows[i]].path },
		open: func(i int) *diffView {
			s.openChangeTab(cl, rows[i], false, fx)
			return s.diffs[diffKey(cl.rows[rows[i]].path, cl.reviewRev())]
		},
	}
}

// filesToCommit are the Commit pane's files that rev, a staging diff's,
// shows; at hand is path's (git's, from the top).
func (s *State) filesToCommit(rev, path string, fx flatte.Effects[State]) changedFiles {
	c := &s.commit
	var rows []int
	at := -1
	for i, r := range c.rows {
		if r.header || r.area == areaStash || r.area == vcs.Conflicted || (r.area == vcs.Staged) != (rev == stagedRev) {
			continue
		}
		if r.entry.Path == path {
			at = len(rows)
		}
		rows = append(rows, i)
	}
	name := func(i int) string { return c.rows[rows[i]].entry.Path }
	return changedFiles{at: at, n: len(rows), path: name, open: func(i int) *diffView {
		key := diffKey(s.commitPath(name(i)), rev)
		c.list.Select(rows[i])
		s.openCommitTab(rows[i], false, fx)
		return s.diffs[key]
	}}
}

// filesOfCommit are the files of the commit the log shows.
func (s *State) filesOfCommit(path string, fx flatte.Effects[State]) changedFiles {
	d := &s.gitLog.detail
	return changedFiles{
		at: slices.IndexFunc(d.files, func(r changeRow) bool { return r.has(path) }), n: len(d.files),
		path: func(i int) string { return d.files[i].path },
		open: func(i int) *diffView {
			s.openLogTab(i, false, fx)
			return s.diffs[diffKey(d.files[i].path, commitRev(d.hash))]
		},
	}
}
