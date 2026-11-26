//go:build !windows

package app

import (
	"fmt"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
)

func clickXY(d *flatest.Driver[State], x, y int) {
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	d.Settle()
}

// Clicking a tab's close action again and again, without moving, closes the
// tabs after it one by one, whatever their names' lengths; leaving the strip
// lets the widths go.
func TestClosingTabsWithoutMoving(t *testing.T) {
	for _, crowded := range []bool{false, true} {
		withState(t)
		files := map[string]string{}
		var names []string
		n := 6
		if crowded {
			n = 14
		}
		for i := range n {
			name := fmt.Sprintf("f%d.txt", i)
			if i%2 == 1 {
				name = fmt.Sprintf("longer_name_%02d.txt", i)
			}
			files[name], names = "x\n", append(names, name)
		}
		d := launch(t, restoreRoot(t, files))
		d.Resize(200, 40)
		openAll(t, d, names...)
		s := d.State()
		if s.tabsCrowded() != crowded {
			t.Fatalf("crowded %v", s.tabsCrowded())
		}
		clickTab := s.tabRects[n-5]
		x, y := clickTab.X+clickTab.W-3, clickTab.Y // the close action, a step in from the edge
		for k := range 4 {                          // the one there, then the next ones
			clickXY(d, x, y)
			if len(s.tabs) != n-1-k {
				t.Fatalf("crowded %v: click %d at %d left %d tabs", crowded, k, x, len(s.tabs))
			}
			if want := names[n-4+k]; s.tabIndex(want) != n-5 {
				t.Fatalf("crowded %v: click %d closed another tab: %s", crowded, k, tabPaths(s))
			}
		}
		// Now the last tab is under the pointer: closing it brings the one
		// before it there.
		clickXY(d, x, y)
		if len(s.tabs) != n-5 {
			t.Fatalf("crowded %v: the last one stayed: %s", crowded, tabPaths(s))
		}
		if crowded {
			if clickXY(d, x, y); len(s.tabs) != n-6 {
				t.Errorf("past the end: %s", tabPaths(s))
			}
		}
		if s.tabScroll.hold == nil {
			t.Fatal("not held")
		}
		d.Send(flatte.LeaveEvent{ID: "elsewhere"})
		if s.tabScroll.hold == nil {
			t.Fatal("another box's leaving let go")
		}
		d.Send(flatte.LeaveEvent{ID: idTabs})
		if s.tabScroll.hold != nil {
			t.Fatal("still held")
		}
	}
}

// Keys, presses elsewhere and new tabs let go; a close by key never holds.
func TestHeldTabsLetGo(t *testing.T) {
	withState(t)
	d := launch(t, restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n", "c.txt": "c\n", "d.txt": "d\n"}))
	d.Resize(160, 40)
	s := d.State()
	for name, let := range map[string]func(){
		"key":    func() { d.Send(key(flatte.KeyDown)) },
		"resize": func() { d.Resize(150, 40); d.Resize(160, 40) },
		"press":  func() { clickXY(d, s.editorBody.X+5, s.editorBody.Y+1) },
	} {
		openAll(t, d, "a.txt", "b.txt", "c.txt")
		r := s.tabRects[0]
		clickXY(d, r.X+r.W-2, r.Y)
		if s.tabScroll.hold == nil {
			t.Fatalf("%s: not held", name)
		}
		let()
		if s.tabScroll.hold != nil {
			t.Errorf("%s: still held", name)
		}
	}
	d.Send(cmdKey('w'))
	if s.tabScroll.hold != nil {
		t.Error("⌘W holds the strip")
	}
}

// Terminal tabs hold the same way, each pane's strip on its own.
func TestClosingTerminalTabsWithoutMoving(t *testing.T) {
	d, s := termDriver(t)
	d.Resize(300, 50)
	for range 4 {
		d.Send(cmdKey('t'))
	}
	for i, tm := range s.terms.list {
		tm.hist.File = "" // nothing to ask about
		tm.histName = ""
		tm.screen.Feed([]byte(fmt.Sprintf("\x1b]0;%0*d\x07", 3+4*i, i)))
	}
	d.Send(flatte.LeaveEvent{})
	d.Settle()
	want := s.terms.list[3]
	r := s.rects[termTabPrefix+"1"]
	x, y := r.X+r.W-2, r.Y
	clickXY(d, x, y)
	clickXY(d, x, y)
	if len(s.terms.list) != 3 || s.terms.list[1] != want {
		t.Fatalf("%d terminals left", len(s.terms.list))
	}
	if s.terms.at(0).scroll.hold == nil {
		t.Fatal("not held")
	}
	d.Send(flatte.LeaveEvent{ID: idTermTabs})
	if s.terms.at(0).scroll.hold != nil {
		t.Fatal("still held")
	}
}
