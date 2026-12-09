package diff

import (
	"slices"
	"testing"
)

func TestPick(t *testing.T) {
	t.Parallel()
	a := []string{"1", "2", "3", "4", "5"}
	b := []string{"1", "two", "3", "4", "4b", "5"}
	ops := Lines(a, b)
	all := func(int) bool { return true }
	none := func(int) bool { return false }
	if got := Pick(a, b, ops, all, all); !slices.Equal(got, b) {
		t.Fatalf("all = %q", got)
	}
	if got := Pick(a, b, ops, none, none); !slices.Equal(got, a) {
		t.Fatalf("none = %q", got)
	}
	// Only the added line 4b: the change of 2 stays out.
	got := Pick(a, b, ops, none, func(j int) bool { return j == 4 })
	if want := []string{"1", "2", "3", "4", "4b", "5"}; !slices.Equal(got, want) {
		t.Fatalf("4b alone = %q", got)
	}
	// The deletion of 2 without its replacement.
	got = Pick(a, b, ops, func(i int) bool { return i == 1 }, none)
	if want := []string{"1", "3", "4", "5"}; !slices.Equal(got, want) {
		t.Fatalf("deletion alone = %q", got)
	}
}

func TestHunk(t *testing.T) {
	t.Parallel()
	ops := []Op{{Kind: Equal}, {Kind: Delete}, {Kind: Insert}, {Kind: Equal}, {Kind: Insert}}
	for _, tc := range []struct{ i, from, to int }{{1, 1, 3}, {2, 1, 3}, {4, 4, 5}, {0, 0, 0}} {
		if from, to := Hunk(ops, tc.i); from != tc.from || to != tc.to {
			t.Errorf("Hunk(%d) = %d, %d, want %d, %d", tc.i, from, to, tc.from, tc.to)
		}
	}
}
