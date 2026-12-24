package app

import (
	"math"
	"slices"

	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/theme"
)

// What fits: bars whose controls move to a line of their own, lists that
// show fewer rows and panes that scroll whole, before anything is cut. The
// sizes come from the frame and the design, never from a frame drawn before.

// design is the theme the frame is drawn in, its sizes fitted to its text as
// the window fits them.
func (s *State) design() theme.Theme {
	th := theme.Default()
	if own := s.settings.themeFor(s.settings.shownAppearance()); own != nil {
		th = *own
	}
	th.Size = th.Size.Fit(math.Ceil(th.Type.Body.Line))
	return th
}

// barLines is a pane's bar of text (it grows, and is cut when it must be)
// and controls after it, h tall: where the controls leave the text no room
// they go under it, on two lines when one is too short. A terminal, short of
// lines, keeps the one.
func barLines(g bool, base layout.NodeBase, text, least layout.Node, controls ...layout.Node) layout.Node {
	line := func(kids ...layout.Node) layout.Node {
		return layout.Row{NodeBase: base, Align: layout.AlignCenter, Children: kids}
	}
	id := base.ID
	one := line(append([]layout.Node{text}, controls...)...)
	if !g || len(controls) == 0 {
		return one
	}
	base.ID = ""
	lines := func(rows ...layout.Node) layout.Node {
		return layout.Col{NodeBase: layout.NodeBase{ID: id, W: layout.Grow(1)}, Children: rows}
	}
	two := lines(line(text), line(controls...))
	if half := (len(controls) + 1) / 2; len(controls) > 1 {
		first := slices.Clone(controls[:half])
		if more, ok := first[0].(layout.Label); ok { // text among them gives way too
			more.W, more.Truncate = layout.Grow(1), true
			first[0] = more
		}
		two = layout.Fit{Preferred: two, Measure: line(controls...), Fallback: lines(line(text), line(first...), line(controls[half:]...))}
	}
	return layout.Fit{Preferred: one, Measure: line(append([]layout.Node{least}, controls...)...), Fallback: two}
}

// leastText is the part of a bar's text it is not worth showing without.
func leastText(text string, style layout.TextStyle) layout.Node {
	if r := []rune(text); len(r) > 24 {
		text = string(r[:24])
	}
	return layout.Label{Text: text, Style: style}
}

// popoverRows is how many rows a popover's list shows: most of them, or as
// many as a low frame has room for beside the popover's other lines (around:
// its field, its footer, its actions).
func (s *State) popoverRows(most, around int) int {
	if s.frameH <= 0 {
		return most
	}
	if s.line <= 0 {
		return max(1, min(most, s.frameH-4-around))
	}
	size := s.design().Size
	room := float64(s.frameH)*s.line - TitleBarPoints - float64(around)*size.Control - 2*size.MenuInset
	return max(1, min(most, int(room/size.MenuRow)))
}

// paneRoom is how tall tool id's pane is, in the frame's units: points in a
// window, lines in a terminal.
func (s *State) paneRoom(id string) float64 {
	rows, g := max(s.frameH-4, 1), s.groupOf(id) // less the header and status bars
	switch ids := s.shownIn(s.frameW, g); {
	case g.bottom():
		rows = s.termRows(s.frameH)
	case len(ids) > 1 && ids[len(ids)-1] == id:
		rows = s.stackRows(g.left(), s.frameH)
	case len(ids) > 1:
		rows = (rows - s.stackRows(g.left(), s.frameH)) / (len(ids) - 1)
	}
	if s.line > 0 {
		return float64(rows) * s.line
	}
	return float64(rows)
}
