package app

import (
	"math"
	"sort"

	"github.com/lunguini/flatte/flatui/layout"
)

// A list whose rows are not all one height (the Problems window's wrapped
// messages) keeps each row's height in lines: measured from the last
// layout for a row drawn at the current width, estimated for one not yet
// drawn. listLines places its rows by them (spans), pages by the view's
// height (pageFrom) and reveals a row whole (revealRow); a list of equal
// rows leaves sized empty and keeps window, page and the package's
// revealRow.

// rowHeights is each row's height in lines and their tops (tops[i] the
// lines above row i, tops[n] the whole list's).
type rowHeights struct {
	heights []float64
	tops    []float64
}

// sizeRows is heights as a list's rows.
func sizeRows(heights []float64) rowHeights {
	tops := make([]float64, len(heights)+1)
	for i, h := range heights {
		tops[i+1] = tops[i] + h
	}
	return rowHeights{heights: heights, tops: tops}
}

// varied reports a list sized row by row.
func (l listLines) varied() bool { return l.sized.tops != nil }

// rowSpan is row i's top and height in lines.
func (l listLines) rowSpan(i int) (top, h float64) {
	if l.varied() {
		i = min(max(i, 0), len(l.sized.heights)-1)
		if i < 0 {
			return 0, 0
		}
		return l.sized.tops[i], l.sized.heights[i]
	}
	per := max(l.row, 1)
	return float64(i) * per, per
}

// total is the height of n rows in lines.
func (l listLines) total(n int) float64 {
	if l.varied() {
		return l.sized.tops[min(n, len(l.sized.heights))]
	}
	return float64(n) * max(l.row, 1)
}

// rowAt is the row at line y of n rows (the last for y past them).
func (l listLines) rowAt(n int, y float64) int {
	if n <= 0 {
		return 0
	}
	if !l.varied() {
		return min(max(int(y/max(l.row, 1)), 0), n-1)
	}
	n = min(n, len(l.sized.heights))
	// The first row whose bottom is below y.
	return min(sort.Search(n, func(i int) bool { return l.sized.tops[i+1] > y }), n-1)
}

// spans is the rows of n worth drawing at scroll, first to end, and the
// lines of the rows above and below them, which the view holds with
// spacers (spacerLines) so the content is the whole list's height.
func (l listLines) spans(n int, scroll float64) (first, end int, above, below float64) {
	if !l.varied() {
		var per float64
		first, end, per = l.window(n, scroll)
		return first, end, float64(first) * per, float64(n-end) * per
	}
	n = min(n, len(l.sized.heights))
	if l.view <= 0 {
		end = min(n, maxRenderedLines)
		return 0, end, 0, l.total(n) - l.total(end)
	}
	first = l.rowAt(n, scroll)
	end = min(l.rowAt(n, scroll+l.view)+2, n) // a row past the bottom, as window draws
	return first, end, l.sized.tops[first], l.total(n) - l.sized.tops[end]
}

// reveal is the scroll offset that shows row i whole (its top, when it is
// taller than the view).
func (l listLines) reveal(scroll float64, i int, whole bool) float64 {
	if l.view <= 0 {
		return scroll
	}
	top, h := l.rowSpan(i)
	if h > l.view {
		return top // a row taller than the view: its start
	}
	return revealSpan(scroll, top, top+h, l.view, whole)
}

// pageFrom is the row a page key moves to from row i of n (dir 1 down, -1
// up): a view's height less the row's own, so the row picked was on
// screen, and one row at least.
func (l listLines) pageFrom(i, n, dir int) int {
	if !l.varied() {
		return min(max(i+dir*l.page(), 0), max(n-1, 0))
	}
	top, h := l.rowSpan(i)
	step := max(l.view-h, h)
	j := l.rowAt(n, top+float64(dir)*step)
	if dir > 0 && j <= i {
		j = i + 1
	}
	if dir < 0 && j >= i {
		j = i - 1
	}
	return min(max(j, 0), max(n-1, 0))
}

// spacerLines holds lines of a list's height, or nothing: whole lines in
// a terminal, points in a window.
func (s *State) spacerLines(lines float64) layout.Node {
	h := layout.Fixed(int(math.Round(lines)))
	if s.line > 0 {
		h = layout.Points(int(math.Round(lines * s.line)))
	}
	return layout.Col{NodeBase: layout.NodeBase{H: h}}
}
