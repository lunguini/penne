package app

import (
	"strconv"
	"strings"
)

// splitBox is a pane or boxes side by side or, Down, stacked, each taking
// their Weight's share of the room. Pane indexes its kind's pane list.
type splitBox struct {
	Down   bool
	Kids   []splitBox
	Pane   int
	Weight float64 // share among its siblings (0 reads as 1)
	Term   bool
}

// splitRef names a pane in one of the workspace's pane lists.
type splitRef struct {
	Pane int
	Term bool
}

func leafBox(i int) splitBox     { return splitBox{Pane: i, Weight: 1} }
func termLeafBox(i int) splitBox { return splitBox{Pane: i, Weight: 1, Term: true} }
func emptyBox() splitBox         { return splitBox{Pane: -1} }

func (b splitBox) leaf() bool  { return len(b.Kids) == 0 && b.Pane >= 0 }
func (b splitBox) empty() bool { return len(b.Kids) == 0 && b.Pane < 0 }

func (b splitBox) weight() float64 {
	if b.Weight > 0 {
		return b.Weight
	}
	return 1
}

// refs is the panes in reading order: left to right, top to bottom.
func (b splitBox) refs() []splitRef {
	if b.leaf() {
		return []splitRef{{Pane: b.Pane, Term: b.Term}}
	}
	if b.empty() {
		return nil
	}
	var out []splitRef
	for _, k := range b.Kids {
		out = append(out, k.refs()...)
	}
	return out
}

// leaves lists editor panes in reading order.
func (b splitBox) leaves() []int { return b.leavesOf(false) }

// leavesOf lists panes of one kind in reading order.
func (b splitBox) leavesOf(term bool) []int {
	var out []int
	for _, ref := range b.refs() {
		if ref.Term == term {
			out = append(out, ref.Pane)
		}
	}
	return out
}

// insert puts editor pane n next to editor pane at. The two share at's
// room. It reports whether at was found.
func (b *splitBox) insert(at, n int, down, before bool) bool {
	return b.insertRef(splitRef{Pane: at}, splitRef{Pane: n}, down, before)
}

// insertRef puts pane n next to at, preserving the target's share.
func (b *splitBox) insertRef(at, n splitRef, down, before bool) bool {
	pair := func() []splitBox {
		if before {
			return []splitBox{boxFor(n), boxFor(at)}
		}
		return []splitBox{boxFor(at), boxFor(n)}
	}
	if b.empty() {
		return false
	}
	if b.leaf() {
		if refOf(*b) != at {
			return false
		}
		*b = splitBox{Down: down, Weight: b.weight(), Kids: pair()}
		return true
	}
	for i := range b.Kids {
		k := &b.Kids[i]
		if !k.leaf() {
			if k.insertRef(at, n, down, before) {
				return true
			}
			continue
		}
		if refOf(*k) != at {
			continue
		}
		if b.Down != down {
			*k = splitBox{Down: down, Weight: k.weight(), Kids: pair()}
			return true
		}
		half := k.weight() / 2
		k.Weight = half
		nb := boxFor(n)
		nb.Weight = half
		j := i + 1
		if before {
			j = i
		}
		b.Kids = append(b.Kids[:j], append([]splitBox{nb}, b.Kids[j:]...)...)
		return true
	}
	return false
}

func refOf(b splitBox) splitRef { return splitRef{Pane: b.Pane, Term: b.Term} }

func boxFor(ref splitRef) splitBox {
	if ref.Term {
		return termLeafBox(ref.Pane)
	}
	return leafBox(ref.Pane)
}

// remove takes editor pane i out and renumbers the editor panes after it.
func (b *splitBox) remove(i int) { b.removeRef(splitRef{Pane: i}) }

// removeRef removes one leaf and renumbers only the matching pane list.
func (b *splitBox) removeRef(ref splitRef) {
	if b.removeLeaf(ref) {
		b.renumber(ref.Term, ref.Pane)
	}
}

func (b *splitBox) removeLeaf(ref splitRef) bool {
	if b.empty() {
		return false
	}
	if b.leaf() {
		if refOf(*b) != ref {
			return false
		}
		*b = emptyBox()
		return true
	}
	removed := false
	kids := b.Kids[:0]
	for i := range b.Kids {
		k := b.Kids[i]
		if k.removeLeaf(ref) {
			removed = true
		}
		if !k.empty() {
			kids = append(kids, k)
		}
	}
	if !removed {
		return false
	}
	b.Kids = kids
	if len(b.Kids) == 0 {
		*b = emptyBox()
	} else if len(b.Kids) == 1 {
		w := b.weight()
		*b = b.Kids[0]
		b.Weight = w
	}
	return true
}

func (b *splitBox) renumber(term bool, removed int) {
	if b.leaf() {
		if b.Term == term && b.Pane > removed {
			b.Pane--
		}
		return
	}
	for i := range b.Kids {
		b.Kids[i].renumber(term, removed)
	}
}

// at is the box at path (indexes of Kids from the root), or nil.
func (b *splitBox) at(path []int) *splitBox {
	for _, i := range path {
		if b.leaf() || b.empty() || i < 0 || i >= len(b.Kids) {
			return nil
		}
		b = &b.Kids[i]
	}
	if b.empty() {
		return nil
	}
	return b
}

// pathOf is the path to editor pane i's box, ok false when it is not in b.
func (b splitBox) pathOf(i int) ([]int, bool) {
	return b.pathOfRef(splitRef{Pane: i})
}

// pathOfRef is the path to a pane's box, ok false when it is not in b.
func (b splitBox) pathOfRef(ref splitRef) ([]int, bool) {
	if b.empty() {
		return nil, false
	}
	if b.leaf() {
		return nil, refOf(b) == ref
	}
	for k, kid := range b.Kids {
		if p, ok := kid.pathOfRef(ref); ok {
			return append([]int{k}, p...), true
		}
	}
	return nil, false
}

// pathOfVisible maps a box path in the tree with hidden terminals pruned
// back into this tree.
func (b splitBox) pathOfVisible(path []int) ([]int, bool) {
	var actual []int
	for {
		if b.leaf() || b.empty() {
			return actual, len(path) == 0
		}
		children := b.visibleChildren()
		if len(children) == 1 {
			actual = append(actual, children[0])
			b = b.Kids[children[0]]
			continue
		}
		if len(path) == 0 {
			return actual, len(children) > 1
		}
		i := path[0]
		if i < 0 || i >= len(children) {
			return nil, false
		}
		child := children[i]
		actual = append(actual, child)
		b = b.Kids[child]
		path = path[1:]
	}
}

func (b splitBox) visibleChildren() []int {
	var out []int
	for i, child := range b.Kids {
		if !withoutTerminals(child).empty() {
			out = append(out, i)
		}
	}
	return out
}

// firstTerminal is the first terminal leaf in reading order, or -1.
func (b splitBox) firstTerminal() int {
	for _, ref := range b.refs() {
		if ref.Term {
			return ref.Pane
		}
	}
	return -1
}

// topRightTerminal is the rightmost terminal leaf touching the top edge,
// or -1 when none does.
func (b splitBox) topRightTerminal() int {
	b = withoutEditors(b)
	for !b.leaf() {
		if b.empty() {
			return -1
		}
		if b.Down {
			b = b.Kids[0]
		} else {
			b = b.Kids[len(b.Kids)-1]
		}
	}
	if b.Term {
		return b.Pane
	}
	return -1
}

func withoutTerminals(b splitBox) splitBox { return withoutKind(b, false) }

func withoutEditors(b splitBox) splitBox { return withoutKind(b, true) }

func withoutKind(b splitBox, term bool) splitBox {
	if b.leaf() {
		if b.Term != term {
			return emptyBox()
		}
		return b
	}
	if b.empty() {
		return b
	}
	kids := make([]splitBox, 0, len(b.Kids))
	for _, k := range b.Kids {
		if visible := withoutKind(k, term); !visible.empty() {
			kids = append(kids, visible)
		}
	}
	switch len(kids) {
	case 0:
		return emptyBox()
	case 1:
		kids[0].Weight = b.weight()
		return kids[0]
	default:
		b.Kids = kids
		return b
	}
}

// terminalOnTop reports whether terminal pane p touches the top edge.
func (b splitBox) terminalOnTop(p int) bool {
	if b.empty() {
		return false
	}
	if b.leaf() {
		return b.Term && b.Pane == p
	}
	for i, k := range b.Kids {
		if i > 0 && b.Down {
			break
		}
		if k.terminalOnTop(p) {
			return true
		}
	}
	return false
}

// borderBeforeTerminal is the horizontal border immediately above p when
// p is at the top of a stacked sibling box.
func (b splitBox) borderBeforeTerminal(p int) ([]int, int, bool) {
	ref := splitRef{Pane: p, Term: true}
	return b.borderBefore(ref, nil)
}

func (b splitBox) borderBefore(ref splitRef, path []int) ([]int, int, bool) {
	if b.leaf() || b.empty() {
		return nil, 0, false
	}
	for i := range b.Kids {
		child := b.Kids[i]
		childPath := append(append([]int(nil), path...), i)
		if child.pathHasTop(ref) {
			if b.Down && i > 0 {
				return append([]int(nil), path...), i, true
			}
			if p, n, ok := child.borderBefore(ref, childPath); ok {
				return p, n, true
			}
		}
	}
	return nil, 0, false
}

func (b splitBox) pathHasTop(ref splitRef) bool {
	if b.leaf() {
		return refOf(b) == ref
	}
	if b.empty() {
		return false
	}
	if b.Down {
		return len(b.Kids) > 0 && b.Kids[0].pathHasTop(ref)
	}
	for _, k := range b.Kids {
		if k.pathHasTop(ref) {
			return true
		}
	}
	return false
}

// Layout IDs: each workspace box is wrapped as splitBoxPrefix + its path
// ("r", "r.0", "r.0.1"), and the border before Kids[i] is splitBorderPrefix
// + the box's path + ":" + i.
const (
	splitBoxPrefix    = "split.box:"
	splitBorderPrefix = "split.border:"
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
