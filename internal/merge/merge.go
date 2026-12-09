// Package merge reads a file git left with conflict markers into the
// parts both sides agree on and the conflicts between them, and writes it
// back with each conflict resolved as chosen.
package merge

import "strings"

// Segment is a run of lines both sides agree on (Conflict false: Common),
// or a conflict: what ours, the base (with diff3 markers) and theirs have
// there.
type Segment struct {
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
	flush := func() {
		if len(common) > 0 {
			segs = append(segs, Segment{Common: common})
			common = nil
		}
	}
	for i := 0; i < len(lines); i++ {
		label, open := marker(lines[i], markOurs)
		if !open {
			common = append(common, lines[i])
			continue
		}
		c, end, closed := conflictAt(lines, i, label)
		if !closed {
			common = append(common, lines[i:]...)
			flush()
			return segs, false
		}
		flush()
		segs = append(segs, c)
		i = end
	}
	flush()
	return segs, true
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

// Conflicts is how many of segs are conflicts.
func Conflicts(segs []Segment) int {
	n := 0
	for _, s := range segs {
		if s.Conflict {
			n++
		}
	}
	return n
}

// Markers is a conflict as git wrote it: its markers and sides.
func (s Segment) Markers() []string {
	if !s.Conflict {
		return s.Common
	}
	label := func(mark, l string) string {
		if l == "" {
			return mark
		}
		return mark + " " + l
	}
	out := append([]string{label(markOurs, s.OursLabel)}, s.Ours...)
	if s.HasBase {
		out = append(append(out, label(markBase, s.BaseLabel)), s.Base...)
	}
	out = append(append(out, markSplit), s.Theirs...)
	return append(out, label(markTheirs, s.TheirsLabel))
}
