package app

import (
	"slices"

	"github.com/lunguini/penne/internal/restore"
)

func hasTerminalRefs(panes []restore.Pane) bool {
	for _, pane := range panes {
		for _, tab := range pane.Tabs {
			if tab.Terminal > 0 {
				return true
			}
		}
	}
	return false
}

func (s *State) restoreLegacyTerminalTabs(w restore.Workspace) {
	if len(s.terms.list) == 0 {
		return
	}
	groups := make([]int, len(s.terms.list))
	maxGroup := 0
	valid := true
	for i := range s.terms.list {
		if i >= len(w.Terms) || w.Terms[i].Pane < 0 || w.Terms[i].Pane >= maxTermPanes {
			valid = false
			break
		}
		groups[i] = w.Terms[i].Pane
		maxGroup = max(maxGroup, groups[i])
	}
	used := map[int]bool{}
	if valid {
		for _, group := range groups {
			used[group] = true
		}
		valid = len(used) == maxGroup+1
	}
	if !valid {
		clear(groups)
		maxGroup = 0
	}
	for group := 0; group <= maxGroup; group++ {
		var tabs []paneTab
		shown := -1
		for i, tm := range s.terms.list {
			if groups[i] != group {
				continue
			}
			if shown < 0 {
				shown = len(tabs)
			}
			tabs = append(tabs, paneTab{terminal: tm})
		}
		if group < len(w.TermShown) {
			index := w.TermShown[group]
			if index >= 0 && index < len(s.terms.list) && groups[index] == group {
				shown = slices.IndexFunc(tabs, func(tab paneTab) bool { return tab.terminal == s.terms.list[index] })
			}
		}
		if len(tabs) > 0 {
			s.panes = append(s.panes, paneState{viewID: len(s.panes) + 1, tabs: tabs, shown: shown})
		}
	}
}

func (s *State) restoreWorkspaceLayout(w restore.Workspace, terms bool) {
	termN := len(s.terminalOnlyPanes())
	editorN := len(s.panes) - termN
	if editorN < 0 {
		editorN = 0
	}
	if w.Layout != nil {
		var b splitBox
		if hasLegacyTermLeaves(*w.Layout) {
			b = legacySplitIn(*w.Layout, editorN, terms)
		} else {
			b = splitIn(*w.Layout)
		}
		if validPaneTree(b, len(s.panes)) {
			s.splits = b
			s.restore.fit = fitWorkspace
			return
		}
	}
	editors := splitsIn(w.Splits, editorN)
	if terms && termN > 0 && !hasTerminalRefs(w.Panes) {
		terminals := splitsIn(w.TermSplits, termN)
		offsetPanes(&terminals, editorN)
		frameH := s.frameH
		if frameH <= 0 {
			frameH = panelRows + minEditorRows + 2
		}
		rows := s.sizes.terminal().termRows
		if rows <= 0 {
			rows = s.termRows(frameH)
		}
		termWeight := float64(rows + 1)
		editorWeight := float64(max(frameH-rows-2, minEditorRows))
		editors.Weight, terminals.Weight = editorWeight, termWeight
		s.splits = splitBox{Down: true, Weight: editorWeight + termWeight, Kids: []splitBox{editors, terminals}}
	} else {
		s.splits = splitsIn(w.Splits, len(s.panes))
	}
	s.restore.fit = fitWorkspace
}

func hasLegacyTermLeaves(split restore.Split) bool {
	if split.Term {
		return true
	}
	for _, child := range split.Kids {
		if hasLegacyTermLeaves(child) {
			return true
		}
	}
	return false
}

func legacySplitIn(saved restore.Split, editorN int, terms bool) splitBox {
	if len(saved.Kids) == 0 {
		if saved.Term {
			if !terms {
				return emptyBox()
			}
			return leafBox(editorN + saved.Pane)
		}
		return leafBox(saved.Pane)
	}
	b := splitBox{Down: saved.Down, Weight: float64(saved.Weight)}
	for _, child := range saved.Kids {
		if box := legacySplitIn(child, editorN, terms); !box.empty() {
			b.Kids = append(b.Kids, box)
		}
	}
	switch len(b.Kids) {
	case 0:
		return emptyBox()
	case 1:
		b.Kids[0].Weight = b.weight()
		return b.Kids[0]
	default:
		return b
	}
}

func offsetPanes(b *splitBox, offset int) {
	if b.leaf() {
		b.Pane += offset
		return
	}
	for i := range b.Kids {
		offsetPanes(&b.Kids[i], offset)
	}
}

func validPaneTree(b splitBox, panes int) bool {
	if panes == 0 {
		return b.empty()
	}
	if !validSplitShape(b) {
		return false
	}
	seen := make([]bool, panes)
	for _, ref := range b.refs() {
		if ref.Pane < 0 || ref.Pane >= panes || seen[ref.Pane] {
			return false
		}
		seen[ref.Pane] = true
	}
	return len(b.refs()) == panes
}

func validSplitShape(b splitBox) bool {
	if b.leaf() {
		return true
	}
	if b.empty() || len(b.Kids) < 2 {
		return false
	}
	for _, child := range b.Kids {
		if !validSplitShape(child) {
			return false
		}
	}
	return true
}

// tabsIn is a saved pane's tabs. A terminal is in one tab only, so one
// that placed already holds (a layout saved while two tabs held it) is
// dropped.
func tabsIn(tabs []restore.Tab, terminals []*terminal, placed map[*terminal]bool) []paneTab {
	var out []paneTab
	for _, tab := range tabs {
		if tab.Terminal > 0 {
			if i := tab.Terminal - 1; i < len(terminals) && !placed[terminals[i]] {
				placed[terminals[i]] = true
				out = append(out, paneTab{terminal: terminals[i]})
			}
		} else if tab.Path != "" {
			out = append(out, restoredPaneTab(tab))
		}
	}
	return out
}

func restoredPaneTab(tab restore.Tab) paneTab {
	out := paneTab{path: tab.Path, preview: tab.Preview, live: isMarkdown(tab.Path) && !tab.Source, restoredPos: tab.View.Scroll != 0}
	if tab.View.Scroll != 0 {
		out.pos = &viewPos{scroll: tab.View.Scroll}
	}
	return out
}

func sizesIn(z restore.Sizes) paneSizes {
	return paneSizes{treeW: int(z.TreeW), sessionsW: int(z.SessionsW), termRows: int(z.TermRows), stackL: int(z.StackL), stackR: int(z.StackR), settingsW: int(z.SettingsW), logTreeW: int(z.LogTreeW)}
}

// applySizes puts the saved pane sizes back, a terminal's and a window's
// (a state without the window's gives the terminal's to both). The split
// shares are fitted to the frame once it is laid out.
func (s *State) applySizes(w restore.Workspace) {
	term, win := sizesIn(w.Sizes), sizesIn(w.Sizes)
	if w.Window != nil {
		win = sizesIn(*w.Window)
	}
	s.sizes.paneSizes, s.sizes.other = term, win
	if s.sizes.window {
		s.sizes.paneSizes, s.sizes.other = win, term
	}
	s.restore.fit = fitWorkspace
}

func splitIn(s restore.Split) splitBox {
	b := splitBox{Down: s.Down, Pane: s.Pane, Weight: float64(s.Weight)}
	for _, k := range s.Kids {
		b.Kids = append(b.Kids, splitIn(k))
	}
	return b
}

// splitsIn is the saved split layout for n panes, or the panes side by
// side when none was saved or it does not hold each pane exactly once.
func splitsIn(s *restore.Split, n int) splitBox {
	if s != nil {
		b := splitIn(*s)
		order := b.leaves()
		sorted := slices.Sorted(slices.Values(order))
		ok := len(order) == n
		for i, p := range sorted {
			ok = ok && p == i
		}
		if ok {
			return b
		}
	}
	if n <= 0 {
		return emptyBox()
	}
	if n == 1 {
		return leafBox(0)
	}
	row := splitBox{Weight: 1}
	for i := range n {
		row.Kids = append(row.Kids, leafBox(i))
	}
	return row
}
