package app

import (
	"math"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
)

// trackpad is a window's wheel event: lines (fractional) at a precise
// pointer over target.
func trackpad(s *State, target string, lines float64) flatte.MouseEvent {
	r := s.editorBody
	b := flatte.MouseWheelDown
	if lines < 0 {
		b = flatte.MouseWheelUp
	}
	return flatte.MouseEvent{X: r.X + 5, Y: r.Y + 1, PreciseX: float64(r.X) + 5, PreciseY: float64(r.Y) + 1, HasPrecise: true,
		Button: b, Action: flatte.MousePress, Scroll: lines, Target: target, TargetRect: r}
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestSmoothScrollByFractions(t *testing.T) {
	d, _ := editing(t, "long.txt")
	s := d.State()
	f := s.file
	for range 3 {
		d.Send(trackpad(s, idEditorBody, 0.5))
	}
	if f.scroll != 1 || !near(f.frac, 0.5) {
		t.Fatalf("after 1.5 lines: scroll %d frac %v", f.scroll, f.frac)
	}
	view := s.editorPane(true, flatte.AppearanceDark)
	if code := findText(view); code == nil || !near(code.OffsetY, 0.5) {
		t.Fatalf("view not shifted half a line: %+v", code)
	}
	if code := findText(s.editorPane(false, flatte.AppearanceDark)); code == nil || code.OffsetY != 0 {
		t.Fatal("a terminal frame got a fractional offset")
	}
	d.Send(trackpad(s, idEditorBody, -2))
	if f.scroll != 0 || f.frac != 0 {
		t.Fatalf("past the top: scroll %d frac %v", f.scroll, f.frac)
	}
	d.Send(trackpad(s, idEditorBody, 1e6))
	if want := f.doc.Lines() - s.editorRows; f.scroll != want || f.frac != 0 {
		t.Fatalf("past the end: scroll %d frac %v, want %d 0", f.scroll, f.frac, want)
	}
	// A terminal's notch still scrolls a few whole lines.
	d.Send(flatte.MouseEvent{X: s.editorBody.X + 2, Y: s.editorBody.Y + 1, Button: flatte.MouseWheelUp, Action: flatte.MousePress})
	if want := f.doc.Lines() - s.editorRows - wheelLines; f.scroll != want || f.frac != 0 {
		t.Fatalf("terminal notch: scroll %d frac %v, want %d", f.scroll, f.frac, want)
	}
}

// With the view part way into a line, a press lands on the line drawn
// under the pointer.
func TestSmoothScrollClickHitsTheDrawnLine(t *testing.T) {
	d, _ := editing(t, "long.txt")
	s := d.State()
	d.Send(trackpad(s, idEditorBody, 2.75)) // line 3 is drawn from 0.25 lines above the top
	r := s.editorBody
	press := func(py float64) int {
		d.Send(flatte.MouseEvent{X: r.X + 10, Y: r.Y + int(py), PreciseX: float64(r.X) + 10, PreciseY: float64(r.Y) + py, HasPrecise: true,
			Button: flatte.MouseLeft, Action: flatte.MousePress, Target: idEditorBody, TargetRect: r})
		d.Send(flatte.MouseEvent{Button: flatte.MouseLeft, Action: flatte.MouseRelease})
		return s.file.doc.Cursor().Line
	}
	if got := press(0.1); got != 2 { // the rest of line 3 (index 2)
		t.Fatalf("press at 0.1 → line index %d, want 2", got)
	}
	if got := press(0.3); got != 3 {
		t.Fatalf("press at 0.3 → line index %d, want 3", got)
	}
}

// In a window the bar scrolls to any line as the pointer moves, not in
// steps of a cell.
func TestScrollBarPreciseInAWindow(t *testing.T) {
	d, _ := editing(t, "long.txt")
	s := d.State()
	r := s.rects[idEditorBar]
	at := func(py float64, action flatte.MouseAction) int {
		d.Send(flatte.MouseEvent{X: r.X, Y: r.Y + int(py), PreciseX: float64(r.X), PreciseY: float64(r.Y) + py, HasPrecise: true,
			Button: flatte.MouseLeft, Action: action, Target: idEditorBar, TargetRect: r})
		return s.file.scroll
	}
	first := at(float64(r.H)/2, flatte.MousePress)
	second := at(float64(r.H)/2+0.4, flatte.MouseMotion)
	if second <= first {
		t.Fatalf("moving 0.4 of a cell did not scroll: %d → %d", first, second)
	}
	if at(-3, flatte.MouseMotion) != 0 || at(float64(r.H)+3, flatte.MouseMotion) != s.file.doc.Lines()-s.editorRows {
		t.Fatal("the bar's ends do not reach the file's ends")
	}
}

// findText is the first layout.Text in n's tree.
func findText(n layout.Node) *layout.Text {
	if t, ok := n.(layout.Text); ok {
		return &t
	}
	if p, ok := n.(interface{ GetChildren() []layout.Node }); ok {
		for _, c := range p.GetChildren() {
			if t := findText(c); t != nil {
				return t
			}
		}
	}
	return nil
}
