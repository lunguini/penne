package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/vcs"
)

// A diff's view is a place of Go Back's history (navigation.go), as a
// file's caret is: the line at its top, on both sides, so it is found
// again however the diff is laid out or folded by then. So is a list a
// diff opens from: a history or a list of changes.

// diffPlace is where dv's view is (no path: it has nothing to show yet).
func (s *State) diffPlace(dv *diffView) place {
	if dv.loading || dv.err != nil || !dv.computed {
		return place{}
	}
	p := place{path: diffTab(diffKey(dv.path, dv.rev))}
	if dv.reviewing() {
		p.review = dv.review
	}
	rows := s.diffRows(dv)
	i := min(max(int(dv.pos), 0), len(rows))
	for i < len(rows) && rows[i].A < 0 && rows[i].B < 0 {
		i++ // a label: the line it is about
	}
	if i == len(rows) {
		return p
	}
	r := rows[i]
	p.old, p.line, p.left = r.A+1, r.B+1, r.B < 0
	// A side with no line there is at the last one before it.
	if r.A < 0 {
		p.old = opHolding(dv.ops, r.B, true).A0
	} else if r.B < 0 {
		p.line = opHolding(dv.ops, r.A, false).B0
	}
	return p
}

// opHolding is the op with line of the right side, or the left.
func opHolding(ops []diff.Op, line int, right bool) diff.Op {
	i, ok := slices.BinarySearchFunc(ops, line, func(op diff.Op, line int) int {
		from, to := op.A0, op.A1
		if right {
			from, to = op.B0, op.B1
		}
		switch {
		case to <= line:
			return -1
		case from > line:
			return 1
		}
		return 0
	})
	if !ok {
		return diff.Op{}
	}
	return ops[i]
}

// diffRowsVersion changes with dv's rows: its text, its folds, its layout.
func (s *State) diffRowsVersion(dv *diffView) uint64 {
	if dv == nil {
		return 0
	}
	v := 2 * (dv.opsVersion + dv.resultVersion + dv.foldVersion + dv.noted)
	if s.sideBySide() {
		v++
	}
	return v
}

// openDiffPlace shows the diff p is in, at p: at once, or when it has been
// read and compared.
func (s *State) openDiffPlace(p place, fx flatte.Effects[State]) {
	key, _ := diffOf(p.path)
	path, rev := splitDiffKey(key)
	if s.jumps == nil {
		s.jumps = map[string]place{}
	}
	s.jumps[p.path] = p
	s.openDiff(path, rev, false, fx)
	dv := s.diffs[key]
	if p.review != "" {
		dv.review = p.review
	}
	s.landDiff(dv)
}

// landDiff scrolls dv to the place it was opened at, once.
func (s *State) landDiff(dv *diffView) {
	tab := diffTab(diffKey(dv.path, dv.rev))
	p, ok := s.jumps[tab]
	if !ok || dv.loading || !dv.computed {
		return
	}
	delete(s.jumps, tab)
	if p.line == 0 && p.old == 0 || p == s.diffPlace(dv) {
		return
	}
	line := p.line - 1
	if p.left {
		line = p.old - 1
	}
	dv.showLine(line, !p.left)
	at := diffRowAt(s.diffRows(dv), line, !p.left)
	if at >= 0 {
		if r := s.diffRows(dv)[at]; r.Kind == diff.Fold && (p.left && r.A < line || !p.left && r.B < line) {
			s.openFold(dv, r)
			at = diffRowAt(s.diffRows(dv), line, !p.left)
		}
	}
	dv.pos = float64(max(at, 0))
	s.clampDiff(dv)
}

// openFold shows the lines row, a fold of dv, stands for.
func (s *State) openFold(dv *diffView, row diff.Row) {
	if dv.open == nil {
		dv.open = map[int]bool{}
	}
	dv.open[row.A] = true
	dv.foldVersion++
}

// diffFollows reports whether tab is a diff with the file at path, as it
// is edited, on its right.
func diffFollows(tab, path string) bool {
	key, ok := diffOf(tab)
	if !ok {
		return false
	}
	of, rev := splitDiffKey(key)
	_, _, pair := revPair(rev)
	return of == path && !pair
}

// diffPlaceGone names what is no longer there for p, in the diff key
// ("" while it can be shown). A commit is looked for as the diff loads
// (checkRevision, skipGoneDiff).
func (s *State) diffPlaceGone(key string, p place) string {
	if dv := s.diffs[key]; dv != nil && dv.err == nil {
		return ""
	}
	path, rev := splitDiffKey(key)
	if p.review != "" && !restore.IsBranchReview(p.review) && s.agents.sessions[p.review] == nil {
		return "The session that changed " + baseName(path)
	}
	if left, gone, two := filesOf(rev); two && !gone && left != os.DevNull {
		if _, err := os.Stat(left); err != nil {
			return baseName(left)
		}
	}
	if _, _, pair := revPair(rev); pair || p.line == 0 {
		return "" // two revisions, or a deletion: neither needs the file
	}
	if _, err := os.Stat(onDisk(s.root, path)); err != nil {
		return baseName(path)
	}
	return ""
}

// goneRevision is a revision its repository no longer has.
type goneRevision string

func (rev goneRevision) Error() string { return string(rev) + " no longer exists" }

// checkRevision is an error when rev, which has no version of file, is not
// there at all: a commit dropped since, a branch deleted.
func checkRevision(ctx context.Context, file, rev string) error {
	name := rev
	if c := commitOf(rev); c != "" { // a root commit has no parent to compare with
		rev, name = c, "Commit "+shortRev(c)
	} else if from, _, pair := revPair(rev); pair {
		rev, name = from, from
	}
	switch _, _, files := filesOf(rev); {
	case files, rev == "HEAD", rev == indexRev, rev == diskRev, strings.HasPrefix(rev, localRevPrefix):
		return nil // no commits yet, or not git's to know
	case ctx.Err() != nil || vcs.HasRevision(ctx, file, rev):
		return ctx.Err()
	}
	return goneRevision(name)
}

// skipGoneDiff goes on through the history when dv, just read for one of
// its places, turns out to have nothing left to show: the place and the
// tab go, with a notice. It reports whether dv did.
func (s *State) skipGoneDiff(dv *diffView, fx flatte.Effects[State]) bool {
	tab := diffTab(diffKey(dv.path, dv.rev))
	if _, asked := s.jumps[tab]; !asked {
		return false
	}
	gone := goneRevision("")
	switch {
	case errors.As(dv.err, &gone):
	case errors.Is(dv.err, vcs.ErrNoRepo), errors.Is(dv.err, fs.ErrNotExist), dv.err == nil && dv.base.New && dv.gone:
		gone = goneRevision(baseName(dv.path))
	default:
		return false
	}
	dv.err = gone
	delete(s.jumps, tab)
	in := func(p place) bool { return p.path == tab }
	s.navigationBack = slices.DeleteFunc(s.navigationBack, in)
	s.navigationForward = slices.DeleteFunc(s.navigationForward, in)
	if step := s.navigationWatch.step; in(s.navigationWatch.at) {
		s.navigationWatch = navigationWatch{}
		if s.currentFile().path == tab && s.focused() == PaneEditor && s.activeOverlay() == overlayNone && !s.navigateSteps(step, fx) {
			s.navigateSteps(-step, fx) // nothing further: back to where it came from
		}
	}
	s.closeTab(tab, fx)
	s.notice = gone.Error()
	return true
}

// listPlace is the list the editor shows as a place: a file's history or a
// list of changes, whole (its rows are chosen, not gone to).
func (s *State) listPlace() (place, bool) {
	p := place{path: s.currentFile().path}
	if cl := s.shownChanges(); cl != nil {
		p.review = cl.reviewID()
		return p, true
	}
	return p, s.shownHistory() != nil
}

// openListPlace shows the list p is: its tab, or listed again when that
// was closed.
func (s *State) openListPlace(p place, fx flatte.Effects[State]) {
	if s.pageOpen(p.path) {
		s.openTab(p.path, true, fx)
		return
	}
	if key, ok := changesOf(p.path); ok {
		if dir, id, ok := strings.Cut(key, reviewSep); ok {
			s.reopenBranchReview(dir, id, fx)
			return
		}
		if dir, ref, ok := strings.Cut(key, againstSep); ok {
			s.showChangeList(changeList{dir: dir, against: ref}, fx)
			return
		}
		dir, session, _ := strings.Cut(key, "\x00")
		s.openChanges(dir, session, fx).agent = p.review
		return
	}
	key, ok := historyOf(p.path)
	if !ok {
		return
	}
	key, local := strings.CutPrefix(key, "\x01")
	path, lines, _ := strings.Cut(key, "\x00")
	from, to := 0, 0
	if a, b, ok := strings.Cut(lines, "-"); ok {
		from, _ = strconv.Atoi(a)
		to, _ = strconv.Atoi(b)
	}
	if local {
		s.openLocalHistory(path, from, to, lines == "/", fx)
		return
	}
	s.openHistory(path, from, to, fx)
}

// pageOpen reports whether the list of tab is read, for a tab somewhere.
func (s *State) pageOpen(tab string) bool {
	return pageOf(s.changes, changesPrefix, tab) != nil || pageOf(s.histories, historyPrefix, tab) != nil
}

// pagePlaceLabel is what a list of places calls p when that is in a page:
// a list by its tab's name, a diff by its file, its line and what is
// compared ("" for a place in a file).
func (s *State) pagePlaceLabel(p place) string {
	key, ok := diffOf(p.path)
	if !ok && isPage(p.path) {
		return s.tabName(p.path)
	}
	if !ok {
		return ""
	}
	path, _ := splitDiffKey(key)
	line, what := p.line, strings.TrimPrefix(s.tabNameAt(p.path, nil), baseName(path))
	if p.left {
		line = p.old
	}
	if p.review != "" {
		what = " (review)"
	}
	return fmt.Sprintf("%s:%d%s", s.navigationLabel(path), max(line, 1), what)
}

// placeLine is the text at p in dv ("" when it is not open or read).
func (dv *diffView) placeLine(p place) string {
	if dv == nil || !dv.computed {
		return ""
	}
	lines, line := dv.work, p.line
	if p.left {
		lines, line = dv.base.Lines, p.old
	}
	if line < 1 || line > len(lines) {
		return ""
	}
	return lines[line-1]
}
