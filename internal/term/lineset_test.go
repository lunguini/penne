package term

import (
	"math/rand/v2"
	"testing"
)

// lineSet answers as the map it replaced, through adds out of order and
// prunes.
func TestLineSetMatchesAMap(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(1, 2))
	var l lineSet
	want := map[int]bool{}
	first := 0
	for range 5000 {
		switch r.IntN(10) {
		case 0:
			first += r.IntN(100)
			l.dropBelow(first)
			for line := range want {
				if line < first {
					delete(want, line)
				}
			}
		default:
			line := first + r.IntN(400)
			l.add(line)
			want[line] = true
		}
		for line := first - 70; line < first+500; line++ {
			if l.has(line) != want[line] {
				t.Fatalf("line %d: has %v, want %v", line, l.has(line), want[line])
			}
		}
		if l.count() != len(want) {
			t.Fatalf("count %d, want %d", l.count(), len(want))
		}
	}
	c := l.clone()
	l.add(first + 1000)
	if c.has(first + 1000) {
		t.Fatal("a clone changed with the set")
	}
}
