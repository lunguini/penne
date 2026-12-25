package app

import (
	"image/color"
	"math"
	"slices"

	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"
)

// paneView is the render context for one pane. Buffers and services stay on
// State; the pane supplies its view state.
type paneView struct {
	state *State
	pane  *paneState
	file  *paneFileView
	index int
	body  layout.Rect
	rows  int
}

func (s *State) paneView(i int) paneView {
	p := &s.panes[i]
	body, rows := s.editorBody, s.editorRows
	if i != s.pane {
		if r, ok := s.paneBodies[i]; ok {
			body, rows = r, r.H
		} else {
			body, rows = layout.Rect{}, 0
		}
	}
	return paneView{state: s, pane: p, file: s.paneFileAt(i), index: i, body: body, rows: rows}
}

func (v paneView) id(base string) string {
	return v.state.paneLayoutID(v.index, base)
}

// pointAnchor is an invisible 1×1 mark at point (x, y) of the code view
// (from positionPoint or caretPoint) that a popover anchors to by id.
func (v paneView) pointAnchor(id string, x, y float64) layout.Node {
	return layout.Col{NodeBase: layout.NodeBase{
		ID: id, Overlay: true, Anchor: v.id(idEditorBody), At: &layout.Point{X: x, Y: y},
		W: layout.Fixed(1), H: layout.Fixed(1), NoPadding: true,
		Box: layout.Box{Background: color.Transparent},
	}}
}

func (v paneView) focused() bool {
	if v.index != v.state.pane {
		return false
	}
	if v.pane.terminal() != nil {
		return v.state.focused() == PaneTerminal
	}
	return v.state.focused() == PaneEditor
}

func (v paneView) node(g bool, p *theme.Palette) layout.Node {
	if tm := v.pane.terminal(); tm != nil {
		kids := []layout.Node{}
		if v.pane.terminalOnly() {
			kids = append(kids, v.state.termHeader(v, tm, g))
		} else {
			kids = append(kids, v.tabStrip(g))
		}
		if tm.find.open {
			kids = append(kids, v.state.termFindBar(tm, g), hrule(g))
		}
		kids = append(kids, v.state.terminalBody(v.index, tm, p))
		return layout.Col{NodeBase: layout.NodeBase{ID: v.id(idEditorPane), W: layout.Grow(1), H: layout.Grow(1)}, Children: kids}
	}
	return v.editorPane(g, p)
}

func (v paneView) textCols() int {
	if v.file == nil || !v.file.ready() || v.body.W <= 0 {
		return 0
	}
	return max(v.body.W-v.state.gutterCols(v.file.doc.Lines()), 1)
}

// softWrap reports whether the view wraps its lines: the setting, or a
// tab set in the UI font (prose), which has no columns to scroll across.
func (v paneView) softWrap() bool {
	if v.file == nil || !v.file.ready() {
		return false
	}
	return (v.state.settings.cfg.Editor.SoftWrap || v.prose()) && v.textCols() > 0 && !v.file.light()
}

func (v paneView) diffBarWidth() int {
	if v.body.W > 0 {
		return v.body.W
	}
	if v.index == v.state.pane {
		return v.state.frameW
	}
	return 0
}

// scrollWrapped is scrollBy with soft wrap: by rows, and fractions of one.
func (v paneView) scrollWrapped(lines float64) {
	if lines != lines {
		return
	}
	at := v.pane.frac + lines
	whole := math.Floor(at)
	r, moved := v.step(v.top(), int(whole))
	v.pane.frac = at - whole
	if moved != int(whole) {
		v.pane.frac = 0
	}
	v.setTop(r)
	v.clampWrapped()
}

// clampWrapped is clampScroll with soft wrap: the top on a row's start,
// and the last row no higher than the view's bottom.
func (v paneView) clampWrapped() {
	f := v.file
	if f.frac < 0 || f.frac >= 1 || f.frac != f.frac {
		f.frac = 0
	}
	f.scroll, f.left = min(max(f.scroll, 0), f.doc.Lines()-1), 0
	top := v.top()
	bottom, _ := v.step(v.lastRow(), -(max(v.rows, 1) - 1))
	if !top.before(bottom) {
		top, f.frac = bottom, 0
	}
	v.setTop(top)
}

func (v paneView) shownDiff() *diffView {
	return pageOf(v.state.diffs, diffPrefix, v.file.path)
}

// liveDiff is the shown diff with something to show and act on.
func (v paneView) liveDiff() *diffView {
	if dv := v.shownDiff(); dv != nil && !dv.treeGone {
		return dv
	}
	return nil
}

func (v paneView) shownChanges() *changeList {
	return pageOf(v.state.changes, changesPrefix, v.file.path)
}

func (v paneView) settingsShown() bool { return v.file.path == settingsTab }

func (v paneView) findShown() bool { return v.index == v.state.pane && v.state.findShown() }

func (v paneView) diskFile() *openFile {
	if dv := v.shownDiff(); dv != nil && dv.rev == diskRev {
		f := v.state.files[dv.path]
		if f == nil || f.disk == nil || !f.ready() {
			return nil
		}
		return f
	}
	if v.file.disk == nil || !v.file.ready() {
		return nil
	}
	return v.file.openFile
}

func (v paneView) caretCell() (x, y int, ok bool) {
	if !v.file.ready() {
		return 0, 0, false
	}
	return v.cellOf(v.file.doc.Cursor())
}

func (v paneView) extraCarets() []layout.Caret {
	sels, primary := v.file.doc.Sels()
	var out []layout.Caret
	for i, sel := range sels {
		if i == primary {
			continue
		}
		if x, y, ok := v.cellOf(sel.Cursor); ok {
			out = append(out, layout.Caret{X: x, Y: y})
		}
	}
	return out
}

// blankPage is a pane whose content is a few frames away.
func blankPage() layout.Node {
	return layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}}
}

func (v paneView) editorPane(g bool, p *theme.Palette) layout.Node {
	s, f := v.state, v.file
	var content layout.Node
	var crumbs, sticky layout.Node // the breadcrumb bar and pinned headers of a file shown as code
	switch {
	case s.welcomeShownIn(v.index):
		content = s.onboardingPage(g, v.body.W)
	case f.path == "" && s.onNewTab():
		content = s.newTabPage(g, v.body.W)
	case f.path == "" && s.restore.pending && !s.slowLoad.says:
		content = blankPage() // a file may be about to show
	case f.path == "" && s.restore.pending:
		content = note("Loading…")
	case f.path == "":
		content = s.welcomeAt(g, v.body.W)
	case v.settingsShown():
		content = s.settingsPage(g)
	case v.shownDiff() != nil && v.shownDiff().treeGone:
		content = s.removedPage(v, s.removedUnder(v.shownDiff().path), g)
	case v.shownDiff() != nil:
		content = v.diffBody(v.shownDiff(), p)
	case v.shownChanges() != nil:
		content = v.changesPage(v.shownChanges(), g, p)
	case v.shownHistory() != nil:
		content = s.historyPageAt(v, v.shownHistory(), g)
	case v.shownOutput() != nil:
		content = s.outputPageAt(v, v.shownOutput())
	case v.shownMerge() != nil:
		content = s.mergeBodyAt(v, v.shownMerge(), p)
	case f.loading && !s.slowLoad.says:
		content = blankPage()
	case f.loading:
		content = note("Loading…")
	case f.err != nil:
		content = note(fileError(f.err))
	default:
		crumbs, sticky = v.crumbBar(g), v.stickyNode(p, g)
		text, scales, prose := v.codeLines(p, !g)
		code := layout.Text{String: text, Scale: scales, ScaleFrom: v.state.gutterCols(v.file.doc.Lines())} // line numbers stay at size 1
		if g {
			code.Below, code.Bands, code.Prose = v.pictures(), v.codeBands(p), prose
		}
		if scales != nil || code.Below != nil {
			code.H = layout.Grow(1) // taller headings and pictures take the body's room, not their line count's
		}
		if g {
			code.OffsetY = v.pane.frac
		}
		code.Focused = v.focused()
		if from, to, ok := v.file.doc.Selection(); ok {
			ax, ay, a := v.cellOf(from)
			if bx, by, b := v.cellOf(to); a && b { // all of it in view
				code.SelStart, code.SelEnd = layout.Caret{X: ax, Y: ay}, layout.Caret{X: bx, Y: by}
			}
		}
		if x, y, ok := v.caretCell(); ok && v.focused() {
			code.Caret = &layout.Caret{X: x, Y: y}
			if g {
				code.Carets = v.extraCarets()
			}
		}
		content = code
		if g && v.tall() { // scrolled part way into a row, a picture under it included
			content = v.tallNode(code)
		}
	}

	kids, surface := []layout.Node{}, v.state.paneBox()
	var strip layout.Node
	if f.path != "" || len(v.pane.tabs) > 0 {
		strip, surface = v.tabStrip(g), v.state.underTabs()
		if above, _ := s.crumbsAt(); crumbs != nil && above {
			kids = append(kids, crumbs)
		}
		if v.findShown() {
			kids = append(kids, s.findBarNode(g), hrule(g))
		}
		if s.waitedFor(f.path) {
			kids = append(kids, v.waitBar(g), hrule(g))
		}
		if disk := v.diskFile(); disk != nil {
			kids = append(kids, v.diskBar(disk, g), hrule(g))
		}
		if f.light() {
			kids = append(kids, v.largeBar(g), hrule(g))
		}
		if mv := v.shownMerge(); mv != nil && !mv.loading && mv.err == nil {
			kids = append(kids, s.mergeBarAt(v, mv, g), hrule(g))
		}
		if dv := v.liveDiff(); dv != nil {
			kids = append(kids, v.diffBar(dv, g, p), hrule(g))
			if bar := s.stageBarAt(v, dv, g); bar != nil {
				kids = append(kids, bar, hrule(g))
			}
			if bar := s.reviewBarAt(v, dv, g); bar != nil {
				kids = append(kids, bar, hrule(g))
			}
			if overview := v.diffOverview(dv, g, p); overview != nil {
				kids = append(kids, overview, hrule(g))
			}
		}
	}
	bodyKids := append([]layout.Node{content}, v.changeNodes(g)...)
	if dv := v.liveDiff(); dv != nil {
		bodyKids = append(append(bodyKids, v.needleNodes(dv, g)...), v.remarkNodes(dv, g)...)
	}
	if sticky != nil {
		bodyKids = append(bodyKids, sticky) // an overlay: it sizes nothing
	}
	var body layout.Node = layout.Col{
		NodeBase: layout.NodeBase{ID: v.id(idEditorBody), W: layout.Grow(1), H: layout.Grow(1)},
		Children: bodyKids,
	}
	if blame := v.blameColumn(p, g); blame != nil && v.shownDiff() == nil {
		body = layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{blame, body}}
	}
	dv := v.liveDiff()
	code := f.ready()
	switch {
	case code:
		body = layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{body, v.editorBar()}}
	case dv != nil && !dv.loading && dv.err == nil:
		body = layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{body, v.diffScrollBar(dv)}}
	}
	kids = append(kids, body)
	if _, below := s.crumbsAt(); crumbs != nil && below {
		kids = append(kids, hrule(g), crumbs)
	}
	if g && (dv != nil && !dv.loading && dv.err == nil || dv == nil && code) {
		kids = append(kids, v.barX())
	}
	kids = []layout.Node{layout.Col{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), Box: surface}, Children: kids}}
	if strip != nil {
		kids = slices.Insert(kids, 0, strip)
	}
	return layout.Col{NodeBase: layout.NodeBase{ID: v.id(idEditorPane), W: layout.Grow(1), H: layout.Grow(1)}, Children: kids}
}

func (v paneView) diskBar(f *openFile, g bool) layout.Node {
	return v.state.diskBarAt(v, f, g)
}

func (v paneView) diffBar(dv *diffView, g bool, p *theme.Palette) layout.Node {
	return v.state.diffBarAt(v, dv, g, p)
}

func (v paneView) diffOverview(dv *diffView, g bool, p *theme.Palette) layout.Node {
	return v.state.diffOverviewAt(v, dv, g, p)
}

func (v paneView) diffBody(dv *diffView, p *theme.Palette) layout.Node {
	return v.state.diffBodyAt(v, dv, p)
}

func (v paneView) diffScrollBar(dv *diffView) layout.Node {
	return v.state.diffScrollBarAt(v, dv)
}

func (v paneView) changesPage(cl *changeList, g bool, p *theme.Palette) layout.Node {
	return v.state.changesPageAt(v, cl, g, p)
}

func (v paneView) editorBar() layout.Node {
	return v.state.editorBarAt(v)
}

func (v paneView) barX() layout.Node { return v.state.barXAt(v) }
