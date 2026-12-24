package app

import (
	"image"
	"image/jpeg"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime/pprof"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/flatte/window"
)

// realWindowLayout is a real window's LayoutEvent fields that measure
// text: its line, faces and CoreText prose measure, from an offscreen
// frame.
func realWindowLayout(t testing.TB) flatte.LayoutEvent {
	t.Helper()
	var got flatte.LayoutEvent
	n := 0
	app := flatte.App[int]{State: &n,
		Handle: func(_ *int, ev flatte.Event, _ flatte.Effects[int]) {
			if e, ok := ev.(flatte.LayoutEvent); ok && e.MeasureProse != nil {
				got = e
			}
		},
		View: func(*int, flatte.RenderContext) flatte.Frame { return flatte.Frame{Root: layout.Label{Text: "x"}} },
	}
	opts := WindowOptions() // the fonts the app ships
	opts.Width, opts.Height = 40, 10
	if _, err := window.Snapshot(app, opts, 1); err != nil {
		t.Fatal(err)
	}
	if got.MeasureProse == nil {
		t.Fatal("no prose measure")
	}
	return got
}

// scrollTimes is a window's scroll frames, split: Handle of the trackpad
// step (and of the layouts it delivers), View, and the scene's layout.
type scrollTimes struct{ total, handle, view, scene latencies }

// scrollFrames scrolls d's file by trackpad steps of three lines, down
// and back, as a window host renders each step: View, layout, and a
// changed layout delivered and drawn again (at most twice).
func scrollFrames(d interface{ State() *State }, wl flatte.LayoutEvent, n int) scrollTimes {
	s := d.State()
	m := windowMetrics
	m.MeasureProse = wl.MeasureProse
	var out scrollTimes
	var delivered map[string]layout.PointRect
	for i := range n {
		lines := 3.0
		if i%100 >= 50 {
			lines = -3
		}
		t0 := time.Now()
		Handle(s, trackpad(s, idEditorBody, lines), flatte.Effects[State]{})
		h := time.Since(t0)
		var v, sc, lh time.Duration
		delivered, v, sc, lh = windowFrame(s, wl, m, delivered)
		h += lh
		out.total = append(out.total, h+v+sc)
		out.handle, out.view, out.scene = append(out.handle, h), append(out.view, v), append(out.scene, sc)
	}
	return out
}

// windowFrame draws s as a window host does: View, the scene's layout,
// and a layout changed from delivered handed back and drawn again, at
// most twice. It returns the layout delivered last and the time View, the
// scene and Handle of the layouts took.
func windowFrame(s *State, wl flatte.LayoutEvent, m layout.Metrics, delivered map[string]layout.PointRect) (_ map[string]layout.PointRect, view, scene, handle time.Duration) {
	for pass := 0; ; pass++ {
		t1 := time.Now()
		fr := View(s, flatte.RenderContext{Width: s.frameW, Height: s.frameH, Graphical: true})
		t2 := time.Now()
		got := layout.LayoutScene(fr.Root, float64(s.frameW)*m.Column, float64(s.frameH)*m.Line, m)
		view, scene = view+t2.Sub(t1), scene+time.Since(t2)
		if pass == 2 || maps.Equal(got.Rects, delivered) {
			return delivered, view, scene, handle
		}
		delivered = got.Rects
		rects := map[string]layout.Rect{}
		for id, r := range got.Rects {
			rects[id] = r.Cells(m)
		}
		t3 := time.Now()
		Handle(s, flatte.LayoutEvent{Frame: layout.Rect{W: s.frameW, H: s.frameH}, FramePoints: layout.PointRect{W: float64(s.frameW) * m.Column, H: float64(s.frameH) * m.Line}, Rects: rects, PointRects: maps.Clone(got.Rects), Line: wl.Line, Faces: wl.Faces, MeasureProse: wl.MeasureProse}, flatte.Effects[State]{})
		handle += time.Since(t3)
	}
}

// TestScrollFrameMarkdown times a window's scroll frame on a 5,000-line
// Markdown file (PENNE_MD_FILE: another) live and as source, with the
// window's real prose measure. Run when asked (PENNE_CPU_PROFILE writes a
// profile):
// PENNE_LATENCY=1 go test ./internal/app -run ScrollFrameMarkdown -v
func TestScrollFrameMarkdown(t *testing.T) {
	if os.Getenv("PENNE_LATENCY") == "" {
		t.Skip("set PENNE_LATENCY=1 to run the scroll timing")
	}
	wl := realWindowLayout(t)
	src := genMarkdown(5000)
	if f := os.Getenv("PENNE_MD_FILE"); f != "" {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src = string(b)
	}
	if f := os.Getenv("PENNE_CPU_PROFILE"); f != "" {
		out, err := os.Create(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := pprof.StartCPUProfile(out); err != nil {
			t.Fatal(err)
		}
		defer pprof.StopCPUProfile()
	}
	var p50 [2]time.Duration
	for k, live := range []bool{true, false} {
		d := markdownDriver(t, src, true)
		s := d.State()
		if !live {
			s.toggleMarkdown()
		}
		body := s.editorBody
		d.Send(flatte.LayoutEvent{Frame: layout.Rect{W: s.frameW, H: s.frameH}, Line: wl.Line, Faces: wl.Faces, MeasureProse: wl.MeasureProse,
			Rects: map[string]layout.Rect{idEditorBody: body}, PointRects: map[string]layout.PointRect{idEditorBody: {W: float64(body.W) * wl.Faces[layout.FaceCode].Column, H: float64(body.H) * wl.Line}}})
		d.Settle()
		if s.paneView(s.pane).prose() != live {
			t.Fatalf("live %v sets prose %v", live, !live)
		}
		scrollFrames(d, wl, 100) // warm up
		st := scrollFrames(d, wl, 1000)
		p50[k] = st.total.pct(0.5)
		t.Logf("live=%v frame p50 %v p99 %v | handle %v view %v scene %v (p50)", live, p50[k], st.total.pct(0.99),
			st.handle.pct(0.5), st.view.pct(0.5), st.scene.pct(0.5))
	}
	t.Logf("live/source p50: %.2f×", float64(p50[0])/float64(p50[1]))
}

// bigPhoto writes a 12-megapixel JPEG of noise (about 10 MB) and
// returns its path.
func bigPhoto(t testing.TB) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4000, 3000))
	r := rand.New(rand.NewPCG(1, 2))
	for i := range img.Pix {
		img.Pix[i] = byte(r.Uint32())
		if i%4 == 3 {
			img.Pix[i] = 0xff
		}
	}
	path := filepath.Join(t.TempDir(), "photo.jpg")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestPictureDrawCost times what a big picture costs a window's frame,
// drawn for real: a 12-megapixel JPEG as decoded and as PreparePicture
// keeps it, steady in view and coming into view (its first frame converts
// it). Run when asked:
// PENNE_LATENCY=1 go test ./internal/app -run PictureDrawCost -v
func TestPictureDrawCost(t *testing.T) {
	if os.Getenv("PENNE_LATENCY") == "" {
		t.Skip("set PENNE_LATENCY=1 to run the picture timing")
	}
	decoded, err := readImage(bigPhoto(t))
	if err != nil {
		t.Fatal(err)
	}
	prepared := showPicture(decoded, 1)
	var shown image.Image
	app := flatte.App[int]{State: new(int),
		View: func(*int, flatte.RenderContext) flatte.Frame {
			if shown == nil {
				return flatte.Frame{Root: layout.Label{Text: "x"}}
			}
			return flatte.Frame{Root: layout.Image{NodeBase: layout.NodeBase{W: layout.Points(480), H: layout.Points(360)}, Source: shown, Fit: layout.ImageContain}}
		},
	}
	opts := WindowOptions()
	opts.Width, opts.Height = 100, 32
	frame := func(img image.Image) time.Duration {
		shown = img
		t0 := time.Now()
		if _, err := window.Snapshot(app, opts, 2); err != nil {
			t.Fatal(err)
		}
		return time.Since(t0)
	}
	var none latencies
	for range 10 {
		none = append(none, frame(nil))
	}
	for _, c := range []struct {
		name string
		img  image.Image
	}{{"decoded", decoded}, {"prepared", prepared.img}} {
		frame(c.img)
		var steady, entering latencies
		for range 10 {
			steady = append(steady, frame(c.img))
		}
		for range 10 {
			frame(nil) // out of view: the window lets it go
			entering = append(entering, frame(c.img))
		}
		t.Logf("%s %v: in view +%v a frame, coming into view +%v", c.name, c.img.Bounds().Size(), steady.pct(0.5)-none.pct(0.5), entering.pct(0.5)-none.pct(0.5))
	}
}
