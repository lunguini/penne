package app

import (
	"fmt"
	"slices"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"

	"github.com/lunguini/penne/internal/term"
)

const maxTermPanes = 8

func (s *State) terminalPane(tm *terminal) int {
	for i := range s.panes {
		if slices.ContainsFunc(s.panes[i].tabs, func(tab paneTab) bool { return tab.terminal == tm }) {
			return i
		}
	}
	return -1
}

func (s *State) terminalAtPane(p int) *terminal {
	if p < 0 || p >= len(s.panes) {
		return nil
	}
	return s.panes[p].terminal()
}

func (s *State) showTerminal(tm *terminal) {
	if tm == nil {
		return
	}
	p := s.terminalPane(tm)
	if p < 0 {
		return
	}
	i := slices.IndexFunc(s.panes[p].tabs, func(tab paneTab) bool { return tab.terminal == tm })
	s.panes[p].shown = i
	s.pane = p
	s.terms.cur = slices.Index(s.terms.list, tm)
	s.focus.Select(int(PaneTerminal))
}

func (s *State) ensureTerminalLeaf() int {
	if leaves := s.terminalOnlyPanes(); len(leaves) > 0 {
		return leaves[0]
	}
	if len(s.terminalOnlyPanes()) >= maxTermPanes || len(s.panes) >= maxTermPanes+maxPanes {
		return -1
	}
	if s.splits.empty() {
		if len(s.panes) == 0 {
			s.panes = append(s.panes, paneState{viewID: s.viewBase + 1, shown: -1})
		}
		base := min(max(s.pane, 0), len(s.panes)-1)
		s.splits = leafBox(base)
	}
	frameH := s.frameH
	if frameH <= 0 {
		frameH = panelRows + minEditorRows + 2
	}
	termWeight := float64(s.termRows(frameH) + 1)
	editorWeight := float64(max(frameH-int(termWeight)-1, minEditorRows))
	if s.splits.Down {
		total := 0.0
		for _, k := range s.splits.Kids {
			total += k.weight()
		}
		for i := range s.splits.Kids {
			s.splits.Kids[i].Weight = editorWeight * s.splits.Kids[i].weight() / total
		}
	} else {
		s.splits.Weight = editorWeight
		s.splits = splitBox{Down: true, Weight: editorWeight + termWeight, Kids: []splitBox{s.splits}}
	}
	n := len(s.panes)
	viewID := s.nextPaneViewID()
	s.panes = append(s.panes, paneState{viewID: viewID, shown: -1})
	if s.splits.Down && len(s.splits.Kids) > 0 {
		for i := range s.splits.Kids {
			s.splits.Kids[i].Weight = editorWeight / float64(len(s.splits.Kids))
		}
		s.splits.Kids = append(s.splits.Kids, leafBox(n))
		s.splits.Kids[len(s.splits.Kids)-1].Weight = termWeight
		s.splits.Weight = editorWeight + termWeight
	} else {
		old := s.splits
		old.Weight = editorWeight
		newRoot := splitBox{Down: true, Weight: editorWeight + termWeight, Kids: []splitBox{old, leafBox(n)}}
		newRoot.Kids[1].Weight = termWeight
		s.splits = newRoot
	}
	return n
}

func (s *State) newTerminalHereAt(p int, fx flatte.Effects[State]) {
	if p < 0 || p >= len(s.panes) {
		return
	}
	tm := s.startTerminal(s.termStartDir(), "", "", fx)
	pane := &s.panes[p]
	pane.tabs = append(pane.tabs, paneTab{terminal: tm})
	s.showTerminal(tm)
}

// splitTerminal starts a terminal in a pane beside tm's pane.
func (s *State) splitTerminal(tm *terminal, zone dropZone, fx flatte.Effects[State]) {
	if tm == nil {
		s.terms.open = true
		s.newTerminal(fx)
		return
	}
	from := s.terminalPane(tm)
	if from < 0 || len(s.terminalOnlyPanes()) >= maxTermPanes || len(s.panes) >= maxTermPanes+maxPanes {
		return
	}
	fresh := s.startTerminal(tm.restoreDir(), "", "", fx)
	n := len(s.panes)
	p := paneState{viewID: s.nextPaneViewID(), tabs: []paneTab{{terminal: fresh}}, shown: 0}
	s.panes = append(s.panes, p)
	if !s.splits.insertRef(splitRef{Pane: from}, splitRef{Pane: n}, zone == dropTop || zone == dropBottom, zone == dropLeft || zone == dropTop) {
		s.panes = s.panes[:n]
		s.closeTerminal(slices.Index(s.terms.list, fresh), true)
		return
	}
	s.terms.open = true
	s.showTerminal(fresh)
}

func (s *State) moveTerminalToNewPane(tm *terminal, zone dropZone) {
	from := s.terminalPane(tm)
	if from < 0 || len(s.panes) >= maxPanes+maxTermPanes || len(s.terminalOnlyPanes()) >= maxTermPanes {
		return
	}
	n := len(s.panes)
	moved := paneState{viewID: s.nextPaneViewID(), tabs: []paneTab{{terminal: tm}}, shown: 0}
	s.panes = append(s.panes, moved)
	if !s.splits.insertRef(splitRef{Pane: from}, splitRef{Pane: n}, zone == dropTop || zone == dropBottom, zone == dropLeft || zone == dropTop) {
		s.panes = s.panes[:n]
		return
	}
	old := &s.panes[from]
	index := slices.IndexFunc(old.tabs, func(tab paneTab) bool { return tab.terminal == tm })
	if index >= 0 {
		old.tabs = slices.Delete(old.tabs, index, index+1)
		if old.shown == index {
			old.shown = min(index, len(old.tabs)-1)
		} else if old.shown > index {
			old.shown--
		}
	}
	if len(old.tabs) == 0 {
		s.removePane(from)
		n--
	} else if from != s.pane && old.shown >= 0 && old.tabs[old.shown].terminal == nil {
		s.lastEditorView = old.viewID
	}
	s.pane = n
	s.terms.open = true
	s.showTerminal(tm)
}

func (s *State) termRect(id string) (layout.Rect, bool) {
	return s.termRectOf(s.terms.current(), id)
}

// termRectOf is termRect for terminal tm.
func (s *State) termRectOf(tm *terminal, id string) (layout.Rect, bool) {
	p := s.terminalPane(tm)
	if p < 0 {
		return layout.Rect{}, false
	}
	r, ok := s.rects[paneID(p)+id]
	if p == s.pane {
		r, ok = s.rects[id]
	}
	return r, ok
}

func (s *State) adoptTerms(rects map[string]layout.Rect, points map[string]layout.PointRect) {
	for i := range s.panes {
		tm := s.panes[i].terminal()
		if tm == nil {
			continue
		}
		bodyID := paneID(i) + idTermBody
		if i == s.pane {
			bodyID = idTermBody
		}
		if r, ok := rects[bodyID]; ok {
			s.rects[bodyID] = r
			pr, hasPoints := points[bodyID]
			s.adoptTermSize(i, s.termGridSize(r, pr, hasPoints))
		}
	}
}

func (s *State) terminalBody(pn int, tm *terminal, p *theme.Palette) layout.Node {
	ids := func(base string) string {
		if pn == s.pane {
			return base
		}
		return paneID(pn) + base
	}
	var body layout.Node = layout.Label{}
	bar := layout.ScrollBar{NodeBase: layout.NodeBase{ID: ids(idTermBar)}}
	if tm != nil {
		sel := tm.sel
		if tm.flash != nil {
			cols, rows := tm.screen.Size()
			sel = term.Span{From: tm.screen.At(tm.back, 0, 0), To: tm.screen.At(tm.back, cols, rows-1)}
		}
		hover := term.Span{}
		if s.terms.hover == tm {
			hover = s.terms.hoverSpan
		}
		paints := append(termFindPaints(tm, p), term.Paint{Span: sel, Bg: p.TextSelection})
		screen := tm.screen.RenderPainted(tm.back, paints, hover)
		// The left column is padding, or the gutter of the shell's
		// prompt marks: one terminal cell either way.
		text := layout.Text{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), PadLeft: 1}, String: screen, Face: layout.FaceTerminal}
		caretX := 0
		if gutter := commandGutter(tm, p); gutter != nil {
			text.PadLeft, text.String, caretX = 0, withGutter(gutter, screen), 1
		}
		if x, y, ok := tm.screen.Cursor(); ok && pn == s.pane && s.focused() == PaneTerminal && !tm.exited && tm.back == 0 && !tm.find.open {
			text.Caret = &layout.Caret{X: x + caretX, Y: y}
		}
		body = text
		sb := tm.screen.Scrollback()
		bar.Offset, bar.Visible, bar.Total = sb-tm.back, tm.rows(), sb+tm.rows()
	}
	return layout.Row{NodeBase: layout.NodeBase{W: layout.Grow(1), H: layout.Grow(1), Box: s.underTabs()}, Children: []layout.Node{
		layout.Col{NodeBase: layout.NodeBase{ID: ids(idTermBody), W: layout.Grow(1), H: layout.Grow(1)}, Children: []layout.Node{body}},
		bar,
	}}
}

func (s *State) termHeader(v paneView, tm *terminal, g bool) layout.Node {
	pn, ids := v.index, v.id
	active := v.index == s.pane && s.focused() == PaneTerminal
	var actions []layout.Node
	if tm != nil && tm.exited && tm.err == nil {
		actions = append(actions, layout.Label{Text: fmt.Sprintf("Exited (%d) · Enter to close", tm.code), Style: strong, Truncate: true})
	}
	if tm != nil {
		actions = append(actions, s.termSplitActionFor(ids(idTermSplit)))
	}
	if s.topRightTerminalPane() == pn {
		actions = append(actions, kit.Action{ID: ids(idTermHide), Icon: layout.IconChevronDown, Glyph: "▾", Tooltip: s.tip("Hide the terminal", mToggleTerm)}.Layout())
	}
	// No caption: the tabs start the bar, as an editor's do (each
	// terminal's tab says it is one with its prompt chip).
	h := kit.PaneHeader{ID: ids(idTermHeader), Active: active, Bare: true, Body: v.tabStrip(g), Actions: actions}
	header := h.Layout().(layout.Row)
	header.H = layout.TabSize()
	header.Children = header.Children[1:] // no room kept for a caption
	header.PadLeft = 0                    // the first tab at the pane's edge, as an editor's
	if _, _, ok := s.borderBeforeTerminal(pn); ok {
		header.Box.Resize = layout.ResizeRows
	}
	if tm != nil && tm == s.terms.pointed {
		header.Box.Fill = layout.FillInfoTint
	}
	return header
}

func (s *State) termSplitActionFor(id string) layout.Node {
	return kit.Action{ID: id, Icon: layout.IconSidebarRight, Glyph: "◫", Tooltip: s.splitTip()}.Layout()
}

func (s *State) activateTermPane(p int) {
	s.showTerminal(s.terminalAtPane(p))
}
