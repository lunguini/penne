// Package merge reads a file git left with conflict markers into the
// parts both sides agree on and the conflicts between them, and writes it
// back with each conflict resolved as chosen.
package merge

import "strings"

// Segment is a run of lines both sides agree on (Conflict false: Common),
// or a conflict: what ours, the base (with diff3 markers) and theirs have
// there.
type Segment struct {
	// Start is the line of the segment's first line in the lines read: its
	// first common line, or a conflict's "<<<<<<<" (what the Line methods
	// count from, for the file's highlighting).
	Start    int
	Conflict bool
	Common   []string

	Ours, Base, Theirs []string
	HasBase            bool
	// The labels git wrote after the markers: ours (a branch, HEAD),
	// the base's and theirs (a branch, a commit).
	OursLabel, BaseLabel, TheirsLabel string
}

// The markers, as git writes them at a line's start.
const (
	markOurs   = "<<<<<<<"
	markBase   = "|||||||"
	markSplit  = "======="
	markTheirs = ">>>>>>>"
)

// marker reports line being mark (alone, or followed by a space and a
// label), and the label.
func marker(line, mark string) (string, bool) {
	rest, ok := strings.CutPrefix(line, mark)
	if !ok {
		return "", false
	}
	if rest == "" {
		return "", true
	}
	if rest[0] != ' ' {
		return "", false
	}
	return strings.TrimSpace(rest), true
}

// Parse splits lines at git's conflict markers. ok is false when the
// markers do not nest as git writes them (a half-edited conflict): the
// segments then hold what was read up to there, the rest as common.
func Parse(lines []string) (segs []Segment, ok bool) {
	var common []string
	start := 0 // the common run's first line
	flush := func() {
		if len(common) > 0 {
			segs = append(segs, Segment{Start: start, Common: common})
			common = nil
		}
	}
	for i := 0; i < len(lines); i++ {
		label, open := marker(lines[i], markOurs)
		if !open {
			if len(common) == 0 {
				start = i
			}
			common = append(common, lines[i])
			continue
		}
		c, end, closed := conflictAt(lines, i, label)
		if !closed {
			if len(common) == 0 {
				start = i
			}
			common = append(common, lines[i:]...)
			flush()
			return segs, false
		}
		flush()
		c.Start = i
		segs = append(segs, c)
		i = end
	}
	flush()
	return segs, true
}

// CommonLine, OursLine, BaseLine and TheirsLine are the lines of the lines
// read that a segment's k-th of each is.
func (s Segment) CommonLine(k int) int { return s.Start + k }
func (s Segment) OursLine(k int) int   { return s.Start + 1 + k }

func (s Segment) BaseLine(k int) int { return s.Start + 1 + len(s.Ours) + 1 + k }

func (s Segment) TheirsLine(k int) int {
	n := s.Start + 1 + len(s.Ours) + 1 + k
	if s.HasBase {
		n += 1 + len(s.Base)
	}
	return n
}

// conflictAt reads the conflict whose "<<<<<<<" is line at, to the line
// of its ">>>>>>>" (end).
func conflictAt(lines []string, at int, label string) (Segment, int, bool) {
	c := Segment{Conflict: true, OursLabel: label, Ours: []string{}, Theirs: []string{}}
	part := &c.Ours
	split := false
	for i := at + 1; i < len(lines); i++ {
		line := lines[i]
		if l, ok := marker(line, markBase); ok && !split && !c.HasBase {
			c.HasBase, c.BaseLabel, c.Base = true, l, []string{}
			part = &c.Base
			continue
		}
		if _, ok := marker(line, markSplit); ok && !split {
			split, part = true, &c.Theirs
			continue
		}
		if l, ok := marker(line, markTheirs); ok && split {
			c.TheirsLabel = l
			return c, i, true
		}
		if _, ok := marker(line, markOurs); ok {
			return Segment{}, 0, false // a conflict inside another
		}
		*part = append(*part, line)
	}
	return Segment{}, 0, false
}

// written is a stretch of a conflict as git wrote it: a marker, then a
// side's lines with where each is in the file.
type written struct {
	marker string
	lines  []string
	line   func(int) int
}

// asWritten is the conflict's stretches in git's order.
func (s Segment) asWritten() []written {
	label := func(mark, l string) string {
		if l == "" {
			return mark
		}
		return mark + " " + l
	}
	out := []written{{label(markOurs, s.OursLabel), s.Ours, s.OursLine}}
	if s.HasBase {
		out = append(out, written{label(markBase, s.BaseLabel), s.Base, s.BaseLine})
	}
	return append(out, written{markSplit, s.Theirs, s.TheirsLine}, written{marker: label(markTheirs, s.TheirsLabel)})
}

// Markers is a conflict as git wrote it: its markers and sides.
func (s Segment) Markers() []string {
	if !s.Conflict {
		return s.Common
	}
	var out []string
	for _, w := range s.asWritten() {
		out = append(append(out, w.marker), w.lines...)
	}
	return out
}

// MarkersLine is the file's line that line k of a conflict's Markers is, -1
// for a marker or past the end.
func (s Segment) MarkersLine(k int) int {
	for _, w := range s.asWritten() {
		if k--; k < 0 { // its marker
			return -1
		}
		if k < len(w.lines) {
			return w.line(k)
		}
		k -= len(w.lines)
	}
	return -1
}
