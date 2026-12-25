package diff

import (
	"strings"
	"testing"
)

func TestPart(t *testing.T) {
	t.Parallel()
	var a []string
	for i := range 60 {
		a = append(a, strings.Repeat("x", i+1))
	}
	b := append([]string(nil), a...)
	b[4], b[30], b[31], b[55] = "one", "two", "three", "four"
	rows := Rows(Lines(a, b), 3, true)
	got := Part(rows, 3, func(r Row) bool { return r.B == 31 })
	if len(got) != 10 || !got[0].Outside || got[0].Text != "⋯  1 change above" || got[1].B != 27 || got[4].B != 30 || got[9].Text != "⋯  1 change below" {
		t.Fatalf("%+v", got)
	}
	if got := Part(rows, 3, func(r Row) bool { return r.B == 4 }); got[0].Outside || got[len(got)-1].Text != "⋯  2 changes below" {
		t.Fatalf("nothing above: %+v", got)
	}
	if got := Part(rows, 3, func(Row) bool { return false }); len(got) != len(rows) {
		t.Fatal("a part of no line hid the file")
	}
}
