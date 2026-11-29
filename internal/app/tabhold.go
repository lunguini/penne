package app

import (
	"math"
	"strconv"

	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
)

type tabHold struct {
	widths  []float64
	cols    int
	crowded bool
}

func (h *tabHold) of(n int) bool { return h != nil && n > 0 && len(h.widths) == n }

const limitCols = 40

func (s *State) tabW(w float64) layout.Size {
	if s.tabPoints {
		return layout.Points(int(math.Round(w)))
	}
	return layout.Fixed(int(w))
}

func (s *State) holdTabs(strip string, i int, crowded bool) *tabHold {
	widths := s.stripTabs[strip]
	gap, limit := 1.0, float64(limitCols)
	if s.tabPoints {
		gap, limit = kit.DetachedTabGap, limitCols*layout.PointsPerColumn
	}
	held := kit.HoldTabs(widths, i, gap, limit, crowded)
	if len(held) == 0 {
		return nil
	}
	return &tabHold{widths: held, cols: s.rects[strip+".content"].W + 1, crowded: crowded}
}

func (s *State) pointerClose(i int, close func()) {
	pane := s.pane
	n := len(s.panes[pane].tabs)
	crowded := s.tabsCrowded()
	hold := s.holdTabs(idTabs, i, crowded)
	if len(s.stripTabs[idTabs]) != n {
		hold = nil
	}
	close()
	if pane < len(s.panes) && s.pane == pane && len(s.panes[pane].tabs) == n-1 {
		s.panes[pane].tabScroll.hold = hold
	}
}

func (s *State) releaseTabs(strip string) {
	for i := range s.panes {
		id := paneID(i) + idTabs
		if i == s.pane {
			id = idTabs
		}
		if strip == "" || strip == id {
			s.panes[i].tabScroll.hold = nil
		}
	}
}

func overTabs(target string) bool {
	_, base, _ := paneOf(target)
	for _, prefix := range []string{tabPrefix, tabClosPrefix} {
		if _, ok := rowOf(base, prefix); ok {
			return true
		}
	}
	return false
}

func (s *State) adoptTabs(rects map[string]layout.Rect, points map[string]layout.PointRect) {
	s.tabPoints = len(points) > 0
	if s.stripTabs == nil {
		s.stripTabs = map[string][]float64{}
	}
	clear(s.stripTabs)
	take := func(strip, id string) bool {
		var w float64
		r, ok := rects[id]
		if !ok {
			return false
		}
		w = float64(r.W)
		if s.tabPoints {
			w = points[id].W
		}
		s.stripTabs[strip] = append(s.stripTabs[strip], w)
		return true
	}
	for i, pane := range s.panes {
		prefix := paneID(i)
		if i == s.pane {
			prefix = ""
		}
		for j := range pane.tabs {
			take(prefix+idTabs, prefix+tabPrefix+strconv.Itoa(j))
		}
	}
}
