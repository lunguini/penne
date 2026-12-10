package app

import "github.com/lunguini/flatte/flatui/layout"

// fitting is which split layouts have restored shares still to fit.
type fitting uint8

const (
	fitWorkspace fitting = 1 << iota
)

// fitRestored fits restored split shares to the frame just laid out, each
// split layout once it shows, so a layout kept from a larger frame leaves
// no pane below the smallest size a drag leaves.
func (s *State) fitRestored() {
	if s.restore.fit&fitWorkspace == 0 {
		return
	}
	if s.hasTerminalOnlyPane() && !s.termsInWorkspace() {
		visible := s.workspaceTree()
		if fitSplits("", &visible, s.splitRects) {
			syncVisibleWeights(s, &s.splits, visible)
		}
		return // hidden terminal boxes still need fitting when they show
	}
	if fitSplits("", &s.splits, s.splitRects) {
		s.restore.fit &^= fitWorkspace
	}
}

// syncVisibleWeights copies fits made against a tree with hidden terminals
// back into the corresponding editor boxes of the stored tree.
func syncVisibleWeights(s *State, actual *splitBox, visible splitBox) bool {
	projected := s.withoutTerminalOnly(*actual)
	if sameSplitShape(projected, visible) {
		return copyProjectedWeights(s, actual, visible)
	}
	if actual.leaf() || actual.empty() {
		return false
	}
	for i := range actual.Kids {
		if syncVisibleWeights(s, &actual.Kids[i], visible) {
			return true
		}
	}
	return false
}

func copyProjectedWeights(s *State, actual *splitBox, visible splitBox) bool {
	actual.Weight = visible.Weight
	if visible.leaf() {
		if actual.leaf() {
			return refOf(*actual) == refOf(visible)
		}
		for i := range actual.Kids {
			if !s.withoutTerminalOnly(actual.Kids[i]).empty() {
				return copyProjectedWeights(s, &actual.Kids[i], visible)
			}
		}
		return false
	}
	if actual.leaf() || actual.empty() {
		return false
	}
	first := -1
	count := 0
	for i := range actual.Kids {
		if !s.withoutTerminalOnly(actual.Kids[i]).empty() {
			first, count = i, count+1
		}
	}
	if count == 1 && !sameSplitShape(*actual, visible) {
		actual.Kids[first].Weight = visible.Weight
		return copyProjectedWeights(s, &actual.Kids[first], visible)
	}
	if actual.Down != visible.Down {
		return false
	}
	visibleChild := 0
	for i := range actual.Kids {
		if s.withoutTerminalOnly(actual.Kids[i]).empty() {
			continue
		}
		if visibleChild >= len(visible.Kids) {
			return false
		}
		child := visible.Kids[visibleChild]
		actual.Kids[i].Weight = child.Weight
		if !copyProjectedWeights(s, &actual.Kids[i], child) {
			return false
		}
		visibleChild++
	}
	return visibleChild == len(visible.Kids)
}

func sameSplitShape(a, b splitBox) bool {
	switch {
	case a.empty() || b.empty():
		return a.empty() && b.empty()
	case a.leaf() || b.leaf():
		return a.leaf() && b.leaf() && refOf(a) == refOf(b)
	case a.Down != b.Down || len(a.Kids) != len(b.Kids):
		return false
	}
	for i := range a.Kids {
		if !sameSplitShape(a.Kids[i], b.Kids[i]) {
			return false
		}
	}
	return true
}

// fitSplits fits tree, laid out with IDs beginning ids, to its rects; it
// reports false when the tree is split but not laid out (yet).
func fitSplits(ids string, tree *splitBox, rects map[string]layout.Rect) bool {
	if tree.leaf() || tree.empty() {
		return true
	}
	root, ok := rects[ids+splitBoxPrefix+pathString(nil)]
	if !ok {
		return false
	}
	kids := 0
	for i := range tree.Kids {
		r, ok := rects[ids+splitBoxPrefix+pathString([]int{i})]
		if !ok {
			return false
		}
		kids += along(r, tree.Down)
	}
	// The borders between boxes: a column (or line) in a terminal, a gap
	// in a window.
	gap := float64(along(root, tree.Down)-kids) / float64(len(tree.Kids)-1)
	fitBox(tree, float64(root.W), float64(root.H), max(gap, 0))
	return true
}

func along(r layout.Rect, down bool) int {
	if down {
		return r.H
	}
	return r.W
}

// fitBox fits b's shares to a w by h box, gap between its boxes.
func fitBox(b *splitBox, w, h, gap float64) {
	if b.leaf() {
		return
	}
	room := w
	if b.Down {
		room = h
	}
	room -= gap * float64(len(b.Kids)-1)
	weights := make([]float64, len(b.Kids))
	needs := make([]float64, len(b.Kids))
	total := 0.0
	for i, k := range b.Kids {
		weights[i], needs[i] = k.weight(), least(k, b.Down, gap)
		total += weights[i]
	}
	sizes, changed := fitShares(weights, needs, room)
	for i := range b.Kids {
		if changed {
			b.Kids[i].Weight = total * sizes[i] / room
		}
		kw, kh := w, h
		if b.Down {
			kh = room * b.Kids[i].weight() / total
		} else {
			kw = room * b.Kids[i].weight() / total
		}
		fitBox(&b.Kids[i], kw, kh, gap)
	}
}

// least is the room box b needs along a split down (or across).
func least(b splitBox, down bool, gap float64) float64 {
	if b.leaf() {
		if down {
			return minSplitLines
		}
		return minSplitCols
	}
	n := 0.0
	for _, k := range b.Kids {
		if b.Down == down {
			n += least(k, down, gap)
		} else {
			n = max(n, least(k, down, gap))
		}
	}
	if b.Down == down {
		n += gap * float64(len(b.Kids)-1)
	}
	return n
}

// fitShares divides room among boxes by weight, raising each box short of
// its need to it at the others' expense. It reports false, the sizes
// unset, when every box already has its need, or there is not room for
// all of them (they are left as they are).
func fitShares(weights, needs []float64, room float64) ([]float64, bool) {
	sum := 0.0
	for _, n := range needs {
		sum += n
	}
	if room < sum {
		return nil, false
	}
	raised := make([]bool, len(weights))
	changed := false
	for {
		free, w := room, 0.0
		for i := range weights {
			if raised[i] {
				free -= needs[i]
			} else {
				w += weights[i]
			}
		}
		more := false
		for i := range weights {
			if !raised[i] && free*weights[i]/w < needs[i] {
				raised[i], more, changed = true, true, true
			}
		}
		if more {
			continue
		}
		if !changed {
			return nil, false
		}
		sizes := make([]float64, len(weights))
		for i := range weights {
			sizes[i] = needs[i]
			if !raised[i] {
				sizes[i] = free * weights[i] / w
			}
		}
		return sizes, true
	}
}
