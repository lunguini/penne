package app

import (
	"math"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
)

// glideState is a list of view and content heights, in points in a window
// (line > 0, with the cells a window rounds them down to) or in rows.
func glideState(t *testing.T, line, view, content float64) *State {
	s := testState(t, ".")
	s.line = line
	s.rects = map[string]layout.Rect{"v": {H: int(view)}, "c": {H: int(content)}}
	if line > 0 {
		s.rects = map[string]layout.Rect{"v": {H: int(view / line)}, "c": {H: int(content / line)}}
		s.pointRects = map[string]layout.PointRect{"v": {H: view}, "c": {H: content}}
	}
	return s
}

func pad(lines float64) flatte.MouseEvent {
	return flatte.MouseEvent{Button: flatte.MouseWheelDown, HasPrecise: true, Scroll: lines}
}

func TestClampScrollOffset(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		offset, end float64
		want        float64
	}{
		{"NaN", math.NaN(), 5, 0},
		{"before start", -1, 5, 0},
		{"within range", 2.5, 5, 2.5},
		{"past end", 8, 5, 5},
		{"empty range", 3, -1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := clampScrollOffset(tc.offset, tc.end); got != tc.want {
				t.Fatalf("clampScrollOffset(%v, %v) = %v, want %v", tc.offset, tc.end, got, tc.want)
			}
		})
	}
}

func TestListsGlideToTheirEndInAWindow(t *testing.T) {
	t.Parallel()
	s := glideState(t, 20, 300, 1010)
	var g glide
	s.glideBy(&g, pad(1000), "v", "c")
	if g.at != 35.5 {
		t.Fatalf("end %v, want (1010-300)/20 = 35.5 (whole cells would stop at 35)", g.at)
	}
	s.glideBy(&g, pad(-0.25), "v", "c")
	sc := s.scrolled(layout.Scroll{}, g)
	if sc.OffsetY != 35 || sc.OffsetPoints != 5 {
		t.Fatalf("at %v drawn as %d lines + %vpt, want 35 + 5pt", g.at, sc.OffsetY, sc.OffsetPoints)
	}
	s.glideBy(&g, pad(-100), "v", "c")
	if g.at != 0 {
		t.Fatalf("top %v", g.at)
	}
}

func TestListsScrollWholeLinesInATerminal(t *testing.T) {
	t.Parallel()
	s := glideState(t, 0, 10, 30)
	var g glide
	s.glideBy(&g, flatte.MouseEvent{Button: flatte.MouseWheelDown}, "v", "c")
	if g.at != wheelLines {
		t.Fatalf("a notch scrolled %v", g.at)
	}
	for range 20 {
		s.glideBy(&g, flatte.MouseEvent{Button: flatte.MouseWheelDown}, "v", "c")
	}
	if g.at != 20 {
		t.Fatalf("end %v, want 30-10", g.at)
	}
	if sc := s.scrolled(layout.Scroll{}, g); sc.OffsetY != 20 || sc.OffsetPoints != 0 {
		t.Fatalf("drawn as %+v", sc)
	}
}

func TestLineByLineScrollingGlidesWholeLines(t *testing.T) {
	t.Parallel()
	s := glideState(t, 20, 300, 1010)
	s.settings.cfg.Editor.StepScroll = true
	var g glide
	for range 2 {
		s.glideBy(&g, pad(0.4), "v", "c")
	}
	if g.at != 0 {
		t.Fatalf("at %v before a whole line", g.at)
	}
	s.glideBy(&g, pad(0.4), "v", "c")
	if g.at != 1 {
		t.Fatalf("at %v, want 1", g.at)
	}
}

func TestRevealRowInPoints(t *testing.T) {
	t.Parallel()
	// Ten rows of 1.5 lines in a 4-line window: row 5 ends at 9 lines.
	if at := revealRow(0, 5, 10, 4, 15, false); at != 5 {
		t.Fatalf("at %v, want 9-4", at)
	}
	if at := revealRow(0, 5, 10, 4, 15, true); at != 5 {
		t.Fatalf("whole: at %v", at)
	}
	if at := revealRow(8, 2, 10, 4, 15, false); at != 3 {
		t.Fatalf("up: at %v, want row 2's top", at)
	}
}

// glideList scrolls a list for the wheel over its view, content, rows or
// the extra IDs it names, and leaves every other press alone.
func TestGlideListTakesTheWheelOverItsList(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.rects = map[string]layout.Rect{"v": {H: 5}, "c": {H: 50}}
	var g glide
	wheel := func(target string, b flatte.MouseButton) bool {
		return s.glideList(&g, flatte.MouseEvent{Target: target, Button: b, Action: flatte.MousePress}, "v", "c", "row.", "pane")
	}
	for i, target := range []string{"v", "c", "row.3", "pane"} {
		if !wheel(target, flatte.MouseWheelDown) || g.at != float64((i+1)*wheelLines) {
			t.Fatalf("the wheel over %s: at %v, want %d", target, g.at, (i+1)*wheelLines)
		}
	}
	if wheel("elsewhere", flatte.MouseWheelDown) || wheel("v", flatte.MouseLeft) || g.at != 4*wheelLines {
		t.Fatalf("a press elsewhere or not the wheel scrolled: at %v", g.at)
	}
	if !wheel("v", flatte.MouseWheelUp) || g.at != 3*wheelLines {
		t.Fatalf("the wheel up: at %v", g.at)
	}
}
