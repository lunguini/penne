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
		if marked := s.Markers(); s.Conflict { // each knows where it is in the file
			from := 0
			for k, line := range marked {
				if at := s.MarkersLine(k); at >= 0 {
					from++
					if lines[at] != line {
						t.Errorf("line %d of the conflict, %q, is said to be the file's %d, %q", k, line, at, lines[at])
					}
				}
			}
			if sides := len(s.Ours) + len(s.Base) + len(s.Theirs); from != sides || s.MarkersLine(len(marked)) != -1 || s.MarkersLine(0) != -1 {
				t.Errorf("%d lines have a place, want %d", from, sides)
			}
		}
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

// A segment's lines know where they are in the lines read: a conflict's
// ours after its "<<<<<<<", its base after "|||||||", its theirs after
// "=======".
func TestSegmentLinesKnowTheFile(t *testing.T) {
	t.Parallel()
	lines := []string{"a", "<<<<<<< HEAD", "ours1", "ours2", "||||||| base", "the base", "=======", "theirs", ">>>>>>> topic", "b"}
	segs, ok := Parse(lines)
	if !ok || len(segs) != 3 {
		t.Fatalf("%v %+v", ok, segs)
	}
	common, c, tail := segs[0], segs[1], segs[2]
	if common.CommonLine(0) != 0 || c.Start != 1 || c.OursLine(1) != 3 || c.BaseLine(0) != 5 || c.TheirsLine(0) != 7 || tail.CommonLine(0) != 9 {
		t.Fatalf("common %d, conflict start %d ours %d base %d theirs %d, tail %d", common.CommonLine(0), c.Start, c.OursLine(1), c.BaseLine(0), c.TheirsLine(0), tail.CommonLine(0))
	}
}
