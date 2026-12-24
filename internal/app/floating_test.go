package app

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/config"
	"github.com/lunguini/penne/internal/restore"
)

// floatWindow drives d's app as a window of cols by rows cells does:
// laid out in points, the pointer in fractions of a cell. What only a
// window sends goes to Handle: the driver lays out in cells.
type floatWindow struct {
	t          *testing.T
	d          *flatest.Driver[State]
	cols, rows int
}

// inFloatWindow is d in a window of cols by rows cells.
func inFloatWindow(t *testing.T, d *flatest.Driver[State], cols, rows int) *floatWindow {
	t.Helper()
	w := &floatWindow{t: t, d: d}
	w.resize(cols, rows)
	return w
}

func (w *floatWindow) resize(cols, rows int) {
	w.cols, w.rows = cols, rows
	w.d.Resize(cols, rows)
	w.scene()
}

func (w *floatWindow) send(ev flatte.Event) {
	s := w.d.State()
	Handle(s, ev, s.shared().each()[0].fx)
}

// scene lays the app out, telling it what it laid out, and is the frame
// after that.
func (w *floatWindow) scene() layout.Scene {
	m, s := windowMetrics, w.d.State()
	m.Sizes = s.design().Size
	size := layout.PointRect{W: float64(w.cols) * m.Column, H: float64(w.rows) * m.Line}
	lay := func() layout.Scene {
		return layout.LayoutScene(View(s, flatte.RenderContext{Width: w.cols, Height: w.rows, Graphical: true}).Root, size.W, size.H, m)
	}
	rects := map[string]layout.Rect{}
	sc := lay()
	for id, r := range sc.Rects {
		rects[id] = r.Cells(m)
	}
	w.send(flatte.LayoutEvent{Frame: layout.Rect{W: w.cols, H: w.rows}, FramePoints: size, Rects: rects, PointRects: sc.Rects,
		Line: m.Line, Faces: map[layout.Face]layout.CellSize{layout.FaceCode: {Column: m.Column, Line: m.Line}}})
	return lay()
}

// mouse sends a button event at (x, y) points.
func (w *floatWindow) mouse(x, y float64, b flatte.MouseButton, action flatte.MouseAction, clicks int) string {
	m := windowMetrics
	id, _ := w.scene().HitTest(x, y)
	w.send(flatte.MouseEvent{X: int(math.Floor(x / m.Column)), Y: int(math.Floor(y / m.Line)), PreciseX: x / m.Column, PreciseY: y / m.Line, HasPrecise: true,
		Button: b, Action: action, Target: id, Clicks: clicks})
	return id
}

// drag presses at (x, y), moves by (dx, dy) in two steps and lets go; it
// returns what the press hit.
func (w *floatWindow) drag(x, y, dx, dy float64) string {
	id := w.mouse(x, y, flatte.MouseLeft, flatte.MousePress, 1)
	w.mouse(x+dx/2, y+dy/2, flatte.MouseLeft, flatte.MouseMotion, 0)
	w.mouse(x+dx, y+dy, flatte.MouseLeft, flatte.MouseMotion, 0)
	w.mouse(x+dx, y+dy, flatte.MouseLeft, flatte.MouseRelease, 0)
	w.d.Settle()
	return id
}

func (w *floatWindow) rect(id string) layout.PointRect {
	w.t.Helper()
	r, ok := w.scene().Rects[id]
	if !ok {
		w.t.Fatalf("no %s in the window", id)
	}
	return r
}

// nearRect reports two rects the same but for rounding to points.
func nearRect(a, b layout.PointRect) bool {
	ok := func(x, y float64) bool { return math.Abs(x-y) < 1.6 }
	return ok(a.X, b.X) && ok(a.Y, b.Y) && ok(a.W, b.W) && ok(a.H, b.H)
}

// findFloat is the Find window open on "handler" in a window.
func findFloat(t *testing.T, cols, rows int) *floatWindow {
	t.Helper()
	d, _, _ := searchWorkspace(t)
	w := inFloatWindow(t, d, cols, rows)
	d.Send(cmdKey('f', flatte.ModShift))
	typeText(d, "handler")
	d.Settle()
	return w
}

// Each edge and corner moves with the pointer, the others staying where
// they are; the header moves the window whole. The pointer's shape comes
// from the edges' boxes.
func TestFindWindowMovesAndResizes(t *testing.T) {
	t.Parallel()
	w := findFloat(t, 200, 60)
	frame := layout.PointRect{W: 200 * windowMetrics.Column, H: 60 * windowMetrics.Line}
	r := w.rect(idFindWin)
	if math.Abs(r.W-frame.W*2/3) > 10 || math.Abs(r.H-frame.H*3/4) > 10 {
		t.Fatalf("opens at %+v in %+v", r, frame)
	}
	const d = 40.0
	for _, tc := range []struct {
		name   string
		x, y   float64 // where on the window, 0 to 1
		dx, dy int     // which edges
	}{
		{"n", 0.5, 0, 0, -1}, {"s", 0.5, 1, 0, 1}, {"w", 0, 0.5, -1, 0}, {"e", 1, 0.5, 1, 0},
		{"nw", 0, 0, -1, -1}, {"ne", 1, 0, 1, -1}, {"sw", 0, 1, -1, 1}, {"se", 1, 1, 1, 1},
	} {
		for _, by := range []float64{-d, d} {
			before := w.rect(idFindWin)
			want := before
			if tc.dx < 0 {
				want.X, want.W = want.X+by, want.W-by
			} else if tc.dx > 0 {
				want.W += by
			}
			if tc.dy < 0 {
				want.Y, want.H = want.Y+by, want.H-by
			} else if tc.dy > 0 {
				want.H += by
			}
			in := func(at, long, part float64) float64 { return at + 2 + (long-4)*part }
			hit := w.drag(in(before.X, before.W, tc.x), in(before.Y, before.H, tc.y), by, by)
			if got := w.rect(idFindWin); !nearRect(got, want) {
				t.Errorf("%s by %v (hit %s): %+v, want %+v", tc.name, by, hit, got, want)
			}
			dx, dy, ok := floatEdge(idFindWin, hit)
			if !ok || dx != tc.dx || dy != tc.dy {
				t.Errorf("%s hit %q", tc.name, hit)
			}
		}
	}
	// A corner reaches down its side too, and just past the window.
	r = w.rect(idFindWin)
	for _, at := range [][2]float64{{r.X + 1, r.Y + 10}, {r.X + 10, r.Y + 1}, {r.X - 2, r.Y + 8}} {
		if hit, _ := w.scene().HitTest(at[0], at[1]); !strings.HasPrefix(hit, idFindWin+floatEdgeTag+"nw") {
			t.Errorf("%v is %q, not the corner", at, hit)
		}
	}
	for _, op := range w.scene().Ops {
		if box, ok := op.(layout.BoxOp); ok && strings.HasPrefix(box.ID, idFindWin+floatEdgeTag) && box.Box.Resize == layout.ResizeNone {
			t.Errorf("%s shows no resize pointer", box.ID)
		}
	}
	head := w.rect(idFindWin + floatHead)
	if hit := w.drag(head.X+head.W/2, head.Y+head.H/2, -30, 25); hit != idFindWin+floatHead {
		t.Fatalf("the header's middle is %q", hit)
	}
	if got := w.rect(idFindWin); !nearRect(got, layout.PointRect{X: r.X - 30, Y: r.Y + 25, W: r.W, H: r.H}) {
		t.Fatalf("moved to %+v from %+v", got, r)
	}
}

// However far a drag goes, the window stays in the frame, under the title
// bar, and as large as it needs; the drag is the window's wherever it ends,
// and nothing under it moves.
func TestFindWindowDragsStayInTheFrame(t *testing.T) {
	t.Parallel()
	w := findFloat(t, 160, 50)
	s := w.d.State()
	sizes, focus := s.sizes, s.focused()
	frame := layout.PointRect{W: 160 * windowMetrics.Column, H: 50 * windowMetrics.Line}
	inside := func(what string) layout.PointRect {
		t.Helper()
		r := w.rect(idFindWin)
		if r.X < -0.1 || r.Y < TitleBarPoints-0.1 || r.X+r.W > frame.W+0.1 || r.Y+r.H > frame.H+0.1 {
			t.Fatalf("%s: %+v leaves %+v", what, r, frame)
		}
		return r
	}
	for _, far := range [][2]float64{{-5000, -5000}, {5000, 5000}} {
		head := w.rect(idFindWin + floatHead)
		w.drag(head.X+head.W/2, head.Y+head.H/2, far[0], far[1])
		inside("moved")
		r := w.rect(idFindWin)
		w.drag(r.X+1, r.Y+1, far[0], far[1])
		inside("from the top left")
		r = w.rect(idFindWin)
		w.drag(r.X+r.W-1, r.Y+r.H-1, -far[0], -far[1])
		inside("from the bottom right")
	}
	r := w.rect(idFindWin)
	w.drag(r.X+r.W-1, r.Y+r.H-1, -5000, -5000)
	r = inside("smallest")
	if r.W < findLeastW-1 || len(cutOff(w)) > 0 {
		t.Fatalf("smallest %+v cuts %v", r, cutOff(w))
	}
	if !s.findWin.open || s.sizes != sizes || s.focused() != focus || s.sizeDrag.hold.held || s.splitDrag.hold.held {
		t.Fatalf("open %v, pane sizes %+v, were %+v", s.findWin.open, s.sizes, sizes)
	}
}

// cutOff is the window's controls that leave it.
func cutOff(w *floatWindow) (out []string) {
	sc, s := w.scene(), w.d.State()
	r := sc.Rects[idFindWin]
	for id, c := range sc.Rects {
		if strings.HasPrefix(id, idFindWin+".") && !strings.HasPrefix(id, s.sid(&s.findWin.search, searchRowPrefix)) &&
			(c.X < r.X-0.1 || c.X+c.W > r.X+r.W+0.1 || c.Y < r.Y-0.1 || c.Y+c.H > r.Y+r.H+0.1) {
			out = append(out, fmt.Sprintf("%s %+v", id, c))
		}
	}
	return out
}

// A double-click on the header goes to the default place, and another back.
func TestFindWindowHeaderDoubleClick(t *testing.T) {
	t.Parallel()
	w := findFloat(t, 200, 60)
	first := w.rect(idFindWin)
	w.drag(first.X+first.W-1, first.Y+first.H-1, -200, -150)
	mine := w.rect(idFindWin)
	for i, want := range []layout.PointRect{first, mine, first} {
		head := w.rect(idFindWin + floatHead)
		x, y := head.X+head.W/2, head.Y+head.H/2
		w.drag(x, y, 0, 0)
		w.mouse(x, y, flatte.MouseLeft, flatte.MousePress, 2)
		w.mouse(x, y, flatte.MouseLeft, flatte.MouseRelease, 2)
		if got := w.rect(idFindWin); !nearRect(got, want) {
			t.Fatalf("double-click %d: %+v, want %+v", i+1, got, want)
		}
	}
}

// Past a width the preview is beside the results, else under them; the line
// between is dragged, stops while both keep their room, and a double-click
// puts it back.
func TestFindWindowDivider(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		cols   int
		beside bool
	}{{200, true}, {110, false}} {
		w := findFloat(t, tc.cols, 60)
		s := w.d.State()
		long := func(r layout.PointRect) float64 {
			if tc.beside {
				return r.W
			}
			return r.H
		}
		list, preview, line := w.rect(idFindWinView), w.rect(idFindWinPreview), w.rect(idFindWinSplit)
		if beside := preview.X > list.X+list.W; beside != tc.beside || !beside && preview.Y < list.Y+list.H {
			t.Fatalf("%d columns: list %+v, preview %+v", tc.cols, list, preview)
		}
		x, y := line.X+line.W/2, line.Y+line.H/2
		if hit := w.drag(x, y, 60, 60); hit != idFindWinSplit {
			t.Fatalf("the divider is %q", hit)
		}
		if got, p := w.rect(idFindWinView), w.rect(idFindWinPreview); math.Abs(long(got)-long(list)-60) > 1.5 || math.Abs(long(p)-long(preview)+60) > 1.5 {
			t.Fatalf("dragged by 60: list %+v was %+v, preview %+v was %+v", got, list, p, preview)
		}
		for _, far := range []float64{-5000, 5000} {
			line = w.rect(idFindWinSplit)
			w.drag(line.X+line.W/2, line.Y+line.H/2, far, far)
			sh := s.findShapeNow()
			if sh.rows < findListRows-0.1 || sh.lines < findPreviewLines-0.1 || len(cutOff(w)) > 0 {
				t.Fatalf("dragged by %v: %+v, cut %v", far, sh, cutOff(w))
			}
		}
		line = w.rect(idFindWinSplit)
		w.mouse(line.X+line.W/2, line.Y+line.H/2, flatte.MouseLeft, flatte.MousePress, 2)
		w.mouse(line.X+line.W/2, line.Y+line.H/2, flatte.MouseLeft, flatte.MouseRelease, 2)
		if got := w.rect(idFindWinView); s.findWin.share != 0 || !nearRect(got, list) {
			t.Fatalf("double-click: %+v, want %+v", got, list)
		}
	}
}

// The place and divider come back after a relaunch, in another folder too,
// fitted to a smaller frame and whole again in a larger one; a bad file is
// the default.
func TestFindWindowPlaceIsKept(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	open := func(cols, rows int) *floatWindow {
		d := launch(t, restoreRoot(t, map[string]string{"a.txt": "a\n"}), stateAt(dir))
		w := inFloatWindow(t, d, cols, rows)
		d.Send(cmdKey('f', flatte.ModShift))
		return w
	}
	w := open(200, 60)
	first := w.rect(idFindWin)
	w.drag(first.X+1, first.Y+1, -90, -60)
	line := w.rect(idFindWinSplit)
	w.drag(line.X+line.W/2, line.Y+line.H/2, 70, 0)
	mine, list := w.rect(idFindWin), w.rect(idFindWinView)

	w = open(200, 60)
	if got := w.rect(idFindWin); !nearRect(got, mine) || !nearRect(w.rect(idFindWinView), list) {
		t.Fatalf("relaunched at %+v, want %+v", got, mine)
	}
	w.resize(100, 30)
	small := w.rect(idFindWin)
	if small.X < 0 || small.Y < TitleBarPoints-0.1 || small.X+small.W > 100*windowMetrics.Column+0.1 || small.Y+small.H > 30*windowMetrics.Line+0.1 {
		t.Fatalf("in a smaller frame %+v", small)
	}
	w.resize(200, 60)
	if got := w.rect(idFindWin); !nearRect(got, mine) {
		t.Fatalf("in the larger frame again %+v, want %+v", got, mine)
	}
	for _, bad := range []string{"{", `{"findwin":{"X":-4,"Y":2,"W":1e300,"H":3,"Share":7}}`} {
		if err := os.WriteFile(filepath.Join(dir, "places.json"), []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := restore.LoadPlace(dir, idFindWin); got != (restore.Place{}) {
			t.Fatalf("%s reads as %+v", bad, got)
		}
		if got := open(200, 60).rect(idFindWin); !nearRect(got, first) {
			t.Fatalf("%s opens at %+v, want %+v", bad, got, first)
		}
	}
}

// Closing by a click outside loses nothing: the query, the results, the
// pick and the scroll are there the next time; Escape during a drag ends
// both.
func TestFindWindowClosesAndComesBack(t *testing.T) {
	t.Parallel()
	w := findFloat(t, 200, 60)
	s := w.d.State()
	w.d.Send(key(flatte.KeyDown))
	w.d.Send(key(flatte.KeyDown))
	rows, sel := len(s.findWin.search.rows), s.findWin.search.sel
	w.mouse(3, 500, flatte.MouseLeft, flatte.MousePress, 1)
	w.mouse(3, 500, flatte.MouseLeft, flatte.MouseRelease, 1)
	if s.findWin.open {
		t.Fatal("a click outside left it open")
	}
	w.d.Send(cmdKey('f', flatte.ModShift))
	w.d.Settle()
	if fw := &s.findWin; !fw.open || fw.search.query.Value != "handler" || len(fw.search.rows) != rows || fw.search.sel != sel || !fw.preview.whole {
		t.Fatalf("came back with %q, %d rows of %d, pick %d of %d", fw.search.query.Value, len(fw.search.rows), rows, fw.search.sel, sel)
	}
	r := w.rect(idFindWin)
	w.mouse(r.X+1, r.Y+r.H/2, flatte.MouseLeft, flatte.MousePress, 1)
	w.mouse(r.X-20, r.Y+r.H/2, flatte.MouseLeft, flatte.MouseMotion, 0)
	w.d.Send(key(flatte.KeyEscape))
	kept := s.findWin.float.kept
	w.mouse(r.X-90, r.Y+r.H/2, flatte.MouseLeft, flatte.MouseMotion, 0)
	w.mouse(r.X-90, r.Y+r.H/2, flatte.MouseLeft, flatte.MouseRelease, 0)
	if s.findWin.open || s.findWin.float.kept != kept || s.findWin.float.drag.hold.held {
		t.Fatalf("after Escape: %+v", s.findWin.float)
	}
}

// longFile is n lines, "needle" on line at (0-based), far along when far.
func longFile(n, at int, far bool) string {
	var b strings.Builder
	for i := range n {
		switch {
		case i == at && far:
			b.WriteString(strings.Repeat("abcd ", 900) + "needle" + strings.Repeat(" wxyz", 900))
		case i == at:
			b.WriteString("var needle = 1")
		default:
			fmt.Fprintf(&b, "// line %d", i+1)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// The preview is the whole file with the hit in the middle; it scrolls to
// both ends, and a hit far along a line shows from its match.
func TestFindPreviewShowsTheFileAroundTheHit(t *testing.T) {
	t.Parallel()
	d := launch(t, restoreRoot(t, map[string]string{"long.go": longFile(4000, 2000, false), "wide.go": longFile(300, 150, true)}))
	d.Resize(160, 50)
	d.Send(cmdKey('f', flatte.ModShift))
	typeText(d, "needle")
	d.Settle()
	s := d.State()
	p, visible := &s.findWin.preview, s.findShapeNow().lines
	if !p.whole || p.lines() < 4000 || math.Abs(p.at(visible)+visible/2-2000) > 1 {
		t.Fatalf("whole %v, %d lines, from %v of %v shown", p.whole, p.lines(), p.at(visible), visible)
	}
	if text := frameText(d.Frame()); !strings.Contains(text, "2001  var needle = 1") || !strings.Contains(text, "1995  // line 1995") {
		t.Fatalf("not around the hit:\n%s", text)
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyPageDown, Mod: flatte.ModShift})
	if got := p.at(visible); got <= 2000-visible/2 {
		t.Fatalf("⇧Page Down left it at %v", got)
	}
	for range 4000 {
		wheel(d, idFindWinPreview, flatte.MouseWheelDown)
		if p.at(visible) == float64(p.lines())-visible {
			break
		}
	}
	if text := frameText(d.Frame()); !strings.Contains(text, "4000  // line 4000") {
		t.Fatalf("not at the end:\n%s", text)
	}
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyDown))
	d.Settle()
	if text := frameText(d.Frame()); !strings.Contains(text, "151  …") || !strings.Contains(text, "abcd needle wxyz") {
		t.Fatalf("a long line does not show from its match:\n%s", text)
	}
}

// wheel turns b once over id, which need not be laid out.
func wheel(d *flatest.Driver[State], id string, b flatte.MouseButton) {
	Handle(d.State(), flatte.MouseEvent{Button: b, Action: flatte.MousePress, Target: id}, flatte.Effects[State]{})
}

// A file changed since the search shows the lines that came with the hit,
// not whatever is there now.
func TestFindPreviewOfAChangedFile(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.go": longFile(100, 50, false)})
	d := launch(t, root)
	d.Resize(160, 50)
	d.Send(cmdKey('f', flatte.ModShift))
	typeText(d, "needle")
	d.Settle()
	s := d.State()
	d.Send(key(flatte.KeyEscape))
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package gone\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.Send(cmdKey('f', flatte.ModShift))
	d.Settle()
	if text := frameText(d.Frame()); s.findWin.preview.whole || !strings.Contains(text, "51  var needle = 1") || strings.Contains(text, "package gone") {
		t.Fatalf("whole %v:\n%s", s.findWin.preview.whole, text)
	}
}

// A frame lays out and draws what is in view, however many results there
// are, however long the file and its lines.
func TestFindWindowFrameDoesNotGrow(t *testing.T) {
	t.Parallel()
	cost := func(hits, lines int) (nodes, text int) {
		body := strings.Repeat("needle\n", hits) + longFile(lines, lines-1, true)
		d := launch(t, restoreRoot(t, map[string]string{"a.txt": body}))
		w := inFloatWindow(t, d, 160, 50)
		d.Send(cmdKey('f', flatte.ModShift))
		typeText(d, "needle")
		d.Settle()
		d.State().findWin.top = hits / 2
		s := d.State()
		s.moveFindPick(hits, flatte.Effects[State]{}) // the long line
		for id := range w.scene().Rects {
			if strings.HasPrefix(id, idFindWin) {
				nodes++
			}
		}
		for _, op := range w.scene().Ops {
			if cells, ok := op.(layout.CellsOp); ok {
				text += len(fmt.Sprint(cells))
			}
		}
		return nodes, text
	}
	n1, t1 := cost(100, 200)
	n2, t2 := cost(1500, 20000)
	if n2 > n1+4 || t2 > t1*3/2 {
		t.Fatalf("a frame has %d nodes and %d bytes for a short file, %d and %d for a long one", n1, t1, n2, t2)
	}
}

// A terminal's window opens as large and does not move or resize; its
// divider still does.
func TestFindWindowInATerminal(t *testing.T) {
	t.Parallel()
	d, _, _ := searchWorkspace(t)
	s := d.State()
	d.Send(cmdKey('f', flatte.ModShift))
	typeText(d, "handler")
	d.Settle()
	r := frameLayout(d).Rects[idFindWin]
	if r.W < 130 || r.H < 36 {
		t.Fatalf("opens at %+v in 200×50", r)
	}
	head := frameLayout(d).Rects[idFindWin+floatHead]
	pull(d, head.X+head.W/2, head.Y, head.X+head.W/2+9, head.Y+3)
	if got := frameLayout(d).Rects[idFindWin]; got != r || !s.findWin.open {
		t.Fatalf("a terminal's window moved to %+v", got)
	}
	line, list := frameLayout(d).Rects[idFindWinSplit], frameLayout(d).Rects[idFindWinView]
	pull(d, line.X, line.Y+3, line.X+9, line.Y+3)
	if got := frameLayout(d).Rects[idFindWinView]; got.W != list.W+9 {
		t.Fatalf("the divider left the results %d columns, were %d", got.W, list.W)
	}
	for _, size := range [][2]int{{200, 60}, {120, 40}, {80, 24}, {60, 18}} {
		d.Resize(size[0], size[1])
		r := frameLayout(d).Rects[idFindWin]
		if r.X < 0 || r.Y < 0 || r.X+r.W > size[0] || r.Y+r.H > size[1] || s.findWinRows() < 1 {
			t.Fatalf("%v: %+v", size, r)
		}
	}
}

// At every density and a large text size the window fits the smallest
// frame, dragged as small as it goes, with nothing past its edges.
func TestFindWindowFitsTheSmallestFrame(t *testing.T) {
	t.Parallel()
	opts := WindowOptions()
	for _, density := range []string{config.DensityCompact, "", config.DensityComfortable} {
		for _, pt := range []float64{0, 18} {
			w := findFloat(t, 200, 60)
			s := w.d.State()
			s.settings.cfg.Appearance.Density, s.settings.cfg.Appearance.FontSize = density, pt
			r := w.rect(idFindWin)
			w.drag(r.X+r.W-2, r.Y+r.H-2, -5000, -5000)
			for _, size := range [][2]int{{200, 60}, {opts.MinWidth, opts.MinHeight}} {
				w.resize(size[0], size[1])
				r = w.rect(idFindWin)
				if cut := cutOff(w); len(cut) > 0 || s.findWinRows() < 1 || w.rect(idFindWinPreview).H < windowMetrics.Line ||
					r.Y+r.H > float64(size[1])*windowMetrics.Line+0.1 || r.X+r.W > float64(size[0])*windowMetrics.Column+0.1 {
					t.Errorf("density %q, %vpt, %v: %+v cuts %v", density, pt, size, r, cut)
				}
			}
		}
	}
}
