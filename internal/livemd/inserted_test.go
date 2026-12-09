package livemd

import "testing"

// Inserted text shows in the display without being in the source: a
// position at an insertion is before it, one after it past it, and the
// inserted bytes map back to where they are inserted.
func TestInserted(t *testing.T) {
	t.Parallel()
	d := Inserted("x := f(a)", []Insert{{At: 1, Text: ": int"}, {At: 7, Text: "n: "}})
	if d.Text != "x: int := f(n: a)" {
		t.Fatalf("text = %q", d.Text)
	}
	for src, want := range map[int]int{0: 0, 1: 1, 2: 7, 7: 12, 8: 16, 9: 17} {
		if got := d.Disp(src); got != want {
			t.Errorf("Disp(%d) = %d, want %d", src, got, want)
		}
	}
	for disp, want := range map[int]int{0: 0, 1: 1, 3: 1, 6: 1, 7: 2, 12: 7, 14: 7, 15: 7, 16: 8, 17: 9} {
		if got := d.Src(disp); got != want {
			t.Errorf("Src(%d) = %d, want %d", disp, got, want)
		}
	}
	if len(d.Inserts) != 2 || d.Inserts[0] != [2]int{1, 6} || d.Inserts[1] != [2]int{12, 15} {
		t.Fatalf("inserts = %v", d.Inserts)
	}
	if got := Inserted("ab", []Insert{{At: 2, Text: "!"}}); got.Text != "ab!" || got.Disp(2) != 2 || got.Src(3) != 2 {
		t.Fatalf("at the end: %+v", got)
	}
}
