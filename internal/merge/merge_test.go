package merge

import (
	"slices"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	t.Parallel()
	text := `a
<<<<<<< HEAD
ours 1
ours 2
||||||| base
base
=======
theirs
>>>>>>> feature
b
<<<<<<< HEAD
=======
only theirs
>>>>>>> feature
`
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	segs, ok := Parse(lines)
	if !ok || len(segs) != 4 || conflicts(segs) != 2 {
		t.Fatalf("segments %+v ok %v", segs, ok)
	}
	c := segs[1]
	if !slices.Equal(c.Ours, []string{"ours 1", "ours 2"}) || !c.HasBase || !slices.Equal(c.Base, []string{"base"}) ||
		!slices.Equal(c.Theirs, []string{"theirs"}) || c.OursLabel != "HEAD" || c.TheirsLabel != "feature" || c.BaseLabel != "base" {
		t.Fatalf("first conflict %+v", c)
	}
	if e := segs[3]; len(e.Ours) != 0 || !slices.Equal(e.Theirs, []string{"only theirs"}) || e.HasBase {
		t.Fatalf("second conflict %+v", e)
	}
	// Written back with their markers, the text is what it was.
	var back []string
	for _, s := range segs {
		back = append(back, s.Markers()...)
	}
	if !slices.Equal(back, lines) {
		t.Fatalf("round trip:\n%s", strings.Join(back, "\n"))
	}
}

func TestParseHalfEdited(t *testing.T) {
	t.Parallel()
	lines := []string{"a", "<<<<<<< HEAD", "x", "b"} // no ======= or >>>>>>>
	segs, ok := Parse(lines)
	if ok || conflicts(segs) != 0 || len(segs) != 1 || !slices.Equal(segs[0].Common, lines) {
		t.Fatalf("%+v %v", segs, ok)
	}
	// Seven characters that are no marker (a longer run, no space) stay text.
	if segs, ok := Parse([]string{"<<<<<<<<", "=======x"}); !ok || conflicts(segs) != 0 {
		t.Fatalf("not markers: %+v", segs)
	}
}

// conflicts is how many of segs are conflicts.
func conflicts(segs []Segment) int {
	n := 0
	for _, s := range segs {
		if s.Conflict {
			n++
		}
	}
	return n
}
