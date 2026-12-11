package app

import (
	"maps"
	"os"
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
		var v, sc time.Duration
		for pass := 0; ; pass++ {
			t1 := time.Now()
			fr := View(s, flatte.RenderContext{Width: s.frameW, Height: s.frameH, Graphical: true})
			t2 := time.Now()
			got := layout.LayoutScene(fr.Root, float64(s.frameW)*m.Column, float64(s.frameH)*m.Line, m)
			v, sc = v+t2.Sub(t1), sc+time.Since(t2)
			if pass == 2 || maps.Equal(got.Rects, delivered) {
				break
			}
			delivered = got.Rects
			rects := map[string]layout.Rect{}
			for id, r := range got.Rects {
				rects[id] = r.Cells(m)
			}
			t3 := time.Now()
			Handle(s, flatte.LayoutEvent{Frame: layout.Rect{W: s.frameW, H: s.frameH}, Rects: rects, PointRects: maps.Clone(got.Rects), Line: wl.Line, Faces: wl.Faces, MeasureProse: wl.MeasureProse}, flatte.Effects[State]{})
			h += time.Since(t3)
		}
		out.total = append(out.total, h+v+sc)
		out.handle, out.view, out.scene = append(out.handle, h), append(out.view, v), append(out.scene, sc)
	}
	return out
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
