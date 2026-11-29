package app

import (
	"slices"
	"testing"
)

func TestSplitBoxInsertAndRemove(t *testing.T) {
	t.Parallel()
	b := leafBox(0)
	b.insert(0, 1, false, false) // 0 | 1
	if !slices.Equal(b.leaves(), []int{0, 1}) || b.Down {
		t.Fatalf("split right: %+v", b)
	}
	b.insert(1, 2, true, false) // 0 | (1 / 2)
	if !slices.Equal(b.leaves(), []int{0, 1, 2}) || b.Kids[1].leaf() || !b.Kids[1].Down {
		t.Fatalf("split down: %+v", b)
	}
	b.insert(0, 3, false, true) // 3 | 0 | (1 / 2): same direction, a sibling sharing 0's room
	if !slices.Equal(b.leaves(), []int{3, 0, 1, 2}) || len(b.Kids) != 3 || b.Kids[0].Weight != 0.5 || b.Kids[1].Weight != 0.5 {
		t.Fatalf("split left: %+v", b)
	}
	if p, ok := b.pathOf(2); !ok || !slices.Equal(p, []int{2, 1}) {
		t.Fatalf("path of 2: %v %v", p, ok)
	}
	if b.at([]int{2}) == nil || b.at([]int{2}).Down != true || b.at([]int{5}) != nil {
		t.Fatal("at")
	}
	b.remove(1) // 3 | 0 | 2 → renumbered 2 | 0 | 1; the stacked box folds
	if !slices.Equal(b.leaves(), []int{2, 0, 1}) || !b.Kids[2].leaf() || b.Kids[2].Weight != 1 {
		t.Fatalf("remove 1: %+v", b)
	}
	b.remove(2)
	b.remove(0) // one left: the root is that pane
	if !b.leaf() || b.Pane != 0 {
		t.Fatalf("down to one: %+v", b)
	}
	if b.insert(7, 8, false, false) {
		t.Error("inserted next to a pane that is not there")
	}
}

func TestSplitIDs(t *testing.T) {
	t.Parallel()
	for _, path := range [][]int{nil, {0}, {2, 1}} {
		got, ok := parsePath(pathString(path))
		if !ok || !slices.Equal(got, path) {
			t.Errorf("%v round-trips to %v %v", path, got, ok)
		}
	}
	if p, i, ok := borderOf(splitBorderPrefix + "r.1:2"); !ok || !slices.Equal(p, []int{1}) || i != 2 {
		t.Errorf("border: %v %d %v", p, i, ok)
	}
	for _, bad := range []string{splitBorderPrefix + "r:0", splitBorderPrefix + "x:1", splitBorderPrefix + "r.a:1", "tab:1"} {
		if _, _, ok := borderOf(bad); ok {
			t.Errorf("%q read as a border", bad)
		}
	}
}
