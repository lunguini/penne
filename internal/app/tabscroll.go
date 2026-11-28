package app

import (
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
)

// tabScroll is how far a tab strip is scrolled, in columns, the trackpad
// scrolling not yet a column, and the tab last brought into view.
type tabScroll struct {
	off        int
	wheel      float64
	seen       string // the tab
	start, end int    // and where it was, in the strip's content
	hold       *tabHold
}

// wheelCols is how many columns a wheel notch scrolls a strip, lineCols how
// many a line of a trackpad's vertical scrolling does.
const (
	wheelCols = 8
	lineCols  = 2.5
)

// by scrolls the strip with a wheel event; either way of the wheel moves
// it, as a mouse without a sideways wheel needs.
func (c *tabScroll) by(m flatte.MouseEvent, view, content layout.Rect) {
	cols := m.ScrollLines()
	switch {
	case !m.HasPrecise:
		cols *= wheelCols
	case m.Button == flatte.MouseWheelUp || m.Button == flatte.MouseWheelDown:
		cols *= lineCols
	}
	c.wheel += cols
	n := int(c.wheel)
	c.wheel -= float64(n)
	c.off = layout.ClampScroll(c.off+n, view.W, content.W)
}

// reveal brings tab id, at r, into view, once for each place it takes.
func (c *tabScroll) reveal(id string, r, view, content layout.Rect) {
	start := r.X - content.X
	end := start + r.W
	if c.hold != nil || view.W <= 0 || id == c.seen && start == c.start && end == c.end {
		return
	}
	c.seen, c.start, c.end = id, start, end
	c.off = layout.ClampScroll(layout.ScrollToShow(c.off, view.W, start, end), view.W, content.W)
}

// scrollTabs handles a wheel over a tab strip, the editor's or a
// terminal's; it reports whether it was over one.
func (s *State) scrollTabs(m flatte.MouseEvent) bool {
	i, base, other := paneOf(m.Target)
	if strings.HasPrefix(base, tabPrefix) || strings.HasPrefix(base, tabClosPrefix) || base == idTabs || base == idTabs+".view" || base == idTabs+".content" {
		pre, c := "", &s.activePane().tabScroll
		if other {
			if i >= len(s.panes) {
				return true
			}
			pre, c = paneID(i), &s.panes[i].tabScroll
		}
		c.by(m, s.rects[pre+idTabs+".view"], s.rects[pre+idTabs+".content"])
		return true
	}
	p, base := termPaneOf(m.Target)
	for _, prefix := range []string{termTabPrefix, termXPrefix} {
		if n, ok := rowOf(base, prefix); ok && n < len(s.terms.list) {
			p, base = s.terms.list[n].pane, idTermTabs
		}
	}
	if base == idTermTabs || base == idTermTabs+".view" || base == idTermTabs+".content" {
		s.terms.at(p).scroll.by(m, s.rects[tid(p, idTermTabs+".view")], s.rects[tid(p, idTermTabs+".content")])
		return true
	}
	return false
}

func (s *State) mouseTabScroll(m flatte.MouseEvent) bool {
	wheel := m.Button == flatte.MouseWheelUp || m.Button == flatte.MouseWheelDown
	across := m.Button == flatte.MouseWheelLeft || m.Button == flatte.MouseWheelRight
	if (wheel || across) && s.scrollTabs(m) {
		return true
	}
	return (across || wheel && m.Mod.Contains(flatte.ModShift)) && s.scrollAcross(m) || across
}

// revealTabs keeps the shown tabs in view, as they change and as a layout
// tells where they are.
func (s *State) revealTabs() {
	if i := s.tabIndex(s.currentFile().path); i >= 0 && len(s.tabRects) == len(s.activeTabs()) {
		s.activePane().tabScroll.reveal(s.currentFile().path, s.tabRects[i], s.rects[idTabs+".view"], s.rects[idTabs+".content"])
	}
	t := &s.terms
	for _, p := range s.splits.leavesOf(true) {
		tm := t.shownIn(p)
		if tm == nil {
			continue
		}
		id := s.termTabID(tm)
		if r, ok := s.rects[id]; ok {
			t.at(p).scroll.reveal(id, r, s.rects[tid(p, idTermTabs+".view")], s.rects[tid(p, idTermTabs+".content")])
		}
	}
}
