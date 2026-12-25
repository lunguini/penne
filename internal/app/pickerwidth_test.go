package app

import (
	"fmt"
	"math"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/penne/internal/semdiff"
)

// windowMetrics is a window's cell at a 13pt monospace font: 84 columns
// are about 590pt there.
var windowMetrics = layout.Metrics{Column: 7.03, Line: 17, Step: 8, Border: 1, DefaultPadding: true}

// pickerRect lays the view out offscreen in a window cols columns wide and
// returns the rect of the node id.
func pickerRect(t *testing.T, s *State, id string, cols int) (layout.PointRect, float64) {
	t.Helper()
	m := windowMetrics
	w := float64(cols) * m.Column
	root := View(s, flatte.RenderContext{Width: cols, Height: 40, Graphical: true}).Root
	r, ok := layout.LayoutScene(root, w, 40*m.Line, m).Rects[id]
	if !ok {
		t.Fatalf("%s not laid out at %d columns", id, cols)
	}
	return r, w
}

// checkPickerWidth checks a picker in a window: at most 520pt however
// wide the window, the frame less eight columns in a small one; and its
// 84 columns in a terminal.
func checkPickerWidth(t *testing.T, s *State, id string, centered bool) {
	t.Helper()
	checkPickerWidthOn(t, s, id, centered, "", 520, 520)
}

// checkPickerWidthOn is checkPickerWidth for a picker centered on the
// node over (the title bar's search field), not the frame, when over is
// set: its top level with that node's, where the field was; and as wide as
// at140 and at200 in frames of those columns.
func checkPickerWidthOn(t *testing.T, s *State, id string, centered bool, over string, at140, at200 float64) {
	t.Helper()
	for _, tc := range []struct {
		cols int
		want float64
	}{
		{140, at140},
		{200, at200},
		{81, 73 * windowMetrics.Column}, // below the cap: the frame less eight columns
		{60, 52 * windowMetrics.Column},
	} {
		r, frameW := pickerRect(t, s, id, tc.cols)
		if math.Abs(r.W-tc.want) > 0.01 {
			t.Errorf("%s at %d columns is %.2fpt wide, want %.2f", id, tc.cols, r.W, tc.want)
		}
		if over != "" {
			a, _ := pickerRect(t, s, over, tc.cols)
			mid := min(max(a.X+a.W/2, r.W/2), frameW-r.W/2) // kept inside the frame
			if math.Abs(r.X+r.W/2-mid) > 1 || math.Abs(r.Y-a.Y) > 1 {
				t.Errorf("%s at %d columns is not over %s: %+v, %+v", id, tc.cols, over, r, a)
			}
			continue
		}
		if mid := r.X + r.W/2; centered && math.Abs(mid-frameW/2) > 1 {
			t.Errorf("%s at %d columns is not centered: middle %.1f of %.1f", id, tc.cols, mid, frameW)
		}
	}
	c := layout.Compose(View(s, flatte.RenderContext{Width: 140, Height: 40}).Root, 140, 40)
	if got := c.Rects[id].W; got != quickWidth {
		t.Errorf("%s in a terminal is %d columns, want %d", id, got, quickWidth)
	}
}

func TestQuickOpenWidensWithTheWindow(t *testing.T) {
	t.Parallel()
	d := started(t)
	d.Send(cmdKey('p'))
	if !d.State().quick.open {
		t.Fatal("⌘P did not open the finder")
	}
	checkPickerWidthOn(t, d.State(), idQuickOpen, true, idGoToFile, 84*windowMetrics.Column, 100*windowMetrics.Column)
}

func TestLanguagePickerIsAtMost520PointsWide(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"sample.go": "package main\n"})
	d := launch(t, root)
	openAll(t, d, "sample.go")
	d.Send(key(flatte.KeyF6))
	if !d.State().language.open {
		t.Fatal("the language picker did not open")
	}
	checkPickerWidth(t, d.State(), idLanguagePanel, true)
}

func TestSymbolPickerIsAtMost520PointsWide(t *testing.T) {
	t.Parallel()
	result := semanticFixture()
	result.Symbols = nil
	for i := range overviewMax + 2 {
		result.Symbols = append(result.Symbols, semdiff.Symbol{Kind: "func", Name: fmt.Sprintf("f%d", i), What: semdiff.Modified, A0: 1, A1: 2, B0: 1, B1: 2})
	}
	d, dv := semanticWorkspace(t, result)
	x, y := textAt(t, d, "symbols…")
	d.Send(click(x, y))
	if !dv.symbols.open {
		t.Fatal("the symbol picker did not open")
	}
	// It hangs from the overview's last row, not centered.
	checkPickerWidth(t, d.State(), d.State().id(idDiffSymbolsPanel), false)
}
