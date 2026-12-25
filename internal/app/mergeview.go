package app

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/codestyle"
	"github.com/lunguini/penne/internal/editor"
	"github.com/lunguini/penne/internal/merge"
	"github.com/lunguini/penne/internal/syntax"
	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/workspace"
)

// The merge view resolves a conflicted file in three columns: ours (what
// the branch had), the result, theirs (what came in). Each conflict is
// accepted from one side, both, neither (the base's lines, or none), or
// edited by hand; Mark Resolved writes the result and stages it. The
// conflicts are read from the file's markers (internal/merge), so a file
// edited in the editor meanwhile shows as it is when the view opens.
const mergePrefix = "\x00merge:"

// Layout IDs of the merge view.
const (
	idMergeBar      = "merge.bar"
	idMergePrev     = "merge.prev"
	idMergeNext     = "merge.next"
	idMergeOurs     = "merge.ours"
	idMergeTheirs   = "merge.theirs"
	idMergeBoth     = "merge.both"
	idMergeIgnore   = "merge.ignore"
	idMergeEdit     = "merge.edit"
	idMergeResolved = "merge.resolved"
	idMergeEditBox  = "merge.editbox"
	idMergeEditText = "merge.edittext"
	idMergeApply    = "merge.apply"
	idMergeCancel   = "merge.cancel"
)

// mergeChoice is how a conflict is resolved.
type mergeChoice uint8

const (
	choiceOpen   mergeChoice = iota // not yet: its markers stay
	choiceOurs                      // ours
	choiceTheirs                    // theirs
	choiceBoth                      // ours, then theirs
	choiceIgnore                    // neither: the base's lines (none without a base)
	choiceEdited                    // typed by hand
)

// mergeView is one file's merge.
type mergeView struct {
	path     string
	loading  bool
	err      error
	segs     []merge.Segment
	style    codestyle.Style      // what the project says of the file
	unit     string               // a level as its own lines have it ("": they do not say)
	ver      workspace.Version    // the file the segments were read from (zero: unsaved edits)
	target   workspace.FileTarget // and where its path led
	whole    bool                 // the markers parsed (false: a half-edited conflict; nothing to choose)
	choices  map[int]mergeChoice
	edited   map[int][]string
	sel      int         // the selected conflict's segment
	past     []mergeStep // the choices before each one made, for Undo
	undone   []mergeStep // and those Undo took back, for Redo
	pos      float64
	editing  bool
	edit     flatui.Textarea
	resolved bool
	staged   bool // and the file staged
	writing  bool // the result is being written

	colors   *syntax.Colors // the file's highlighting, as read (colorizeMerge)
	coloring bool           // a highlighting pass is running
	cols     editor.Columns // its long lines' columns, by file line (columns.go)
}

// mergeStep is a merge's choices at a time, and the conflict then selected.
type mergeStep struct {
	choices map[int]mergeChoice
	edited  map[int][]string
	sel     int
}

func (mv *mergeView) step() mergeStep {
	return mergeStep{maps.Clone(mv.choices), maps.Clone(mv.edited), mv.sel}
}

// choose resolves the selected conflict as choice (lines: as typed by
// hand), a step for Undo.
func (mv *mergeView) choose(choice mergeChoice, lines []string) {
	if was, edited := mv.choices[mv.sel], mv.edited[mv.sel]; was == choice && (choice != choiceEdited || slices.Equal(edited, lines)) {
		return
	}
	mv.past, mv.undone = append(mv.past, mv.step()), nil
	mv.choices[mv.sel] = choice
	if choice == choiceEdited {
		mv.edited[mv.sel] = lines
	}
}

// canStepBack reports a choice for Undo to take back (redo: to make again).
func (mv *mergeView) canStepBack(redo bool) bool {
	from := mv.past
	if redo {
		from = mv.undone
	}
	return len(from) > 0 && !mv.resolved && !mv.writing
}

// stepBack takes the last choice back, or (redo) makes it again, with its
// conflict in view.
func (s *State) stepBack(mv *mergeView, redo bool) {
	if !mv.canStepBack(redo) {
		return
	}
	from, to := &mv.past, &mv.undone
	if redo {
		from, to = to, from
	}
	last := len(*from) - 1
	step := (*from)[last]
	*from, *to = (*from)[:last], append(*to, mv.step())
	mv.choices, mv.edited, mv.sel = step.choices, step.edited, step.sel
	s.revealConflict(mv)
}

func (s *State) shownMerge() *mergeView {
	return pageOf(s.merges, mergePrefix, s.currentPath())
}

func (v paneView) shownMerge() *mergeView {
	return pageOf(v.state.merges, mergePrefix, v.file.path)
}

// conflicts are the segments that are conflicts, by index.
func (mv *mergeView) conflicts() []int {
	var out []int
	for i, sg := range mv.segs {
		if sg.Conflict {
			out = append(out, i)
		}
	}
	return out
}

// open is how many conflicts are not resolved yet.
func (mv *mergeView) open() int {
	n := 0
	for _, i := range mv.conflicts() {
		if mv.choices[i] == choiceOpen {
			n++
		}
	}
	return n
}

// lines is segment i's lines in the result.
func (mv *mergeView) lines(i int) []string {
	sg := mv.segs[i]
	if !sg.Conflict {
		return sg.Common
	}
	switch mv.choices[i] {
	case choiceOurs:
		return sg.Ours
	case choiceTheirs:
		return sg.Theirs
	case choiceBoth:
		return slices.Concat(sg.Ours, sg.Theirs)
	case choiceIgnore:
		return sg.Base
	case choiceEdited:
		return mv.edited[i]
	}
	return sg.Markers()
}

// result is the file as resolved so far.
func (mv *mergeView) result() []string {
	var out []string
	for i := range mv.segs {
		out = append(out, mv.lines(i)...)
	}
	return out
}

// endings are which lines of the result end otherwise than the file's
// first (alternate says it of the file's lines, as the segments were read
// from them): a line taken from the file keeps its ending, one typed by
// hand ends as the line before it. nil when none does.
func (mv *mergeView) endings(alternate []bool) []bool {
	if !slices.Contains(alternate, true) {
		return nil
	}
	var out []bool
	at, last := 0, false // the segment's first line in the file; the last ending given
	take := func(from, n int) {
		for k := from; k < from+n; k++ {
			last = k < len(alternate) && alternate[k]
			out = append(out, last)
		}
	}
	for i, sg := range mv.segs {
		size := len(sg.Markers())
		ours := at + 1
		theirs := at + size - 1 - len(sg.Theirs)
		switch choice := mv.choices[i]; {
		case !sg.Conflict, choice == choiceOpen:
			take(at, size)
		case choice == choiceOurs:
			take(ours, len(sg.Ours))
		case choice == choiceTheirs:
			take(theirs, len(sg.Theirs))
		case choice == choiceBoth:
			take(ours, len(sg.Ours))
			take(theirs, len(sg.Theirs))
		case choice == choiceIgnore:
			take(ours+len(sg.Ours)+1, len(sg.Base))
		default:
			for range mv.lines(i) {
				out = append(out, last)
			}
		}
		at += size
	}
	return out
}

// openMerge shows path's merge view, reading its conflicts afresh unless
// they are being resolved there already.
func (s *State) openMerge(path string, fx flatte.Effects[State]) {
	if s.merges == nil {
		s.merges = map[string]*mergeView{}
	}
	if mv, ok := s.merges[path]; !ok || mv.err != nil || mv.resolved {
		s.loadMerge(path, fx)
	}
	s.openTab(mergePrefix+path, true, fx)
	s.focus.Select(int(PaneEditor))
}

// loadMerge reads path's conflicts: from its buffer when it has unsaved
// edits, else from the disk off the loop (a clean buffer may be behind
// it). Read again, a conflict that is the same keeps its resolution.
func (s *State) loadMerge(path string, fx flatte.Effects[State]) {
	mv := &mergeView{path: path, loading: true, choices: map[int]mergeChoice{}, edited: map[int][]string{}}
	old := s.merges[path]
	s.merges[path] = mv
	land := func(mv *mergeView, lines []string) {
		mv.loading = false
		mv.segs, mv.whole = merge.Parse(lines)
		lang, _ := s.languageFor(path)
		text := buffer.New(lines)
		mv.colors, mv.unit = colorsFor(path, text, lang), fileIndentUnit(text, lang)
		if c := mv.conflicts(); len(c) > 0 {
			mv.sel = c[0]
		}
		if old != nil && !old.resolved {
			mv.keepChoices(old)
		}
	}
	if f := s.files[path]; f.ready() && f.doc.Dirty() {
		land(mv, f.doc.Text().LinesRange(nil, 0, f.doc.Lines()))
		s.colorizeMerge(fx)
		return
	}
	root := s.root
	var style codestyle.Style
	flatte.Latest(fx, "merge.load:"+path,
		func(context.Context) (workspace.File, error) {
			style = codestyle.NewReader().For(onDisk(root, path))
			return readIn(root, path)
		},
		func(s *State, f workspace.File, err error) {
			if s.root != root || s.merges[path] != mv {
				return
			}
			mv.style = style
			if err != nil {
				mv.loading, mv.err = false, err
				return
			}
			mv.ver, mv.target = f.Version, f.Target
			land(mv, f.Lines)
			s.colorizeMerge(fx)
		})
}

// rowLine is the line of the file as read that merge row r shows first
// (its common line, else one of its sides'): where its highlighting is
// wanted. -1 for none.
func (mv *mergeView) rowLine(r mergeRow) int {
	sg := mv.segs[r.seg]
	if !sg.Conflict {
		if r.k < len(sg.Common) {
			return sg.CommonLine(r.k)
		}
		return -1
	}
	if r.k < len(sg.Ours) {
		return sg.OursLine(r.k)
	}
	if r.k < len(sg.Theirs) {
		return sg.TheirsLine(r.k)
	}
	return mv.resultLine(r.seg, r.k)
}

// resultLine is the file's line the result column's k-th line of conflict
// seg is, by what it shows (-1: a marker or a line typed by hand).
func (mv *mergeView) resultLine(seg, k int) int {
	sg := mv.segs[seg]
	switch mv.choices[seg] {
	case choiceOurs:
		return sg.OursLine(k)
	case choiceTheirs:
		return sg.TheirsLine(k)
	case choiceBoth:
		if k < len(sg.Ours) {
			return sg.OursLine(k)
		}
		return sg.TheirsLine(k - len(sg.Ours))
	case choiceIgnore:
		if !sg.HasBase || k >= len(sg.Base) {
			return -1
		}
		return sg.BaseLine(k)
	case choiceEdited:
		return -1
	}
	return sg.MarkersLine(k) // open: as git wrote it
}

// spans is the highlighting of the file's line n (none for -1, or past
// largeLineChars: plain, as the editor draws a line that long).
func (mv *mergeView) spans(n int, line string) []syntax.Span {
	if mv.colors == nil || n < 0 || len(line) > largeLineChars {
		return nil
	}
	return mv.colors.Line(n)
}

// part is the part of the file's line at, whose text is line, to draw in cw
// cells: the columns in view of a long line, else all of it. A line that is
// not the file's (typed by hand: at < 0) is read from its start.
func (mv *mergeView) part(tabs editor.Tabs, at int, line string, cw int) (from, to, col int) {
	if at < 0 {
		return 0, tabs.ColAt(line, cw+partSlack), 0
	}
	return mv.cols.Part(tabs, at, line, 0, cw+partSlack)
}

// colorizeMerge highlights the shown merge view's file chunk by chunk, as
// colorizeDiff does a diff's sides: near the rows in view first.
func (s *State) colorizeMerge(fx flatte.Effects[State]) {
	mv := s.shownMerge()
	if mv == nil || mv.loading || mv.err != nil || mv.coloring || mv.colors == nil {
		return
	}
	rows := mv.mergeRows()
	near := -1
	for _, r := range rows[min(max(int(mv.pos), 0), len(rows)):] {
		if near = mv.rowLine(r); near >= 0 {
			break
		}
	}
	if near < 0 {
		return
	}
	mv.colors.Forget(near)
	jobs := mv.colors.Want(near, passLines)
	if len(jobs) == 0 {
		return
	}
	mv.coloring = true
	c, path, lang := mv.colors, mv.path, mv.colors.Language()
	flatte.Go(fx, "merge.highlight",
		func(context.Context) (map[uint64][][]syntax.Span, error) {
			return syntax.RunJobsForLanguage(path, lang, jobs, nil), nil
		},
		func(s *State, res map[uint64][][]syntax.Span, _ error) {
			if mv.colors != c {
				return // loaded again meanwhile
			}
			mv.coloring = false
			c.Apply(jobs, res)
			s.colorizeMerge(fx)
		})
}

// keepChoices takes old's resolutions of the conflicts mv still has, in
// their order.
func (mv *mergeView) keepChoices(old *mergeView) {
	was := old.conflicts()
	for _, i := range mv.conflicts() {
		at := slices.IndexFunc(was, func(j int) bool { return slices.Equal(old.segs[j].Markers(), mv.segs[i].Markers()) })
		if at < 0 {
			continue
		}
		j := was[at]
		was = was[at+1:]
		if c := old.choices[j]; c != choiceOpen {
			mv.choices[i] = c
			if c == choiceEdited {
				mv.edited[i] = old.edited[j]
			}
		}
	}
	if mv.open() > 0 && mv.choices[mv.sel] != choiceOpen {
		mv.sel = mv.conflicts()[slices.IndexFunc(mv.conflicts(), func(i int) bool { return mv.choices[i] == choiceOpen })]
	}
}

// dropMerge forgets a merge view whose tab closed.
func (s *State) dropMerge(tab string) {
	if p, ok := s.closedPage(mergePrefix, tab); ok {
		delete(s.merges, p)
	}
}

// stepConflict selects the next (d 1) or previous (-1) open conflict, with
// none open the one beside the selected, and scrolls to it.
func (s *State) stepConflict(mv *mergeView, d int) {
	cs := mv.conflicts()
	if len(cs) == 0 {
		return
	}
	at := slices.Index(cs, mv.sel)
	beside := func(k int) int { return cs[((at+d*k)%len(cs)+len(cs))%len(cs)] }
	if mv.choices[mv.sel] != choiceOpen {
		mv.sel = beside(1)
	}
	for k := 1; k < len(cs); k++ {
		if i := beside(k); mv.choices[i] == choiceOpen {
			mv.sel = i
			break
		}
	}
	s.revealConflict(mv)
}

// resolve resolves the selected conflict as choice, then goes on to the
// next open one.
func (s *State) resolve(mv *mergeView, choice mergeChoice) {
	if mv.sel < 0 || mv.sel >= len(mv.segs) || !mv.segs[mv.sel].Conflict || mv.resolved {
		return
	}
	mv.choose(choice, nil)
	if mv.open() > 0 {
		s.stepConflict(mv, 1)
	}
}

// startMergeEdit opens the selected conflict's result in a text area.
func (s *State) startMergeEdit(mv *mergeView) {
	if mv.sel < 0 || mv.sel >= len(mv.segs) || !mv.segs[mv.sel].Conflict || mv.resolved {
		return
	}
	mv.editing = true
	mv.edit = flatui.Textarea{}
	mv.edit.SetSoftWrap(false)
	mv.edit.SetValue(strings.Join(mv.lines(mv.sel), "\n"))
}

func (s *State) applyMergeEdit(mv *mergeView) {
	mv.editing = false
	text := mv.edit.Value()
	lines := strings.Split(text, "\n")
	if text == "" {
		lines = nil
	}
	mv.choose(choiceEdited, lines)
}

// mergeEditing reports the shown merge's text area open.
func (s *State) mergeEditing() *mergeView {
	if mv := s.shownMerge(); mv != nil && mv.editing && s.focused() == PaneEditor {
		return mv
	}
	return nil
}

// markResolved writes the result and stages it; with conflicts still open
// it asks first (their markers stay in the file).
func (s *State) markResolved(mv *mergeView, fx flatte.Effects[State]) {
	if s.commit.busy != "" || mv.resolved || mv.loading || mv.err != nil {
		return
	}
	if f := s.files[mv.path]; f.ready() && f.doc.Dirty() {
		s.notice = "Save or revert " + baseName(mv.path) + " in its tab first: its unsaved edits would be lost"
		return
	}
	if n := mv.open(); n > 0 {
		open, button := "Their conflict markers stay in the file. Mark it resolved anyway?", "Mark Resolved"
		if s.waitedFor(mergePrefix + mv.path) {
			open, button = "Their conflict markers stay in the file, and the command waiting is told it is not resolved. Write it anyway?", "Write"
		}
		s.alert(fx, "merge.resolve-open", flatte.AlertDialog{
			Title:   strconv.Itoa(n) + " " + pluralWord(n, "conflict is", "conflicts are") + " not resolved",
			Message: open,
			Buttons: []string{button, "Cancel"},
		}, func(s *State, button int, err error) {
			if err == nil && button == 0 && s.merges[mv.path] == mv {
				s.writeResolved(mv, fx)
			}
		})
		return
	}
	s.writeResolved(mv, fx)
}

// stagesMerge reports whether resolving mv stages the file: not for a
// command that waits for it (git mergetool stages it itself), nor with no
// repository open.
func (s *State) stagesMerge(mv *mergeView) bool {
	return s.commitTop() != "" && !s.waitedFor(mergePrefix+mv.path)
}

// writeResolved writes the result to the file (a clean tab takes it from
// the disk) and stages it. A file changed since its conflicts were read
// keeps its newer text: it asks to read them again.
func (s *State) writeResolved(mv *mergeView, fx flatte.Effects[State]) {
	if mv.writing {
		return
	}
	if s.stagesMerge(mv) && s.gitBusy() {
		s.notice = "Wait for the git operation under way to finish."
		return
	}
	lines := mv.result()
	mv.writing = true
	s.changeFile("Resolve Conflicts", diskEdit{
		disk: s.diskPath(mv.path), expected: true, expectedVersion: mv.ver, expectedTarget: mv.target,
		change: func(was buffer.Text) (buffer.Text, error) {
			return buffer.NewFile(lines, was.CRLF(), was.Final(), mv.endings(was.AlternateEndings())), nil
		},
	}, fx, func(s *State, d *diskWritten, err error) {
		mv.writing = false
		switch open := s.merges[mv.path] == mv; {
		case errors.Is(err, workspace.ErrChangedOnDisk), errors.Is(err, workspace.ErrMoved):
			if open {
				s.confirmReadMerge(mv, fx)
			}
		case err != nil:
			s.notice = "Resolve was not done: " + err.Error()
		default:
			mv.ver, mv.target = d.saved.Version, d.saved.Target
			s.stageResolved(mv, fx)
		}
	})
}

// stageResolved stages mv's file, now that it has the result, and ends the
// merge view's work.
func (s *State) stageResolved(mv *mergeView, fx flatte.Effects[State]) {
	done := func(s *State, fx flatte.Effects[State]) {
		mv.resolved = true
		if f := s.files[mv.path]; f != nil {
			s.checkDisk([]*openFile{f}, fx)
		}
		s.notice = "Resolved " + baseName(mv.path)
		if tab := mergePrefix + mv.path; s.waitedFor(tab) {
			s.closeTab(tab, fx) // which tells the command
		}
	}
	if !s.stagesMerge(mv) {
		done(s, fx)
		return
	}
	disk := onDisk(s.root, mv.path)
	s.commitRunAt(s.commitTop(), "Resolving "+baseName(mv.path)+"…", func(ctx context.Context, top string) error {
		rel, ok := within(realPath(top), realPath(disk))
		if !ok {
			return errors.New("the file is not in the repository")
		}
		return vcs.Stage(ctx, top, rel)
	}, func(s *State, fx flatte.Effects[State]) {
		mv.staged = true
		done(s, fx)
	}, fx)
}

// confirmReadMerge asks to read the conflicts again: the file changed
// since, so nothing was written over it.
func (s *State) confirmReadMerge(mv *mergeView, fx flatte.Effects[State]) {
	s.notice = baseName(mv.path) + " changed since its conflicts were read: nothing was written"
	s.alert(fx, "merge.stale", flatte.AlertDialog{
		Title:   baseName(mv.path) + " changed since its conflicts were read",
		Message: "Nothing was written. Read it again: conflicts that are still the same keep their resolution.",
		Buttons: []string{"Read Again", "Cancel"},
	}, func(s *State, button int, err error) {
		if err == nil && button == 0 && s.merges[mv.path] == mv {
			s.notice = ""
			s.loadMerge(mv.path, fx)
		}
	})
}

// mergeRow is one row of the three columns: a line of segment seg (k-th
// of its rows), each side's line or none (-1).
type mergeRow struct {
	seg, k int
}

// mergeRows lays the segments out: common lines once, a conflict as tall
// as its tallest column.
func (mv *mergeView) mergeRows() []mergeRow {
	var rows []mergeRow
	for i, sg := range mv.segs {
		h := len(sg.Common)
		if sg.Conflict {
			h = max(len(sg.Ours), len(sg.Theirs), len(mv.lines(i)), 1)
		}
		for k := range h {
			rows = append(rows, mergeRow{seg: i, k: k})
		}
	}
	return rows
}

// revealConflict scrolls the selected conflict into view, with a little
// context above it.
func (s *State) revealConflict(mv *mergeView) {
	rows := mv.mergeRows()
	i := slices.IndexFunc(rows, func(r mergeRow) bool { return r.seg == mv.sel })
	if i < 0 {
		return
	}
	view := max(s.editorRows-1, 1)
	if float64(i) < mv.pos || float64(i) >= mv.pos+float64(view)-2 {
		mv.pos = float64(max(i-diffContext, 0))
	}
	s.clampMerge(mv)
}

func (s *State) clampMerge(mv *mergeView) {
	end := float64(max(len(mv.mergeRows())-max(s.editorRows-1, 1), 0))
	mv.pos = math.Max(0, math.Min(mv.pos, end))
}

// mergeBodyClick selects the conflict under a press at y (rows from the
// body's top), at x (cells from its left) of a body w wide; a double
// click on its ours or theirs column accepts that side.
func (s *State) mergeBodyClick(mv *mergeView, x, y float64, w, clicks int) {
	rows := mv.mergeRows()
	i := int(math.Floor(mv.pos+y)) - 1 // the column titles are the first row
	if i < 0 || i >= len(rows) || !mv.segs[rows[i].seg].Conflict {
		return
	}
	mv.sel = rows[i].seg
	if clicks != 2 {
		return
	}
	switch third := int(x) * 3 / max(w, 1); third {
	case 0:
		s.resolve(mv, choiceOurs)
	case 2:
		s.resolve(mv, choiceTheirs)
	}
}

// mergeKey: ↑↓ move between conflicts, ← takes ours, → theirs, B both,
// I neither, E or Enter edits; in the text area, Esc cancels and ⌘↩
// applies.
func (s *State) mergeKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	mv := s.shownMerge()
	if mv == nil {
		return false
	}
	if mv.editing {
		return s.mergeEditKey(mv, k, fx)
	}
	switch {
	case k.Key == flatte.KeyUp:
		s.stepConflict(mv, -1)
	case k.Key == flatte.KeyDown:
		s.stepConflict(mv, 1)
	case k.Key == flatte.KeyLeft && k.Mod == 0:
		s.resolve(mv, choiceOurs)
	case k.Key == flatte.KeyRight && k.Mod == 0:
		s.resolve(mv, choiceTheirs)
	case k.Key == flatte.KeyEnter && k.Mod == 0:
		s.startMergeEdit(mv)
	case k.Key == flatte.KeyCharacter && k.Mod == 0:
		switch k.Rune {
		case 'b':
			s.resolve(mv, choiceBoth)
		case 'i':
			s.resolve(mv, choiceIgnore)
		case 'e':
			s.startMergeEdit(mv)
		default:
			return false
		}
	default:
		return false
	}
	return true
}

// mergeEditKey gives the text area its keys (Textarea.Handle): Esc
// cancels, ⌘↩ applies (State.applies), Tab is a level of the file's indentation.
func (s *State) mergeEditKey(mv *mergeView, k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	switch {
	case k.Key == flatte.KeyEscape:
		mv.editing = false
	case s.applies(k):
		s.applyMergeEdit(mv)
	case k.Key == flatte.KeyTab && k.Mod == 0:
		unit := s.mergeIndent(mv)
		if unit != "\t" { // to the next stop, as in the editor
			line := strings.Split(mv.edit.Value(), "\n")[mv.edit.Row()]
			unit = unit[s.tabsAt(mv.path, mv.style).DisplayCol(line, mv.edit.Col())%len(unit):]
		}
		s.areaEvent(idMergeEditText, &mv.edit, flatte.PasteEvent{Text: unit}, fx)
	default:
		s.areaEvent(idMergeEditText, &mv.edit, k, fx)
	}
	return true // the text area keeps every key while it is open
}

// mergeIndent is a level of indentation in the file mv merges.
func (s *State) mergeIndent(mv *mergeView) string {
	if f := s.files[mv.path]; f.ready() {
		return s.indentOf(f)
	}
	if n, ok := s.restore.indents[mv.path]; ok {
		return indentUnitOf(n)
	}
	lang, _ := s.languageFor(mv.path)
	return s.indentBy(lang, mv.style, func() string { return mv.unit })
}

// mergeClick runs the merge view's buttons.
func (s *State) mergeClick(m flatte.MouseEvent, fx flatte.Effects[State]) bool {
	mv := s.shownMerge()
	if mv == nil || !strings.HasPrefix(m.Target, "merge.") {
		return false
	}
	if m.Button != flatte.MouseLeft || m.Action != flatte.MousePress {
		return true
	}
	s.focus.Select(int(PaneEditor))
	switch m.Target {
	case idMergePrev:
		s.stepConflict(mv, -1)
	case idMergeNext:
		s.stepConflict(mv, 1)
	case idMergeOurs:
		s.resolve(mv, choiceOurs)
	case idMergeTheirs:
		s.resolve(mv, choiceTheirs)
	case idMergeBoth:
		s.resolve(mv, choiceBoth)
	case idMergeIgnore:
		s.resolve(mv, choiceIgnore)
	case idMergeEdit:
		s.startMergeEdit(mv)
	case idMergeResolved:
		s.markResolved(mv, fx)
	case idMergeApply:
		s.applyMergeEdit(mv)
	case idMergeCancel:
		mv.editing = false
	case idMergeEditText:
		s.areaEvent(idMergeEditText, &mv.edit, m, fx)
	}
	return true
}

// mergeBarAt is the strip over the merge: how many conflicts are left,
// stepping between them, resolving the selected one, Mark Resolved.
func (s *State) mergeBarAt(v paneView, mv *mergeView, g bool) layout.Node {
	h := layout.Fixed(1)
	if g {
		h = layout.BarSize()
	}
	n, open := len(mv.conflicts()), mv.open()
	tip := strconv.Itoa(n-open) + " of " + strconv.Itoa(n) + " " + pluralWord(n, "conflict", "conflicts") + " resolved"
	what := strconv.Itoa(open) + " " + pluralWord(open, "conflict", "conflicts") + " left"
	switch {
	case mv.resolved:
		what = "Resolved"
		if mv.staged {
			what = "Resolved and staged"
		}
	case open == 0:
		what = "All resolved: mark the file resolved"
	}
	button := func(id, label, tip string) layout.Node {
		return diffBarTextButton(v.id(id), diffBarAction{id: id, label: label, tip: tip}, g)
	}
	kids := []layout.Node{layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1), Tooltip: tip}, Text: what, Style: subtle, Truncate: true}}
	if !mv.resolved && n > 0 {
		kids = append(kids,
			diffBarIconButton(v.id(idMergePrev), "↑", s.tip("Previous conflict", mPrevChange)),
			diffBarIconButton(v.id(idMergeNext), "↓", s.tip("Next conflict", mNextChange)),
		)
	}
	if !mv.resolved {
		writes := "Write the result and stage the file"
		if !s.stagesMerge(mv) {
			writes = "Write the result"
		}
		resolved := layout.Button{NodeBase: layout.NodeBase{ID: v.id(idMergeResolved), PadLeft: 1, PadRight: 1, H: layout.Fixed(1), Tooltip: writes}, Label: "Mark Resolved", Default: open == 0, Disabled: s.commit.busy != ""}
		if g {
			resolved.H = layout.ControlSize()
		}
		kids = append(kids, resolved)
	}
	bar := layout.Row{NodeBase: layout.NodeBase{ID: v.id(idMergeBar), H: h, PadLeft: 1, PadRight: 1, Gap: 1}, Align: layout.AlignCenter, Children: kids}
	if mv.resolved || n == 0 {
		return bar
	}
	// The selected conflict's choices, on a strip of their own.
	choices := barLines(g, layout.NodeBase{H: h, PadLeft: 1, PadRight: 1, Gap: 1},
		layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: "This conflict:", Style: subtle, Truncate: true}, leastText("This conflict:", subtle),
		button(idMergeOurs, "Ours", "Accept ours for this conflict  ←"),
		button(idMergeTheirs, "Theirs", "Accept theirs for this conflict  →"),
		button(idMergeBoth, "Both", "Ours, then theirs  B"),
		button(idMergeIgnore, "Ignore", "Neither side: the lines both started from  I"),
		button(idMergeEdit, "Edit…", "Write this conflict's result by hand  E"),
	)
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Children: []layout.Node{bar, hrule(g), choices}}
}

// mergeBodyAt is the three columns' visible rows.
func (s *State) mergeBodyAt(v paneView, mv *mergeView, p *theme.Palette) layout.Node {
	switch {
	case mv.loading:
		return note("Reading conflicts…")
	case mv.err != nil:
		return note(mv.err.Error())
	case len(mv.conflicts()) == 0 && !mv.whole:
		return emptyState("Conflict markers do not match", "A conflict in "+baseName(mv.path)+" was edited part way. Finish it in the file, then mark it resolved from the Commit pane.", false)
	case len(mv.conflicts()) == 0:
		return emptyState("No conflicts", baseName(mv.path)+" has no conflict markers. Mark it resolved from the Commit pane when it is right.", false)
	}
	w := max(v.body.W, 30)
	col := (w - 2) / 3
	dc := diffColorsOf(p)
	pal := codePaletteOf(p)
	starts, gw := mv.columnStarts()
	if col < mergeNumbersWidth {
		gw = 0
	}
	// code is a line of a column: its number in that column (0: none), then
	// its text.
	code := func(line string, at, number int, bg color.Color, quiet bool, cw int) string {
		lead := ""
		if gw > 0 {
			lead = strings.Repeat(" ", gw+1)
			if number > 0 {
				lead = fmt.Sprintf("%*d ", gw, number)
			}
			gutter := pal.gutter
			if bg != nil {
				gutter = gutter.Background(bg)
			}
			lead, cw = gutter.Render(lead), cw-gw-1
		}
		return lead + s.mergeCode(mv, p, pal, line, at, bg, quiet, cw)
	}
	head := lipgloss.NewStyle().Foreground(p.TextSecondary).Bold(true)
	first := mv.segs[mv.conflicts()[0]]
	title := func(text string, cw int) string { return fitCells(head.Render(" "+text), nil, cw) }
	out := []string{title("Ours · "+labelOr(first.OursLabel, "HEAD"), col) + " " + title("Result", col) + " " + title("Theirs · "+labelOr(first.TheirsLabel, "incoming"), w-2*col-2)}
	rows := mv.mergeRows()
	n := v.rows
	if n <= 0 {
		n = maxRenderedLines
	}
	top := int(mv.pos)
	frac := mv.pos - float64(top)
	if frac > 0 {
		n++
	}
	var open color.Color = p.WarningTint
	for _, r := range rows[top:min(top+n-1, len(rows))] {
		sg := mv.segs[r.seg]
		if !sg.Conflict {
			line := sg.Common[r.k]
			cell := func(column, cw int) string {
				return fitCells(" "+code(line, sg.CommonLine(r.k), starts[r.seg][column]+r.k, nil, false, cw-1), nil, cw)
			}
			out = append(out, cell(0, col)+" "+cell(1, col)+" "+cell(2, w-2*col-2))
			continue
		}
		choice := mv.choices[r.seg]
		side := func(column int, lines []string, at func(int) int, taken bool, cw int) string {
			bg := open
			switch {
			case choice == choiceOpen:
			case taken:
				bg = dc.add
			default:
				bg = nil
			}
			text, line, number := "", -1, 0
			if r.k < len(lines) {
				text, line, number = lines[r.k], at(r.k), starts[r.seg][column]+r.k
			}
			if bg != nil && r.k >= len(lines) {
				bg = dc.empty
			}
			return fitCells(s.mergeMark(mv, r, bg, p)+code(text, line, number, bg, bg == nil, cw-1), bg, cw)
		}
		resultBG := open
		if choice != choiceOpen {
			resultBG = dc.add
		}
		result := mv.lines(r.seg)
		mid := ""
		if r.k < len(result) {
			mid = result[r.k]
		}
		center := fitCells(s.mergeMark(mv, r, resultBG, p)+code(mid, mv.resultLine(r.seg, r.k), starts[r.seg][1]+r.k, resultBG, false, col-1), resultBG, col)
		if r.k >= len(result) {
			center = fitCells(s.mergeMark(mv, r, dc.empty, p), dc.empty, col)
		}
		out = append(out,
			side(0, sg.Ours, sg.OursLine, choice == choiceOurs || choice == choiceBoth, col)+" "+
				center+" "+
				side(2, sg.Theirs, sg.TheirsLine, choice == choiceTheirs || choice == choiceBoth, w-2*col-2))
	}
	return layout.Text{String: strings.Join(out, "\n"), OffsetY: frac}
}

// mergeNumbersWidth is the narrowest column with line numbers.
const mergeNumbersWidth = 28

// columnStarts are the numbers of each segment's first line in the three
// columns (ours, the result, theirs), and how many digits the last needs.
func (mv *mergeView) columnStarts() ([][3]int, int) {
	starts, next := make([][3]int, len(mv.segs)), [3]int{1, 1, 1}
	for i, sg := range mv.segs {
		starts[i] = next
		ours, theirs := len(sg.Ours), len(sg.Theirs)
		if !sg.Conflict {
			ours, theirs = len(sg.Common), len(sg.Common)
		}
		next[0], next[1], next[2] = next[0]+ours, next[1]+len(mv.lines(i)), next[2]+theirs
	}
	return starts, len(strconv.Itoa(max(next[0], next[1], next[2]) - 1))
}

// mergeCode is a line of the merge view as the editor draws it (tabs to the
// editor's stops) on bg, in cw cells; a side not taken muted. Of a long
// line, what fits (part).
func (s *State) mergeCode(mv *mergeView, p *theme.Palette, pal codePalette, line string, at int, bg color.Color, quiet bool, cw int) string {
	tabs := s.tabsAt(mv.path, mv.style)
	st := codeStyle{kinds: pal.kinds, line: bg, tabs: tabs}
	if quiet { // one color: what it says matters less than that it is not taken
		muted := fg(p.TextMuted)
		st.base, st.kinds = &muted, nil
	}
	from, to, col := mv.part(tabs, at, line, cw)
	return renderRange(line, from, to, col, mv.spans(at, line), lineSel{}, st)
}

// mergeMark is a conflict row's first cell: a bar on the selected one.
func (s *State) mergeMark(mv *mergeView, r mergeRow, bg color.Color, p *theme.Palette) string {
	st := lipgloss.NewStyle()
	if bg != nil {
		st = st.Background(bg)
	}
	if r.seg != mv.sel {
		return st.Render(" ")
	}
	return st.Foreground(p.Info).Render("▌")
}

// labelOr is a conflict marker's label, or def without one.
func labelOr(label, def string) string {
	if label == "" {
		return def
	}
	return label
}

// mergeEditPanel is the text area over the merge view for the selected
// conflict's result.
func (s *State) mergeEditPanel(frameW int, g bool) layout.Node {
	mv := s.mergeEditing()
	if mv == nil {
		return nil
	}
	in := mv.edit.Layout(idMergeEditText, true)
	in.W, in.H = layout.Grow(1), layout.Fixed(10)
	h := layout.Fixed(1)
	if g {
		h = layout.ControlSize()
	}
	return kit.Popover{
		ID: idMergeEditBox, Anchor: s.id(idMergeBar), Width: popoverWidth(frameW, 90, 30),
		Header: []layout.Node{layout.Label{Text: "The conflict's result", Style: layout.TextStyle{Role: layout.TextStrong}}, &layout.Spacer{NodeBase: layout.NodeBase{W: layout.Grow(1)}}, layout.Label{Text: applyKeys(g) + " applies, Esc cancels", Style: subtle}},
		Children: []layout.Node{
			layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), PadLeft: 1, PadRight: 1, Gap: 1, PadBottom: 1}, Children: []layout.Node{
				in,
				layout.Row{NodeBase: layout.NodeBase{H: h, Gap: 1}, Align: layout.AlignCenter, Children: []layout.Node{
					&layout.Spacer{NodeBase: layout.NodeBase{W: layout.Grow(1)}},
					layout.Button{NodeBase: layout.NodeBase{ID: idMergeCancel, PadLeft: 1, PadRight: 1}, Label: "Cancel"},
					layout.Button{NodeBase: layout.NodeBase{ID: idMergeApply, PadLeft: 1, PadRight: 1}, Label: "Apply", Default: true},
				}},
			}},
		},
	}.Layout()
}
