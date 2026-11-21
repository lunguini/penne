package app

import (
	"strconv"
	"strings"
)

// splitBox is the editor's split layout: one pane (no Kids), or boxes side
// by side or, Down, stacked, each taking its Weight's share of the room.
// Panes are indexes into State.panes.
type splitBox struct {
	Down   bool
	Kids   []splitBox
	Pane   int
	Weight float64 // share among its siblings (0 reads as 1)
}

func leafBox(i int) splitBox { return splitBox{Pane: i, Weight: 1} }

func (b splitBox) leaf() bool { return len(b.Kids) == 0 }

func (b splitBox) weight() float64 {
	if b.Weight > 0 {
		return b.Weight
	}
	return 1
}

// leaves is the panes in reading order: left to right, top to bottom.
func (b splitBox) leaves() []int {
	if b.leaf() {
		return []int{b.Pane}
	}
	var out []int
	for _, k := range b.Kids {
		out = append(out, k.leaves()...)
	}
	return out
}

// insert puts pane n next to pane at: beside it, or below it when down;
// before it (left or above) when before. The two share at's room. It
// reports whether at was found.
func (b *splitBox) insert(at, n int, down, before bool) bool {
	pair := func() []splitBox {
		if before {
			return []splitBox{leafBox(n), leafBox(at)}
		}
		return []splitBox{leafBox(at), leafBox(n)}
	}
	if b.leaf() {
		if b.Pane != at {
			return false
		}
		*b = splitBox{Down: down, Weight: b.weight(), Kids: pair()}
		return true
	}
	for i := range b.Kids {
		k := &b.Kids[i]
		if !k.leaf() {
			if k.insert(at, n, down, before) {
				return true
			}
			continue
		}
		if k.Pane != at {
			continue
		}
		if b.Down != down {
			*k = splitBox{Down: down, Weight: k.weight(), Kids: pair()}
			return true
		}
		half := k.weight() / 2
		k.Weight = half
		nb := splitBox{Pane: n, Weight: half}
		j := i + 1
		if before {
			j = i
		}
		b.Kids = append(b.Kids[:j], append([]splitBox{nb}, b.Kids[j:]...)...)
		return true
	}
	return false
}

// remove takes pane i out (its room goes to its siblings), folds a box
// left with one child into it, and renumbers the panes after i, as
// removing i from State.panes does. The root itself must not be i alone.
func (b *splitBox) remove(i int) {
	if !b.leaf() {
		kids := b.Kids[:0]
		for _, k := range b.Kids {
			if k.leaf() && k.Pane == i {
				continue
			}
			k.remove(i)
			kids = append(kids, k)
		}
		b.Kids = kids
		if len(b.Kids) == 1 {
			w := b.weight()
			*b = b.Kids[0]
			b.Weight = w
		}
		return
	}
	if b.Pane > i {
		b.Pane--
	}
}

// at is the box at path (indexes of Kids from the root), or nil.
func (b *splitBox) at(path []int) *splitBox {
	for _, i := range path {
		if b.leaf() || i < 0 || i >= len(b.Kids) {
			return nil
		}
		b = &b.Kids[i]
	}
	return b
}

// pathOf is the path to pane i's box, ok false when it is not in b.
func (b splitBox) pathOf(i int) ([]int, bool) {
	if b.leaf() {
		return nil, b.Pane == i
	}
	for k, kid := range b.Kids {
		if p, ok := kid.pathOf(i); ok {
			return append([]int{k}, p...), true
		}
	}
	return nil, false
}

// Layout IDs: each box in the editor area is wrapped as splitBoxPrefix +
// its path ("r", "r.0", "r.0.1"), and the border before Kids[i] of the
// box at path is splitBorderPrefix + path + ":" + i.
const (
	splitBoxPrefix    = "ebox:"
	splitBorderPrefix = "esplit:"
)

func pathString(path []int) string {
	var b strings.Builder
	b.WriteString("r")
	for _, i := range path {
		b.WriteByte('.')
		b.WriteString(strconv.Itoa(i))
	}
	return b.String()
}

func parsePath(s string) ([]int, bool) {
	parts := strings.Split(s, ".")
	if parts[0] != "r" {
		return nil, false
	}
	var path []int
	for _, p := range parts[1:] {
		i, err := strconv.Atoi(p)
		if err != nil || i < 0 {
			return nil, false
		}
		path = append(path, i)
	}
	return path, true
}

// borderOf reads a border's ID: the box's path and the kid it comes before.
func borderOf(id string) (path []int, i int, ok bool) {
	rest, found := strings.CutPrefix(id, splitBorderPrefix)
	if !found {
		return nil, 0, false
	}
	ps, is, found := strings.Cut(rest, ":")
	if !found {
		return nil, 0, false
	}
	path, ok = parsePath(ps)
	i, err := strconv.Atoi(is)
	if !ok || err != nil || i < 1 {
		return nil, 0, false
	}
	return path, i, true
}
