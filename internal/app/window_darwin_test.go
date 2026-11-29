package app

import (
	"image"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/window"
)

// TestWindowSnapshotRenders draws the first native frame offscreen in both
// themes: the semantic tree must lay out in points and paint without error,
// and the window must not be blank.
// Kept serial: the snapshot host shares the terminal cell palette.
func TestWindowSnapshotRenders(t *testing.T) {
	for name, th := range map[string]window.Theme{"dark": window.Dark(), "light": window.Light()} {
		t.Run(name, func(t *testing.T) {
			opts := window.Options{Width: 120, Height: 30, Theme: &th}
			a := App(testScannedState(t, copyFixture(t), "cmd/demo/main.go"))
			a.Init = func(*State, flatte.Effects[State]) {}
			img, err := window.Snapshot(a, opts, 1)
			if err != nil {
				t.Fatal(err)
			}
			b := img.Bounds()
			if b.Dx() < 400 || b.Dy() < 200 {
				t.Fatalf("snapshot size %v, want a real window", b)
			}
			if distinctColors(img, 64) < 3 {
				t.Fatal("snapshot is (nearly) blank")
			}
		})
	}
}

func distinctColors(img image.Image, step int) int {
	seen := map[[4]uint32]bool{}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y += step / 4 {
		for x := b.Min.X; x < b.Max.X; x += step / 4 {
			r, g, bl, a := img.At(x, y).RGBA()
			seen[[4]uint32{r >> 8, g >> 8, bl >> 8, a >> 8}] = true
		}
	}
	return len(seen)
}
