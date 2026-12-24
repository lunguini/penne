package app

import (
	"context"
	"math"
	"slices"
	"strconv"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/diff"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/vcs"
)

// A staging diff is the working copy against what is staged (indexRev:
// what to stage) or what is staged against HEAD (stagedRev: what to
// unstage). A click on a changed line picks it, a double click its whole
// change; by keyboard, Next Change picks a change and Space picks or
// unpicks it (diffstep.go). The bar over the diff and Stage Lines stage or unstages the picked lines, or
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

// picking reports a diff whose lines are picked: to stage or unstage, or
// to revert to a kept version (localhistory.go).
func (dv *diffView) picking() bool { return dv.staging() || dv.local() }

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
func (dv *diffView) clearPicks() { dv.pickA, dv.pickB, dv.stepped = nil, nil, false }

// unpicked is the working side with the picked changes taken back out:
// the lines a Reject, a Revert or an Unstage of them leaves.
func (dv *diffView) unpicked() []string {
	return diff.Pick(dv.base.Lines, dv.work, dv.ops, func(i int) bool { return !dv.pickA[i] }, func(j int) bool { return !dv.pickB[j] })
}

// setWorkBuffer makes the open buffer that is dv's working side hold
// lines, as one undo step; before runs first with the text it replaces.
// False: no open buffer is dv's working side. A buffer edited since the
// diff was read keeps its newer text, and a notice asks to choose again.
func (s *State) setWorkBuffer(dv *diffView, lines []string, before func(f *openFile, was buffer.Text), fx flatte.Effects[State]) bool {
	f := dv.from
	if f == nil || s.files[dv.path] != f || !f.ready() {
		return false
	}
	if f.doc.Version() != dv.ver {
		s.notice = baseName(dv.path) + " changed meanwhile: choose again"
		return true
	}
	was := f.doc.Text()
	ch, ok := lsp.ChangeBetween(was, was.WithLines(lines))
	if !ok {
		return true
	}
	if before != nil {
		before(f, was)
	}
	s.replaceInFile(f, []editor.Replacement{{From: lsp.TextPos(was, ch.Range.Start), To: lsp.TextPos(was, ch.Range.End), Text: ch.Text}}, fx)
	return true
}

// setWorkDisk is the disk edit that makes dv's working file hold lines,
// its line endings kept, refused when the file is no longer the working
// side the diff was read from.
func setWorkDisk(disk string, work, lines []string) diskEdit {
	return diskEdit{disk: disk, change: func(was buffer.Text) (buffer.Text, error) {
		if !slices.Equal(was.LinesRange(nil, 0, was.Lines()), work) {
			return was, errChangedSinceDiff
		}
		return was.WithLines(lines), nil
	}}
}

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
	return opLines(dv.ops[from:to])
}

// opLines are the lines ops delete (left) and insert (right).
func opLines(ops []diff.Op) (as, bs []int) {
	for _, op := range ops {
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
// staging diff, clicks 2 for its whole change; in an agent's review, its
// whole change. False when dv picks nothing, so the press goes to the
// diff's own handling.
func (s *State) stageClick(dv *diffView, y float64, clicks int) bool {
	if !dv.picking() && !dv.reviewing() || !dv.computed {
		return false
	}
	rows := s.diffRows(dv)
	i := int(math.Floor(dv.pos + y))
	if i < 0 || i >= len(rows) {
		return false
	}
	switch rows[i].Kind {
	case diff.Removed, diff.Added, diff.Changed:
		dv.chosen, dv.remark = nil, ""
		dv.pickRow(rows[i], clicks == 2 || dv.reviewing()) // a review picks whole changes
		dv.stepped = false
		dv.setCurrent(dv.hunkAt(dv.hunks(), rows[i]))
		return true
	}
	return false
}

// pickVerb is what is done with the lines picked in dv.
func (dv *diffView) pickVerb() string {
	switch {
	case dv.rev == stagedRev:
		return "Unstage"
	case dv.local():
		return "Revert"
	}
	return "Stage"
}

// stageLinesItem is Stage Lines, or what it does in the diff shown.
func (s *State) stageLinesItem() flatte.MenuItem { return s.stageLinesItemOf(s.shownDiff()) }

func (s *State) stageLinesItemOf(dv *diffView) flatte.MenuItem {
	it := s.commandItem(mStageLines)
	if dv == nil || !dv.picking() {
		it.Disabled = true
		return it
	}
	it.Label = dv.pickVerb() + " Lines" // with none picked it says how to pick
	return it
}

// stageShown stages, unstages or reverts the lines picked in the diff
// shown.
func (s *State) stageShown(fx flatte.Effects[State]) {
	dv := s.shownDiff()
	switch {
	case dv == nil || !dv.picking() || !dv.computed:
	case dv.pickCount() == 0:
		s.notice = "No lines picked; " + s.chord(mNextChange) + " picks the next change"
	case dv.local():
		s.revertLocal(dv, false, fx)
	default:
		s.stagePicked(dv, fx)
	}
}

// togglePick picks or unpicks the current change; with none yet, it picks
// the one in view.
func (s *State) togglePick(dv *diffView) {
	hs := dv.hunks()
	if len(hs) == 0 {
		return
	}
	i, on := s.currentChange(dv)
	i = min(i, len(hs)-1)
	dv.chosen, dv.remark = nil, ""
	if op := dv.ops[hs[i].from]; !on || !dv.hunkPicked(hs[i]) {
		r := diff.Row{Kind: diff.Removed, A: op.A0, B: -1}
		if op.Kind == diff.Insert {
			r = diff.Row{Kind: diff.Added, A: -1, B: op.B0}
		}
		dv.pickRow(r, true)
	}
	dv.setCurrent(i)
	dv.stepped = false
	s.showCurrent(dv)
}

// stageBarAt is the strip under a staging diff's bar: what a click does,
// how many lines are picked, and the buttons. nil on other diffs.
func (s *State) stageBarAt(v paneView, dv *diffView, g bool) layout.Node {
	if !dv.picking() || dv.loading || dv.err != nil {
		return nil
	}
	verb, of := dv.pickVerb(), "every change to this file"
	if dv.local() {
		of = "the file to this version"
	}
	n := dv.pickCount()
	text, tip := "Click lines to pick them", "Double-click picks the whole change"
	var buttons []pickButton
	if n > 0 {
		text = strconv.Itoa(n) + " " + pluralWord(n, "line", "lines") + " picked"
		tip = ""
		buttons = append(buttons, pickButton{id: idStageClear, label: "Clear", tip: "Unpick every line"})
	}
	buttons = append(buttons,
		pickButton{id: idStageLines, label: verb + " Lines", tip: s.tip(verb+" the picked lines", mStageLines), disabled: n == 0},
		pickButton{id: idStageFile, label: verb + " File", tip: verb + " " + of},
	)
	return pickBar(v, idStageBar, text, tip, buttons, g)
}

// pickButton is a button of a pick bar.
type pickButton struct {
	id, label, tip string
	disabled       bool
}

// pickBar is a strip under a diff's bar for its picked lines (staging,
// an agent's review): what is picked or what a click does (tip says more),
// then buttons.
func pickBar(v paneView, id, text, tip string, buttons []pickButton, g bool) layout.Node {
	label := layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1), Tooltip: tip}, Text: text, Style: subtle, Truncate: true}
	return barLines(g, pickBase(v.id(id), g), label, leastText(text, subtle), pickButtons(v, buttons, g)...)
}

func pickBase(id string, g bool) layout.NodeBase {
	h := layout.Fixed(1)
	if g {
		h = layout.BarSize()
	}
	return layout.NodeBase{ID: id, H: h, PadLeft: 1, PadRight: 1, Gap: 1}
}

func pickButtons(v paneView, buttons []pickButton, g bool) []layout.Node {
	kids := make([]layout.Node, len(buttons))
	for i, b := range buttons {
		bt := diffBarTextButton(v.id(b.id), diffBarAction{id: b.id, label: b.label, tip: b.tip}, g).(layout.Button)
		bt.Disabled = b.disabled
		kids[i] = bt
	}
	return kids
}

// wordsBar is pickBar for a text that is to be read whole: where it has no room
// beside the buttons, it has lines of its own above them.
func wordsBar(v paneView, id, text string, buttons []pickButton, g bool) layout.Node {
	kids := pickButtons(v, buttons, g)
	beside := func(label layout.Label) layout.Node {
		return layout.Row{NodeBase: pickBase(v.id(id), g), Align: layout.AlignCenter, Children: append([]layout.Node{label}, kids...)}
	}
	words := layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1), PadLeft: 1, PadRight: 1}, Text: text, Style: subtle, Wrap: true}
	if g {
		words.PadTop = 1
	}
	return layout.Fit{
		Preferred: beside(layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: text, Style: subtle, Truncate: true}),
		Measure:   beside(layout.Label{Text: text, Style: subtle}),
		Fallback: layout.Col{NodeBase: layout.NodeBase{ID: v.id(id), W: layout.Grow(1)}, Children: []layout.Node{
			words, barLines(g, pickBase("", g), layout.NewSpacer(), layout.NewSpacer(), kids...),
		}},
	}
}

// stageBarClick runs a staging bar button.
func (s *State) stageBarClick(target string, fx flatte.Effects[State]) bool {
	dv := s.shownDiff()
	if dv == nil || !dv.picking() {
		return false
	}
	switch target {
	case idStageClear:
		dv.clearPicks()
	case idStageLines:
		s.stageShown(fx)
	case idStageFile:
		if dv.local() {
			s.revertLocal(dv, true, fx)
		} else {
			s.stageWholeFile(dv, fx)
		}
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
	paths := []string{rel}
	if old := s.renamedFrom(dv.path, dv.rev); old != "" { // both of its names, or half of it stays behind
		if was, ok := within(realPath(s.commit.work.Top), realPath(onDisk(s.root, old))); ok {
			paths = append(paths, was)
		}
	}
	if dv.rev == stagedRev {
		s.commitRun("Unstaging…", func(ctx context.Context, top string) error { return vcs.Unstage(ctx, top, paths...) }, nil, fx)
		return
	}
	s.commitRun("Staging…", func(ctx context.Context, top string) error { return vcs.Stage(ctx, top, paths...) }, nil, fx)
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
		lines = dv.unpicked()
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
		s.loadDiff(dv.path, dv.rev, fx)
		if fresh := s.diffs[key]; fresh != nil {
			fresh.pos, fresh.at, fresh.atKey, fresh.stepped = dv.pos, dv.at, dv.atKey, dv.stepped
		}
	}
}
