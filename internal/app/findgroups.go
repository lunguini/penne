package app

import (
	"strconv"

	"github.com/lunguini/penne/internal/search"
)

// Find in Files' groups: a folder of Files (with several) and a file fold
// away under their rows, as in VS Code's search view. What is folded is
// the search's: a new search shows every group again. The rows stay as
// they arrived; the pane draws and moves through those shown.

// groupKey is the key a folder or file row folds under ("" for a hit).
func groupKey(row searchRow) string {
	switch row.kind {
	case searchSection:
		return "\x00" + row.section // no path begins with NUL
	case searchFile:
		return row.section + "\x00" + row.path
	}
	return ""
}

// folded reports row i a folded folder or file.
func (sr *searchState) folded(i int) bool {
	k := groupKey(sr.rows[i])
	return k != "" && sr.collapsed[k]
}

// fold folds row i's group, or unfolds it; the pick, when it was inside,
// moves to the row.
func (sr *searchState) fold(i int, fold bool) {
	k := groupKey(sr.rows[i])
	if k == "" {
		return
	}
	if sr.collapsed == nil {
		sr.collapsed = map[string]bool{}
	}
	sr.collapsed[k] = fold
	if fold && sr.sel >= 0 && sr.sel < len(sr.rows) && sr.hidden(sr.sel) {
		sr.sel = i
	}
}

// hidden reports row i inside a folded group.
func (sr *searchState) hidden(i int) bool {
	row := sr.rows[i]
	switch row.kind {
	case searchFile:
		return sr.collapsed["\x00"+row.section]
	case searchHit:
		return sr.collapsed["\x00"+row.section] || sr.collapsed[row.section+"\x00"+row.path]
	}
	return false
}

// shown is the rows the pane shows, in order: those in no folded group.
func (sr *searchState) shown() []int {
	out := make([]int, 0, len(sr.rows))
	for i := range sr.rows {
		if !sr.hidden(i) {
			out = append(out, i)
		}
	}
	return out
}

// stop reports where the arrows stop: a hit, or a folded group (an open
// one's first row inside comes next anyway).
func (sr *searchState) stop(i int) bool {
	return sr.rows[i].kind == searchHit || sr.folded(i)
}

// nextStop is the place in shown of the first stop from p, d places at a
// time; p when there is none.
func (sr *searchState) nextStop(shown []int, p, d int) int {
	for q := p + d; q >= 0 && q < len(shown); q += d {
		if sr.stop(shown[q]) {
			return q
		}
	}
	return p
}

// stopNear is the stop at place p in shown, else the nearest after it,
// else before it.
func (sr *searchState) stopNear(shown []int, p int) int {
	p = min(max(p, 0), len(shown)-1)
	if sr.stop(shown[p]) {
		return p
	}
	if q := sr.nextStop(shown, p, 1); q != p {
		return q
	}
	return sr.nextStop(shown, p, -1)
}

// parentRow is the row row i is in: a hit's file, a file's folder; -1 for
// none.
func (sr *searchState) parentRow(i int) int {
	if i < 0 || i >= len(sr.rows) {
		return -1
	}
	want := searchFile
	switch sr.rows[i].kind {
	case searchSection:
		return -1
	case searchFile:
		want = searchSection
	}
	for j := i - 1; j >= 0; j-- {
		if sr.rows[j].kind == want {
			return j
		}
		if sr.rows[j].kind == searchSection {
			return -1
		}
	}
	return -1
}

// sectionHits is how many hits folder row i has.
func (sr *searchState) sectionHits(i int) int {
	n := 0
	for j := i + 1; j < len(sr.rows) && sr.rows[j].kind != searchSection; j++ {
		if sr.rows[j].kind == searchFile {
			n += sr.rows[j].count
		}
	}
	return n
}

// lastLineDigits is how many digits the last line number among file row
// f's hits has: the width of its hits' line gutter.
func (sr *searchState) lastLineDigits(f int) int {
	widest := 1
	for j := f + 1; j < len(sr.rows) && sr.rows[j].kind == searchHit; j++ {
		widest = max(widest, len(strconv.Itoa(sr.rows[j].hit.Match.From.Line+1)))
	}
	return widest
}

// digitsOf is lastLineDigits of a file's hits, in order.
func digitsOf(hits []search.Hit) int {
	if len(hits) == 0 {
		return 1
	}
	return len(strconv.Itoa(hits[len(hits)-1].Match.From.Line + 1))
}
