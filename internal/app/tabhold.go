package app

import (
	"math"
	"slices"
	"strconv"

	"github.com/lunguini/flatte/flatui/kit"
	"github.com/lunguini/flatte/flatui/layout"
)

// tabHold keeps a strip still after a tab was closed with the pointer,
// until the pointer leaves it: the next tab's close action is then where
// the last one's was (kit.HoldTabs).
type tabHold struct {
	widths  []float64 // the tabs', in the last layout's units (see State.tabPoints)
	cols    int       // the strip's content, in columns
	crowded bool      // how the tabs were drawn
}

// of reports whether h holds a strip of n tabs.
func (h *tabHold) of(n int) bool { return h != nil && n > 0 && len(h.widths) == n }

// limitCols is the widest a held last tab grows to stay under the pointer.
const limitCols = 40

// tabW is a held width as a size.
func (s *State) tabW(w float64) layout.Size {
	if s.tabPoints {
		return layout.Points(int(math.Round(w)))
	}
	return layout.Fixed(int(w))
}

// holdTabs is the hold for strip after its tab i, drawn crowded or not, is
// closed; nil when the layout has not told its tabs' widths.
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

// pointerClose closes a tab of the editor's active pane (by its close
// action, or a middle click), holding the others.
func (s *State) pointerClose(i int, close func()) {
	n, panes := len(s.tabs), len(s.panes)
	crowded := s.tabsCrowded()
	hold := s.holdTabs(idTabs, i, crowded)
	if len(s.stripTabs[idTabs]) != n {
		hold = nil
	}
	close()
	if len(s.tabs) == n-1 && len(s.panes) == panes {
		s.tabScroll.hold = hold
	}
}

// pointerCloseTerm is pointerClose for terminal i.
func (s *State) pointerCloseTerm(i int, close func()) {
	t := &s.terms
	if i >= len(t.list) {
		return
	}
	p := t.list[i].pane
	in, panes := t.in(p), len(t.splits.leaves())
	strip := tid(p, idTermTabs)
	crowded := s.termTabsCrowded(p)
	hold := s.holdTabs(strip, slices.Index(in, i), crowded)
	if len(s.stripTabs[strip]) != len(in) {
		hold = nil
	}
	close()
	if len(t.in(p)) == len(in)-1 && len(t.splits.leaves()) == panes && len(t.list) > 0 {
		t.at(p).scroll.hold = hold
	}
}

// releaseTabs lets the held strips go: strip's, or every one's ("").
func (s *State) releaseTabs(strip string) {
	if strip == "" || strip == idTabs {
		s.tabScroll.hold = nil
	}
	for i := range s.panes {
		if strip == "" || strip == paneID(i)+idTabs {
			s.panes[i].tabScroll.hold = nil
		}
	}
	for p := range s.terms.panes {
		if strip == "" || strip == tid(p, idTermTabs) {
			s.terms.panes[p].scroll.hold = nil
		}
	}
}

// overTabs reports a target that is a tab or its close action.
func overTabs(target string) bool {
	_, base, _ := paneOf(target)
	for _, prefix := range []string{tabPrefix, tabClosPrefix, termTabPrefix, termXPrefix} {
		if _, ok := rowOf(base, prefix); ok {
			return true
		}
	}
	return false
}

// adoptTabs takes the widths of every strip's tabs from a layout: in points
// from a window, whole cells from a terminal.
func (s *State) adoptTabs(rects map[string]layout.Rect, points map[string]layout.PointRect) {
	s.tabPoints = len(points) > 0
	if s.stripTabs == nil {
		s.stripTabs = map[string][]float64{}
	}
	clear(s.stripTabs)
	take := func(strip, id string) bool {
		var w float64
		if r, ok := rects[id]; !ok {
			return false
		} else if w = float64(r.W); s.tabPoints {
			w = points[id].W
		}
		s.stripTabs[strip] = append(s.stripTabs[strip], w)
		return true
	}
	prefixes := []string{""}
	for i := range s.panes {
		prefixes = append(prefixes, paneID(i))
	}
	if s.stripRoom == nil {
		s.stripRoom = map[string]float64{}
	}
	clear(s.stripRoom)
	span := func(id string) (from, to float64, ok bool) {
		r, ok := rects[id]
		if !ok {
			return 0, 0, false
		}
		if s.tabPoints {
			p := points[id]
			return p.X, p.X + p.W, true
		}
		return float64(r.X), float64(r.X + r.W), true
	}
	for _, pre := range prefixes {
		for i := 0; take(pre+idTabs, pre+tabPrefix+strconv.Itoa(i)); i++ {
		}
		// The room the strip has besides its tabs and split action: what
		// the shown file's folder may take at its far end.
		from, to, ok := span(pre + idTabs)
		if !ok {
			continue
		}
		room := to - from
		if n := len(s.stripTabs[pre+idTabs]); n > 0 {
			a, _, _ := span(pre + tabPrefix + "0")
			_, b, _ := span(pre + tabPrefix + strconv.Itoa(n-1))
			room -= b - a
		}
		if a, b, ok := span(pre + idEditorSplit); ok {
			room -= b - a
		}
		s.stripRoom[pre+idTabs] = room
	}
	for _, p := range s.terms.splits.leaves() {
		for _, i := range s.terms.in(p) {
			take(tid(p, idTermTabs), termTabPrefix+strconv.Itoa(i))
		}
	}
}
