package app

import (
	"maps"
	"math"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
)

// A search that matches most settings lays out the ones in view, not every
// command's shortcut; scrolling brings the rest in, down to the last, with
// what is in view staying where it is, and Tab reaches a control not laid
// out yet.
//
// Kept serial: it lays out by itself, and hosts in other tests install the
// shared cell palette, with its sizes, meanwhile.
func TestSettingsSearchLaysOutWhatIsInView(t *testing.T) {
	d := launchWindow(t, copyFixture(t))
	s := d.State()
	st := &s.settings
	d.Send(cmdKey(','))
	d.Settle()
	// From here on laid out as a window does it, in points.
	m := windowMetrics
	send := func(ev flatte.Event) { Handle(s, ev, flatte.Effects[State]{}) }
	show := func() {
		for range 3 { // until what was laid out is what the page asks for
			scene := layout.LayoutScene(View(s, flatte.RenderContext{Width: 160, Height: 40, Graphical: true}).Root, 160*m.Column, 40*m.Line, m)
			rects := map[string]layout.Rect{}
			for id, r := range scene.Rects {
				rects[id] = r.Cells(m)
			}
			send(flatte.LayoutEvent{Frame: layout.Rect{W: 160, H: 40}, Rects: rects, PointRects: maps.Clone(scene.Rects), Line: m.Line})
		}
	}
	show()
	st.field = keySettingsSearch
	send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'e'})
	show()
	var ids []string
	for _, sec := range st.shownSections(s.settingDefinitions()) {
		for _, def := range sec.defs {
			ids = append(ids, setPrefix+"row:"+def.key)
		}
	}
	laid := func() (n int) {
		for _, id := range ids {
			if _, ok := st.focusPoints[id]; ok {
				n++
			}
		}
		return n
	}
	inView := func(id string) bool {
		r, ok := st.focusPoints[id]
		v := st.focusPoints[idSettingsView]
		const slack = 1.0 // a point: the scroll is in lines
		return ok && r.Y >= v.Y-slack && r.Y+r.H <= v.Y+v.H+slack
	}
	firstRow := func() float64 { return (st.focusPoints[ids[0]].Y - st.focusPoints[idSettingsView].Y) / m.Line }
	first, guess := laid(), st.focusPoints[idSettingsContent].H
	if first == 0 || first > len(ids)/2 {
		t.Fatalf("%d of %d rows laid out at the first letter", first, len(ids))
	}
	heights := func() map[string]float64 {
		out := map[string]float64{}
		for id, r := range st.focusPoints {
			out[id] = r.H
		}
		return out
	}
	for i := range 2000 {
		at, y, all, was := st.scroll.at, firstRow(), laid() == len(ids), heights()
		send(trackpad(s, idSettingsView, 10))
		if st.scroll.at == at {
			break
		}
		at = st.scroll.at - at
		show()
		if moved := y - firstRow(); math.Abs(moved-at) > 0.1 && all == (laid() == len(ids)) { // the page's real end may come sooner than the guess
			for id, h := range heights() {
				if w, ok := was[id]; ok && w != h {
					t.Logf("%s was %v high, is %v", id, w, h)
				}
			}
			t.Fatalf("scroll %d of %v lines moved the first row by %v", i, at, moved)
		}
	}
	if n := laid(); n != len(ids) || !inView(ids[len(ids)-1]) {
		t.Fatalf("%d of %d rows laid out at the page's end, the last in view: %v", n, len(ids), inView(ids[len(ids)-1]))
	}
	if h := st.focusPoints[idSettingsContent].H; guess < h*0.85 || guess > h*1.15 {
		t.Errorf("the page was guessed %v high, and is %v", guess, h)
	}

	st.scroll.at = 0
	show()
	if n := laid(); n != first {
		t.Fatalf("%d rows laid out back at the top, want %d", n, first)
	}
	// The search is the first stop: back from it, past the groups and the
	// file's rows, is the last control.
	for range 4 {
		send(flatte.KeyEvent{Key: flatte.KeyTab, Mod: flatte.ModShift})
		show()
	}
	if !strings.HasPrefix(st.tabTarget, setPrefix) || !inView(st.tabTarget) {
		t.Fatalf("Shift-Tab went to %q, not in view", st.tabTarget)
	}
}

// What is asked of the shown tab for each menu item makes nothing: a page
// has no document, and currentFile makes it an empty one each time.
func TestAskingWhichPageShowsAllocatesNothing(t *testing.T) {
	d, _ := onSettings(t, "editor")
	s := d.State()
	if n := testing.AllocsPerRun(100, func() {
		if !s.settingsShown() || s.shownDiff() != nil || s.shownMerge() != nil {
			t.Fatal("not on the Settings page")
		}
	}); n != 0 {
		t.Fatalf("%v allocations, want none", n)
	}
}
