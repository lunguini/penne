package app

import (
	"image"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/window"
)

// A window paints the Go to file field's words inside it, not an empty
// pill: its inside has the text's colors as well as the fill.
// Kept serial: the snapshot host shares the terminal cell palette.
func TestGoToFileFieldPaintsItsText(t *testing.T) {
	for _, c := range []struct {
		w, h  int
		scale float64
	}{{120, 30, 1}, {150, 36, 1}, {150, 36, 2}} {
		fieldPaintsText(t, c.w, c.h, c.scale)
	}
}

func fieldPaintsText(t *testing.T, cols, rows int, scale float64) {
	s := testScannedState(t, copyFixture(t), "README.md")
	m := windowMetrics
	field, ok := layout.LayoutScene(View(s, flatte.RenderContext{Width: cols, Height: rows, Graphical: true}).Root, float64(cols)*m.Column, float64(rows)*m.Line, m).Rects[idGoToFile]
	if !ok {
		t.Fatal("no Go to file field")
	}
	a := App(s)
	a.Init = func(*State, flatte.Effects[State]) {}
	th := window.Dark()
	opts := WindowOptions()
	opts.Width, opts.Height, opts.Theme = cols, rows, &th
	img, err := window.Snapshot(a, opts, scale)
	if err != nil {
		t.Fatal(err)
	}
	// The middle band of the field, clear of its rounded ends and edges.
	f := layout.PointRect{X: field.X * scale, Y: field.Y * scale, W: field.W * scale, H: field.H * scale}
	r := image.Rect(int(f.X+f.H), int(f.Y+f.H*0.3), int(f.X+f.W-f.H), int(f.Y+f.H*0.7))
	colors := map[[3]uint32]bool{}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			c, g, b, _ := img.At(x, y).RGBA()
			colors[[3]uint32{c >> 10, g >> 10, b >> 10}] = true
		}
	}
	if len(colors) < 60 { // the fill and an outline alone paint far fewer
		t.Fatalf("the field paints %d colors in %v at %dx%d@%v: no text", len(colors), r, cols, rows, scale)
	}
}
