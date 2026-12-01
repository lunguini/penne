package editor

import "testing"

func TestEditMovesLines(t *testing.T) {
	t.Parallel()
	e := Edit{From: 3, To: 4, Lines: 5} // lines 3–4 became 3–7: three more
	if d := e.Delta(); d != 3 {
		t.Fatalf("Delta = %d", d)
	}
	for line, want := range map[int]struct {
		at int
		ok bool
	}{
		2: {2, true},                 // before: stays
		3: {0, false}, 4: {0, false}, // replaced
		5: {8, true}, 9: {12, true}, // after: moves by the delta
	} {
		if at, ok := e.Moved(line); at != want.at || ok != want.ok {
			t.Errorf("Moved(%d) = %d, %v; want %d, %v", line, at, ok, want.at, want.ok)
		}
	}
	if d := (Edit{From: 2, To: 6, Lines: 1}).Delta(); d != -4 {
		t.Fatalf("a join's Delta = %d", d)
	}
}
