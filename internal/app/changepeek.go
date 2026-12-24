package app

import (
	"slices"
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/editor"
)

// The popover of a change marker: what the lines were, with Revert, Copy
// and Show Diff, and the way to the change before and after. A press on the
// marker opens it, or Peek Change for the change at the caret. Any key that
// is not its own closes it and goes on to the code.

const (
	idPeek       = "peek"
	idPeekAnchor = "peek.anchor"
	idPeekPrev   = "peek.prev"
	idPeekNext   = "peek.next"
	idPeekRevert = "peek.revert"
	idPeekCopy   = "peek.copy"
	idPeekDiff   = "peek.diff"

	peekCols  = 72
	peekLines = 12 // old lines shown; the diff has the rest
)

// changePeek is the open popover: change c of file's text at version.
type changePeek struct {
	file    *openFile // nil: closed
	pane    int
	version uint64
	c       editor.Hunk
	focus   string         // the control with the keyboard ("": none yet)
	cols    editor.Columns // HEAD's long lines' columns, by line (columns.go)
}

// valid reports whether the popover still says what is there.
func (p *changePeek) valid(s *State) bool {
	return p.file != nil && p.pane == s.pane && s.showsFile(p.file) && p.file.ready() && p.file.doc.Version() == p.version
}

// openPeek opens the popover of change i of the file shown; keyboard gives
// it the keys at once.
func (s *State) openPeek(i int, keyboard bool) {
	f := s.currentFile().openFile
	if !f.ready() || i < 0 || i >= len(f.marks.changes) || f.marks.version != f.doc.Version() {
		return
	}
	s.closeQuickFix()
	s.closeCompletion()
	s.closeDocInfo()
	s.closeOverlay()
	focus := ""
	if keyboard {
		focus = idPeekRevert
	}
	s.peek = changePeek{file: f, pane: s.pane, version: f.doc.Version(), c: f.marks.changes[i], focus: focus}
}

// peekAtCaret is Peek Change.
func (s *State) peekAtCaret() {
	if i := s.changeAtCaret(); i >= 0 {
		s.openPeek(i, true)
	}
}

// old are HEAD's lines the change replaced.
func (p *changePeek) old() []string { return p.file.marks.base[p.c.A0:p.c.A1] }

// peekStops are the controls Tab goes through.
func (p *changePeek) peekStops() []string {
	stops := []string{idPeekRevert, idPeekCopy, idPeekDiff, idPeekPrev, idPeekNext}
	if p.c.Added() {
		stops = slices.Delete(stops, 1, 2) // nothing to copy
	}
	return stops
}

func (s *State) peekPress(id string, fx flatte.Effects[State]) {
	p := s.peek
	switch id {
	case idPeekPrev:
		s.stepPeek(-1)
	case idPeekNext:
		s.stepPeek(1)
	case idPeekRevert:
		s.peek = changePeek{}
		s.revertChange(p.file, p.c, fx)
	case idPeekCopy:
		s.peek = changePeek{}
		fx.SetClipboard(strings.Join(p.old(), "\n") + "\n")
	case idPeekDiff:
		s.peek = changePeek{}
		s.showChangeInDiff(p.file, p.c, fx)
	}
}

// stepPeek takes the popover to the next (d 1) or previous (-1) change.
func (s *State) stepPeek(d int) {
	m := &s.peek.file.marks
	i := slices.IndexFunc(m.changes, func(c editor.Hunk) bool { return c.B0 >= s.peek.c.B0 })
	if i < 0 {
		i = len(m.changes)
	}
	if i += d; i < 0 {
		s.notice = "No more changes above"
		return
	} else if i >= len(m.changes) {
		s.notice = "No more changes below"
		return
	}
	s.showLineChange(s.peek.file, i)
	s.peek.c = m.changes[i]
	if !slices.Contains(s.peek.peekStops(), s.peek.focus) {
		s.peek.focus = ""
	}
}

// showChangeInDiff opens f's diff against HEAD at change c.
func (s *State) showChangeInDiff(f *openFile, c editor.Hunk, fx flatte.Effects[State]) {
	s.openDiffTab(f.path, "HEAD", false, false, fx)
	dv := s.diffs[diffKey(f.path, "HEAD")]
	if dv == nil {
		return
	}
	line, sideB := c.B0, true
	if c.Deleted() {
		line, sideB = c.A0, false
	}
	if from, ver := s.diffSourceOf(dv); dv.computed && dv.pending == nil && dv.from == from && dv.ver == ver {
		s.jumpToDiffLine(dv, line, sideB)
		return
	}
	dv.jump = &diffJump{line: line, sideB: sideB}
}

// peekKey handles the popover's keys; false lets one go on to the code.
func (s *State) peekKey(k flatte.KeyEvent, fx flatte.Effects[State]) bool {
	p := &s.peek
	stops := p.peekStops()
	arrow := p.focus != "" && k.Mod == 0
	for _, id := range []string{mNextChange, mPrevChange, mPeekChange, mRevertChange} {
		if s.is(k, id) {
			return s.peekCommand(id, fx)
		}
	}
	switch {
	case k.Key == flatte.KeyEscape && k.Mod == 0:
		s.peek = changePeek{}
	case k.Key == flatte.KeyTab && (k.Mod == 0 || k.Mod == flatte.ModShift):
		if p.focus == "" && k.Mod == 0 {
			p.focus = stops[0]
		} else {
			p.focus = nextStop(stops, p.focus, k.Mod == flatte.ModShift)
		}
	case arrow && (k.Key == flatte.KeyLeft || k.Key == flatte.KeyRight):
		p.focus = nextStop(stops, p.focus, k.Key == flatte.KeyLeft)
	case arrow && (k.Key == flatte.KeyEnter || k.Key == flatte.KeyCharacter && k.Rune == ' '):
		s.peekPress(p.focus, fx)
	default:
		s.peek = changePeek{}
		return false
	}
	return true
}

// peekCommand is a command that means the change shown, which need not be
// the caret's: a press on its marker opened it.
func (s *State) peekCommand(id string, fx flatte.Effects[State]) bool {
	switch id {
	case mNextChange:
		s.stepPeek(1)
	case mPrevChange:
		s.stepPeek(-1)
	case mPeekChange:
		s.peek = changePeek{}
	case mRevertChange:
		s.peekPress(idPeekRevert, fx)
	default:
		return false
	}
	return true
}

func (s *State) peekMouse(m flatte.MouseEvent, fx flatte.Effects[State]) {
	if m.Button != flatte.MouseLeft || m.Action != flatte.MousePress {
		return
	}
	_, base, other := paneOf(m.Target)
	if i, ok := rowOf(base, idMarkPrefix); ok && !other {
		if m.Clicks > 1 {
			return
		}
		same := i < len(s.peek.file.marks.changes) && s.peek.file.marks.changes[i] == s.peek.c
		s.peek = changePeek{}
		if !same { // a second press on its own marker closes it
			s.openPeek(i, false)
		}
		return
	}
	switch {
	case m.Target == idPeek:
	case strings.HasPrefix(m.Target, idPeek+"."):
		s.peekPress(m.Target, fx)
	default:
		s.peek = changePeek{}
	}
}

// peekView draws the popover under the change's last line in view.
func (s *State) peekView(kids []layout.Node, frameW int, g bool, pal *theme.Palette) []layout.Node {
	p := &s.peek
	v, f := s.paneView(p.pane), p.file
	n := f.doc.Lines()
	y := 0.0
	for k, line := range v.rowLines() {
		if line < markLine(p.c, n) || line > markLast(p.c, n) || k >= max(v.rows, 1) {
			continue
		}
		y = float64(k)
		if v.tall() {
			y = 0
			for r, l := range v.rowLines()[:k] {
				y += v.lineScale(l) + v.roomUnder(v.rowLines(), r)
			}
		}
	}
	if g {
		y -= v.pane.frac
	}
	what := "Changed"
	switch {
	case p.c.Deleted():
		what = "Deleted"
	case p.c.Added():
		what = "Added"
	}
	step := func(id, glyph, label, command string) layout.Node {
		return kit.Action{ID: id, Icon: layout.IconNone, Glyph: glyph, Tooltip: s.tip(label, command), Focused: p.focus == id}.Layout()
	}
	header := []layout.Node{
		layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: what + " since the last commit", Style: subtle, Truncate: true},
		step(idPeekPrev, "↑", "Previous change", mPrevChange), step(idPeekNext, "↓", "Next change", mNextChange),
	}

	var body []layout.Node
	if old := p.old(); len(old) > 0 {
		var lines []layout.Node
		tabs := s.tabStops()
		plain := codeStyle{tabs: tabs}
		cw := popoverCells(frameW, peekCols, 30) - 2 // the column's padding either side
		for k, l := range old[:min(len(old), peekLines)] {
			from, to, col := p.cols.Part(tabs, p.c.A0+k, l, 0, cw+partSlack) // of a long line, what fits
			lines = append(lines, layout.Label{NodeBase: layout.NodeBase{W: layout.Grow(1)}, Text: renderRange(l, from, to, col, nil, lineSel{}, plain), Style: layout.TextStyle{Role: layout.TextCode}, Truncate: true})
		}
		body = append(body, layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), PadLeft: 1, PadRight: 1, Box: layout.Box{Background: pal.Diff.Del}}, Children: lines})
		if more := len(old) - peekLines; more > 0 {
			body = append(body, layout.Label{Text: strconv.Itoa(more) + " more " + pluralWord(more, "line", "lines"), Style: subtle})
		}
	}
	button := func(id, label, tip string) layout.Node {
		return layout.Button{NodeBase: layout.NodeBase{ID: id, Tooltip: tip}, Label: label, Focused: p.focus == id}
	}
	revert := s.tip("Bring the old lines back", mRevertChange)
	if p.c.Added() {
		revert = s.tip("Take the added lines out", mRevertChange)
	}
	buttons := []layout.Node{button(idPeekRevert, "Revert", revert)}
	if !p.c.Added() {
		buttons = append(buttons, button(idPeekCopy, "Copy", "Copy the old lines"))
	}
	buttons = append(buttons, button(idPeekDiff, "Show Diff", "Show every change to the file"))
	body = append(body, layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 1}, Align: layout.AlignCenter, Children: buttons})
	return append(kids,
		v.pointAnchor(idPeekAnchor, float64(s.gutterCols(n)), y),
		kit.Popover{ID: idPeek, Anchor: idPeekAnchor, Width: popoverWidth(frameW, peekCols, 30), Header: header, Inset: true,
			Children: []layout.Node{layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), Gap: 1, PadBottom: 1}, Children: body}}}.Layout())
}
