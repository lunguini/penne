package app

import (
	"image"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/window"
)

// The drop previews draw over a pane without erasing it: a split's
// translucent half (or the whole pane), an insertion line in a strip, and
// the dragged tab's ghost. Each is confined to where it belongs.
// Kept serial: the snapshot host shares the terminal cell palette.
func TestTabDropSnapshots(t *testing.T) {
	const cols, rows = 140, 44
	none := tabDropSnapshot(t, tabDropSnapshotState(t, "none"), cols, rows)
	ghost := tabDropSnapshot(t, tabDropSnapshotState(t, "ghost"), cols, rows)
	// The ghost is a small lifted tab, and nothing else.
	gbox := changeBox(t, none, ghost)
	if gbox.Empty() || gbox.Dx() > 600 || gbox.Dy() > 100 {
		t.Fatalf("the ghost is %v, want a small lifted tab", gbox)
	}
	if distinctColors(ghost, 64) < 3 {
		t.Fatal("the ghost left a blank frame")
	}
	if n := colorsIn(ghost, gbox, 2); n < 5 {
		t.Fatalf("the ghost is a flat fill: %d colors in %v", n, gbox)
	}
	// It is slightly translucent: the page under it shows a little.
	pal := darkPalette()
	x, y := gbox.Min.X+6, gbox.Min.Y+gbox.Dy()/2
	under, got := rgbaAt(none, x, y), rgbaAt(ghost, x, y)
	if under == [3]int{int(pal.Raised.R), int(pal.Raised.G), int(pal.Raised.B)} {
		t.Fatalf("the page under the ghost is its own color %v", under)
	}
	for i, c := range [3]uint8{pal.Raised.R, pal.Raised.G, pal.Raised.B} {
		if want := (int(c)*ghostAlpha + under[i]*(255-ghostAlpha)) / 255; got[i] < want-1 || got[i] > want+1 {
			t.Fatalf("the ghost at %d,%d is %v over %v, want Raised at alpha %d", x, y, got, under, ghostAlpha)
		}
	}
	// It follows the pointer.
	moved := tabDropSnapshotState(t, "ghost")
	moved.tabDrag.x = 70
	mbox := changeBox(t, none, tabDropSnapshot(t, moved, cols, rows))
	if mbox.Min.X <= gbox.Min.X+200 {
		t.Fatalf("the ghost did not follow the pointer: %v then %v", gbox, mbox)
	}
	// A drop into a pane highlights all of it: that box is the pane.
	into := tabDropSnapshot(t, tabDropSnapshotState(t, "into"), cols, rows)
	pane := changeBox(t, ghost, into)
	if pane.Empty() || pane.Dx() < 100 || pane.Dy() < 100 {
		t.Fatalf("the pane highlight is %v", pane)
	}
	if distinctColors(into, 64) < 3 {
		t.Fatal("the pane highlight left a blank frame")
	}
	for _, kind := range []string{"left", "right", "top", "bottom", "strip"} {
		t.Run(kind, func(t *testing.T) {
			img := tabDropSnapshot(t, tabDropSnapshotState(t, kind), cols, rows)
			// Faint changes are not the preview: a glyph cut at a fractional
			// clip edge rasterizes a little differently (up to ~22/255 seen)
			// when the frame holds other ops, with the same layout.
			box := changeBoxOver(t, ghost, img, 32)
			if box.Empty() {
				t.Fatalf("%s drew nothing", kind)
			}
			if n := changedOutside(ghost, img, pane); n > 50 {
				t.Fatalf("%s changed %d pixels outside the pane %v", kind, n, pane)
			}
			want := pane
			switch kind {
			case "left": // a pixel of slack: the half may end mid-pixel
				want.Max.X = pane.Min.X + pane.Dx()/2 + 1
			case "right":
				want.Min.X = pane.Min.X + pane.Dx()/2 - 1
			case "top":
				want.Max.Y = pane.Min.Y + pane.Dy()/2 + 1
			case "bottom":
				want.Min.Y = pane.Min.Y + pane.Dy()/2 - 1
			case "strip":
				if box.Dx() > 20 || box.Dy() > 100 {
					t.Fatalf("the insertion line is %v, want a thin bar", box)
				}
				// The line is the accent.
				r, g, b, a := img.At(box.Min.X+box.Dx()/2, box.Min.Y+box.Dy()/2).RGBA()
				wr, wg, wb, wa := pal.Accent.RGBA()
				if r != wr || g != wg || b != wb || a != wa {
					t.Fatalf("the line is rgba %d,%d,%d,%d, want the accent %d,%d,%d,%d", r>>8, g>>8, b>>8, a>>8, wr>>8, wg>>8, wb>>8, wa>>8)
				}
			}
			if !box.In(want) {
				t.Fatalf("%s is %v, outside its half %v", kind, box, want)
			}
			if distinctColors(img, 64) < 3 {
				t.Fatalf("%s left a blank frame", kind)
			}
			// The other half is as it was: the overlay lets the pane show.
			if kind != "strip" {
				other := pane
				switch kind {
				case "left": // past the pixel the halves may share
					other.Min.X = pane.Min.X + pane.Dx()/2 + 1
				case "right":
					other.Max.X = pane.Min.X + pane.Dx()/2 - 1
				case "top":
					other.Min.Y = pane.Min.Y + pane.Dy()/2 + 1
				case "bottom":
					other.Max.Y = pane.Min.Y + pane.Dy()/2 - 1
				}
				if n := changedIn(ghost, img, other); n > 50 {
					t.Fatalf("%s changed %d pixels in the other half %v", kind, n, other)
				}
			}
		})
	}
}

// changeBox is the bounding box of the pixels that differ between a and b.
func changeBox(t *testing.T, a, b image.Image) image.Rectangle {
	t.Helper()
	return changeBoxOver(t, a, b, 0)
}

// changeBoxOver is changeBox for pixels whose channels differ by more than
// tol (of 255).
func changeBoxOver(t *testing.T, a, b image.Image, tol int) image.Rectangle {
	t.Helper()
	ab := a.Bounds()
	box := image.Rectangle{}
	for y := ab.Min.Y; y < ab.Max.Y; y++ {
		for x := ab.Min.X; x < ab.Max.X; x++ {
			if !differsBy(a, b, x, y, tol) {
				continue
			}
			if box.Empty() {
				box = image.Rect(x, y, x+1, y+1)
				continue
			}
			if x < box.Min.X {
				box.Min.X = x
			}
			if x >= box.Max.X {
				box.Max.X = x + 1
			}
			if y < box.Min.Y {
				box.Min.Y = y
			}
			if y >= box.Max.Y {
				box.Max.Y = y + 1
			}
		}
	}
	return box
}

// changedIn counts the pixels that differ inside r.
func changedIn(a, b image.Image, r image.Rectangle) int {
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if differs(a, b, x, y) {
				n++
			}
		}
	}
	return n
}

// changedOutside counts the pixels that differ outside r.
func changedOutside(a, b image.Image, r image.Rectangle) int {
	ab := a.Bounds()
	n := 0
	for y := ab.Min.Y; y < ab.Max.Y; y++ {
		for x := ab.Min.X; x < ab.Max.X; x++ {
			if !image.Pt(x, y).In(r) && differs(a, b, x, y) {
				n++
			}
		}
	}
	return n
}

func rgbaAt(img image.Image, x, y int) [3]int {
	r, g, b, _ := img.At(x, y).RGBA()
	return [3]int{int(r >> 8), int(g >> 8), int(b >> 8)}
}

func differs(a, b image.Image, x, y int) bool { return differsBy(a, b, x, y, 0) }

// differsBy reports a channel of the pixel at x, y differing by more than
// tol (of 255).
func differsBy(a, b image.Image, x, y, tol int) bool {
	r1, g1, b1, a1 := a.At(x, y).RGBA()
	r2, g2, b2, a2 := b.At(x, y).RGBA()
	for _, d := range [4]int{int(r1>>8) - int(r2>>8), int(g1>>8) - int(g2>>8), int(b1>>8) - int(b2>>8), int(a1>>8) - int(a2>>8)} {
		if d > tol || -d > tol {
			return true
		}
	}
	return false
}

// colorsIn is how many colors img shows inside r, sampling every step.
func colorsIn(img image.Image, r image.Rectangle, step int) int {
	seen := map[[4]uint32]bool{}
	for y := r.Min.Y; y < r.Max.Y; y += step {
		for x := r.Min.X; x < r.Max.X; x += step {
			r, g, b, a := img.At(x, y).RGBA()
			seen[[4]uint32{r >> 8, g >> 8, b >> 8, a >> 8}] = true
		}
	}
	return len(seen)
}

func tabDropSnapshotState(t *testing.T, kind string) *State {
	t.Helper()
	s := testScannedState(t, copyFixture(t), "README.md")
	s.ShowTabDragForSnapshot(kind)
	return s
}

func tabDropSnapshot(t *testing.T, s *State, cols, rows int) image.Image {
	t.Helper()
	a := App(s)
	a.Init = func(*State, flatte.Effects[State]) {}
	th := window.Dark()
	opts := WindowOptions()
	opts.Width, opts.Height, opts.Theme = cols, rows, &th
	if _, err := window.Snapshot(a, opts, 2); err != nil { // lay out, so the preview has its rects
		t.Fatal(err)
	}
	img, err := window.Snapshot(a, opts, 2)
	if err != nil {
		t.Fatal(err)
	}
	return img
}
