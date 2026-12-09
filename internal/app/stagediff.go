package app

import (
	"context"
	"math"
	"slices"
	"strconv"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/vcs"
)

// A staging diff is the working copy against what is staged (indexRev:
// what to stage) or what is staged against HEAD (stagedRev: what to
// unstage). A click on a changed line picks it, a double click its whole
// change; the bar over the diff stages or unstages the picked lines, or
// the file. The index takes exactly the lines picked (diff.Pick).

// Layout IDs of the staging bar.
const (
	idStageBar   = "stage.bar"
	idStageLines = "stage.lines"
	idStageFile  = "stage.file"
	idStageClear = "stage.clear"
)

// staging reports a diff whose lines stage or unstage.
func (dv *diffView) staging() bool { return dv.rev == indexRev || dv.rev == stagedRev }

// picked reports line i of a side (right: the work's) picked.
func (dv *diffView) picked(right bool, i int) bool {
	if right {
		return dv.pickB[i]
	}
	return dv.pickA[i]
}

// pickCount is how many lines are picked.
func (dv *diffView) pickCount() int { return len(dv.pickA) + len(dv.pickB) }

// clearPicks drops the picked lines: the comparison they were made on is
// gone.
func (dv *diffView) clearPicks() { dv.pickA, dv.pickB = nil, nil }

// pickRow picks or unpicks the changed lines of a diff row (both sides of
// a side-by-side changed row); with hunk, every line of its change.
func (dv *diffView) pickRow(r diff.Row, hunk bool) {
	if r.Kind != diff.Removed && r.Kind != diff.Added && r.Kind != diff.Changed {
		return
	}
	if dv.pickA == nil {
		dv.pickA, dv.pickB = map[int]bool{}, map[int]bool{}
	}
	var as, bs []int
	if hunk {
		as, bs = dv.hunkLines(r)
	} else {
		if r.A >= 0 && r.Kind != diff.Added {
			as = append(as, r.A)
		}
		if r.B >= 0 && r.Kind != diff.Removed {
			bs = append(bs, r.B)
		}
	}
	// A row picked as a whole flips; a change partly picked becomes all
	// picked first.
	on := slices.ContainsFunc(as, func(i int) bool { return !dv.pickA[i] }) || slices.ContainsFunc(bs, func(j int) bool { return !dv.pickB[j] })
	for _, i := range as {
		set(dv.pickA, i, on)
	}
	for _, j := range bs {
		set(dv.pickB, j, on)
	}
}

func set(m map[int]bool, k int, on bool) {
	if on {
		m[k] = true
	} else {
		delete(m, k)
	}
}

// hunkLines are the lines of the change row r is in: the run of
// deletions and insertions around it.
func (dv *diffView) hunkLines(r diff.Row) (as, bs []int) {
	at := slices.IndexFunc(dv.ops, func(op diff.Op) bool {
		switch op.Kind {
		case diff.Delete:
			return r.A >= op.A0 && r.A < op.A1 && r.Kind != diff.Added
		case diff.Insert:
			return r.B >= op.B0 && r.B < op.B1 && r.Kind != diff.Removed
		}
		return false
	})
	from, to := diff.Hunk(dv.ops, at)
	for _, op := range dv.ops[from:to] {
		for i := op.A0; i < op.A1 && op.Kind == diff.Delete; i++ {
			as = append(as, i)
		}
		for j := op.B0; j < op.B1 && op.Kind == diff.Insert; j++ {
			bs = append(bs, j)
		}
	}
	return as, bs
}

// stageClick picks the line under a press at y (from the body's top) in a
// staging diff; clicks is 2 for its whole change. False when dv stages
// nothing, so the press goes to the diff's own handling.
func (s *State) stageClick(dv *diffView, y float64, clicks int) bool {
	if !dv.staging() || !dv.computed {
		return false
	}
	rows := s.diffRows(dv)
	i := int(math.Floor(dv.pos + y))
	if i < 0 || i >= len(rows) {
		return false
	}
	switch rows[i].Kind {
	case diff.Removed, diff.Added, diff.Changed:
		dv.pickRow(rows[i], clicks == 2)
		return true
	}
	return false
}

// stageBarAt is the strip under a staging diff's bar: what a click does,
// how many lines are picked, and the buttons. nil on other diffs.
func (s *State) stageBarAt(v paneView, dv *diffView, g bool) layout.Node {
	if !dv.staging() || dv.loading || dv.err != nil {
		return nil
	}
	verb := "Stage"
	if dv.rev == stagedRev {
		verb = "Unstage"
	}
	h := layout.Fixed(1)
	if g {
		h = layout.BarSize()
	}
	n := dv.pickCount()
	text := "Click changed lines to pick them, double-click a whole change"
	if n > 0 {
		text = strconv.Itoa(n) + " " + pluralWord(n, "line", "lines") + " picked"
	}
	button := func(id, label, tip string, disabled bool) layout.Node {
		b := diffBarTextButton(v.id(id), diffBarAction{id: id, label: label, tip: tip}, g)
		bt := b.(layout.Button)
		bt.Disabled = disabled
		return bt
	}
	kids := []layout.Node{
		layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: text, Style: subtle, Truncate: true},
	}
	if n > 0 {
		kids = append(kids, button(idStageClear, "Clear", "Unpick every line", false))
	}
	kids = append(kids,
		button(idStageLines, verb+" Lines", verb+" the picked lines", n == 0),
		button(idStageFile, verb+" File", verb+" every change to this file", false),
	)
	return layout.Row{NodeBase: layout.NodeBase{ID: v.id(idStageBar), H: h, PadLeft: 1, PadRight: 1, Gap: 1}, Align: layout.AlignCenter, Children: kids}
}

// stageBarClick runs a staging bar button.
func (s *State) stageBarClick(target string, fx flatte.Effects[State]) bool {
	dv := s.shownDiff()
	if dv == nil || !dv.staging() {
		return false
	}
	switch target {
	case idStageClear:
		dv.clearPicks()
	case idStageLines:
		s.stagePicked(dv, fx)
	case idStageFile:
		s.stageWholeFile(dv, fx)
	case idStageBar:
	default:
		return false
	}
	s.focus.Select(int(PaneEditor))
	return true
}

// stageRel is dv's file relative to the repository's top the Commit pane
// shows, false when it is outside it.
func (s *State) stageRel(dv *diffView) (string, bool) {
	top := s.commit.work.Top
	if top == "" {
		return "", false
	}
	return within(realPath(top), realPath(onDisk(s.root, dv.path)))
}

// stageWholeFile stages (or unstages) the file as it is.
func (s *State) stageWholeFile(dv *diffView, fx flatte.Effects[State]) {
	rel, ok := s.stageRel(dv)
	if !ok {
		s.commit.err = "The file is not in the workspace's repository."
		return
	}
	if dv.rev == stagedRev {
		s.commitRun("Unstaging…", func(ctx context.Context, top string) error { return vcs.Unstage(ctx, top, rel) }, nil, fx)
		return
	}
	s.commitRun("Staging…", func(ctx context.Context, top string) error { return vcs.Stage(ctx, top, rel) }, nil, fx)
}

// stagePicked makes the index hold the picked lines' changes: staged
// from the working copy, or taken back out to HEAD's.
func (s *State) stagePicked(dv *diffView, fx flatte.Effects[State]) {
	if dv.pickCount() == 0 || !dv.computed {
		return
	}
	rel, ok := s.stageRel(dv)
	if !ok {
		s.commit.err = "The file is not in the workspace's repository."
		return
	}
	a, b := dv.base.Lines, dv.work
	var lines []string
	var whole bool // the result is the whole file's change: git's own add or reset
	if dv.rev == indexRev {
		lines = diff.Pick(a, b, dv.ops, func(i int) bool { return dv.pickA[i] }, func(j int) bool { return dv.pickB[j] })
		whole = slices.Equal(lines, b) && (dv.gone || dv.base.New)
	} else {
		lines = diff.Pick(a, b, dv.ops, func(i int) bool { return !dv.pickA[i] }, func(j int) bool { return !dv.pickB[j] })
		whole = slices.Equal(lines, a) && (dv.gone || dv.base.New)
	}
	if whole { // a new or deleted file: all of it is the file's staging
		dv.clearPicks()
		s.stageWholeFile(dv, fx)
		return
	}
	crlf, final := s.pickEndings(dv, lines)
	data := vcs.JoinLines(lines, crlf, final)
	dv.clearPicks()
	label := "Staging lines…"
	if dv.rev == stagedRev {
		label = "Unstaging lines…"
	}
	s.commitRun(label, func(ctx context.Context, top string) error { return vcs.SetIndex(ctx, top, rel, data) }, nil, fx)
}

// pickEndings is how the staged text's lines end: the first ending the
// left side's (the right's for a new file), the final line break that of
// the side its last line comes from.
func (s *State) pickEndings(dv *diffView, lines []string) (crlf, final bool) {
	left, right := dv.base.Endings, dv.diskEndings
	if dv.from != nil {
		right = textEndings(dv.from.doc.Text())
	}
	if dv.base.New {
		left = right
	}
	crlf, final = left.CRLF, left.FinalNewline
	if n := len(dv.work); n > 0 && len(lines) > 0 && lines[len(lines)-1] == dv.work[n-1] {
		final = right.FinalNewline
	}
	return crlf, final
}

// reloadStagingDiffs reads afresh the staging diffs of files in the
// repository at top: the index moved. Each keeps its place.
func (s *State) reloadStagingDiffs(top string, fx flatte.Effects[State]) {
	for key, dv := range s.diffs {
		if !dv.staging() || dv.loading || !inTree(onDisk(s.root, dv.path), top) {
			continue
		}
		pos := dv.pos
		s.loadDiff(dv.path, dv.rev, fx)
		if fresh := s.diffs[key]; fresh != nil {
			fresh.pos = pos
		}
	}
}
