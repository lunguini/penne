package editor

import "github.com/lunguini/penne/internal/buffer"

// Mark is a range of a view's text that moves with every edit, as the
// view's selections do (a snippet's tab stop). An insertion at its start
// lands before it, unless Grow is set: then the mark takes text typed at
// either edge, as the stop being filled in does.
type Mark struct {
	From, To buffer.Pos
	Grow     bool
}

// SetMarks replaces the view's marks with marks (a copy; nil: none).
func (v *View) SetMarks(marks []Mark) {
	if v == nil || v.selections == nil {
		return
	}
	v.marks = append(v.marks[:0], marks...)
}

// Marks is the view's marks as the edits since SetMarks moved them.
func (v *View) Marks() []Mark {
	if v == nil || v.selections == nil {
		return nil
	}
	return append([]Mark(nil), v.marks...)
}

// transformMark moves m through edits (undone when reverse).
func transformMark(m Mark, edits []editTransform, reverse bool) Mark {
	for _, e := range edits {
		if reverse {
			e = editTransform{from: e.from, to: e.end, end: e.to}
		}
		if !m.Grow || m.From != e.from {
			m.From = transform(m.From, e)
		}
		m.To = transform(m.To, e)
		if m.To.Less(m.From) {
			m.To = m.From
		}
	}
	return m
}

// SelectMarks selects the marks at indices (each from its From to its
// To, the first primary) and makes exactly those grow: typing replaces
// them all and they take what is typed. Indices out of range are skipped;
// none leaves the selections and marks as they are.
func (v *View) SelectMarks(indices []int) {
	if v == nil || v.selections == nil {
		return
	}
	var sels []Sel
	grow := make([]bool, len(v.marks))
	for _, i := range indices {
		if i >= 0 && i < len(v.marks) {
			grow[i] = true
			m := v.marks[i]
			sels = append(sels, Sel{Anchor: v.text.Clamp(m.From), Cursor: v.text.Clamp(m.To), goal: -1})
		}
	}
	if len(sels) == 0 {
		return
	}
	for i := range v.marks {
		v.marks[i].Grow = grow[i]
	}
	v.sels, v.primary, v.group = sels, 0, groupNone
	v.normalize()
}
