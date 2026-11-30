package app

import (
	"strconv"
	"strings"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
)

type tabScroll struct {
	off        int
	wheel      float64
	seen       string
	start, end int
	hold       *tabHold
}

const (
	wheelCols = 8
	lineCols  = 2.5
)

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

func (c *tabScroll) reveal(id string, r, view, content layout.Rect) {
	start := r.X - content.X
	end := start + r.W
	if c.hold != nil || view.W <= 0 || id == c.seen && start == c.start && end == c.end {
		return
	}
	c.seen, c.start, c.end = id, start, end
	c.off = layout.ClampScroll(layout.ScrollToShow(c.off, view.W, start, end), view.W, content.W)
}

func (s *State) scrollTabs(m flatte.MouseEvent) bool {
	i, base, other := paneOf(m.Target)
	if _, ok := rowOf(base, tabPrefix); !ok && !strings.HasPrefix(base, tabClosPrefix) && base != idTabs && base != idTabs+".view" && base != idTabs+".content" {
		return false
	}
	if other && (i < 0 || i >= len(s.panes)) {
		return true
	}
	prefix, pane := "", s.pane
	if other {
		prefix, pane = paneID(i), i
	}
	s.panes[pane].tabScroll.by(m, s.rects[prefix+idTabs+".view"], s.rects[prefix+idTabs+".content"])
	return true
}

func (s *State) mouseTabScroll(m flatte.MouseEvent) bool {
	wheel := m.Button == flatte.MouseWheelUp || m.Button == flatte.MouseWheelDown
	across := m.Button == flatte.MouseWheelLeft || m.Button == flatte.MouseWheelRight
	if across && markdownID(m.Target) {
		return false
	}
	if (wheel || across) && s.scrollTabs(m) {
		return true
	}
	return (across || wheel && m.Mod.Contains(flatte.ModShift)) && s.scrollAcross(m) || across
}

func (s *State) revealTabs() {
	for i := range s.panes {
		pane := &s.panes[i]
		if pane.shown < 0 || pane.shown >= len(pane.tabs) {
			continue
		}
		prefix := paneID(i)
		if i == s.pane {
			prefix = ""
		}
		id := prefix + tabPrefix + strconv.Itoa(pane.shown)
		r, ok := s.rects[id]
		if !ok {
			continue
		}
		pane.tabScroll.reveal(id, r, s.rects[prefix+idTabs+".view"], s.rects[prefix+idTabs+".content"])
	}
}
