package app

import (
	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/buffer"
)

// Layout IDs of an editor pane's problems indicator (the counts at the
// tab strip's end, as IntelliJ's inspection widget) and its steps.
const (
	idProblemsWidget = "problems.widget"
	idProblemsPrev   = "problems.prev"
	idProblemsNext   = "problems.next"
)

// problemsWidget is the shown file's problems at its tab strip's end: a
// count per severity with its mark (only those it has), a quiet check once
// the server has answered with none, an ellipsis until it first answers and
// while it is long behind the text (heardOf);
// with problems, steps to the previous and next. Nil when no server serves
// the file and nothing found a problem in it.
func (v paneView) problemsWidget() []layout.Node {
	s, f := v.state, v.file
	if v.pane.terminal() != nil || !f.ready() {
		return nil
	}
	items := f.diagnostics.items
	served := s.servingService(f.openFile) != nil
	if len(items) == 0 && !served {
		return nil
	}
	var kids []layout.Node
	var tip string
	switch {
	case len(items) > 0:
		counts := severityCounts(items)
		kids = severityCountNodes(counts)
		tip = countsText(counts) + ": click for the next, ⌥-click for the previous"
	case f.diagnostics.answered && f.heardOf():
		kids = append(kids, kit.Icon(layout.IconCheck, layout.ColorSuccess))
		tip = "No problems"
	default:
		kids = append(kids, layout.Label{Text: "…", Style: subtle})
		tip = "Analyzing…"
	}
	widget := layout.Row{
		NodeBase: layout.NodeBase{ID: v.id(idProblemsWidget), H: layout.Grow(1), PadLeft: 1, PadRight: 1, Gap: 1, NoPadding: true, Tooltip: tip, Box: layout.Box{Round: true, Interactive: len(items) > 0}},
		Align:    layout.AlignCenter,
		Children: kids,
	}
	out := []layout.Node{widget}
	if len(items) > 0 {
		out = append(out,
			kit.Action{ID: v.id(idProblemsPrev), Icon: layout.IconChevronUp, Glyph: "⌃", Tooltip: s.tip("Previous Problem", mPrevProblem)}.Layout(),
			kit.Action{ID: v.id(idProblemsNext), Icon: layout.IconChevronDown, Glyph: "⌄", Tooltip: s.tip("Next Problem", mNextProblem)}.Layout(),
		)
	}
	return out
}

// problemsWidgetClick handles a press on an editor pane's problems
// indicator: the counts step to the next problem (⌥: the previous), the
// chevrons each their way. paneMouse has made the pane active already.
func (s *State) problemsWidgetClick(m flatte.MouseEvent) bool {
	if m.Action != flatte.MousePress {
		return false
	}
	_, base, _ := paneOf(m.Target)
	switch base {
	case idProblemsWidget:
		if m.Mod.Contains(flatte.ModAlt) {
			s.stepProblem(-1)
		} else {
			s.stepProblem(1)
		}
	case idProblemsNext:
		s.stepProblem(1)
	case idProblemsPrev:
		s.stepProblem(-1)
	default:
		return false
	}
	return true
}

// stepProblem moves the caret to the next problem in the file after it (dir
// 1) or the one before it (-1), around the file's end, as IntelliJ's F2
// and ⇧F2 do. The editor takes the keyboard.
func (s *State) stepProblem(dir int) {
	f := s.currentFile()
	if !f.ready() {
		return
	}
	item, ok := f.diagnostics.step(f.doc.Cursor(), dir)
	if !ok {
		s.notice = "No problems in this file"
		return
	}
	s.focus.Select(int(PaneEditor))
	f.doc.SetCursor(buffer.Pos{Line: item.line, Col: item.from}, false)
	s.ensureVisible()
}

// step is the problem after (dir 1) or before (-1) position at, around the
// ends; problems at the same place count once.
func (d *diagnostics) step(at buffer.Pos, dir int) (diagnostic, bool) {
	if len(d.items) == 0 {
		return diagnostic{}, false
	}
	before := func(item diagnostic) bool { return item.line < at.Line || item.line == at.Line && item.from < at.Col }
	after := func(item diagnostic) bool { return item.line > at.Line || item.line == at.Line && item.from > at.Col }
	if dir > 0 {
		for _, item := range d.items {
			if after(item) {
				return item, true
			}
		}
		return d.items[0], true
	}
	for i := len(d.items) - 1; i >= 0; i-- {
		if before(d.items[i]) {
			return d.items[i], true
		}
	}
	return d.items[len(d.items)-1], true
}
