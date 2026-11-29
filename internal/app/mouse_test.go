package app

import (
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
)

func sendMouse(s *State, m flatte.MouseEvent) {
	Handle(s, m, flatte.Effects[State]{})
}

func TestOverlayConsumesClickBeforeUnderlyingTab(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	s.focus.Select(int(PaneTree))
	selectPath(t, d, "README.md")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	shown := s.currentFile().path
	r := s.rects[tabPrefix+"0"]
	d.Send(cmdChord('p'))
	d.Settle()
	if !s.quick.open {
		t.Fatal("quick open did not open")
	}
	sendMouse(s, flatte.MouseEvent{Target: tabPrefix + "0", TargetRect: r, X: r.X, Y: r.Y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Settle()
	if s.currentFile().path != shown {
		t.Fatalf("overlay click-through switched to %q", s.currentFile().path)
	}
	if s.quick.open {
		t.Fatal("clicking outside did not close quick open")
	}
}

func TestTabDragReleaseOutsideClearsHold(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	s.focus.Select(int(PaneTree))
	for _, path := range []string{"README.md", ".gitignore"} {
		s.focus.Select(int(PaneTree))
		selectPath(t, d, path)
		d.Send(key(flatte.KeyEnter))
		d.Settle()
	}
	want := tabPaths(s)
	r := s.rects[tabPrefix+"0"]
	sendMouse(s, flatte.MouseEvent{Target: tabPrefix + "0", TargetRect: r, X: r.X + 1, Y: r.Y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	sendMouse(s, flatte.MouseEvent{X: -5, Y: -5, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	sendMouse(s, flatte.MouseEvent{X: -5, Y: -5, Action: flatte.MouseRelease})
	d.Settle()
	if got := tabPaths(s); got != want {
		t.Fatalf("release outside changed tabs: %q, want %q", got, want)
	}
	if s.tabDrag.hold.held || s.drop.zone != dropNone {
		t.Fatalf("drag remained active: hold=%+v drop=%+v", s.tabDrag.hold, s.drop)
	}
}

func TestMiddleClickClosesTab(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	s.focus.Select(int(PaneTree))
	selectPath(t, d, "README.md")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	r := s.rects[tabPrefix+"0"]
	sendMouse(s, flatte.MouseEvent{Target: tabPrefix + "0", TargetRect: r, X: r.X, Y: r.Y, Button: flatte.MouseMiddle, Action: flatte.MousePress})
	d.Settle()
	if got := tabPaths(s); got != "README.md" || s.currentFile().path != "README.md" {
		t.Fatalf("middle click left %q showing %q", got, s.currentFile().path)
	}
	if s.tabDrag.hold.held {
		t.Fatal("middle click started a tab drag")
	}
}

func TestRailDragUsesTheActiveHoldRoute(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	s.rects[idRailLeft] = layout.Rect{X: 0, Y: 2, W: 3, H: 30}
	s.rects[idRailRight] = layout.Rect{X: 157, Y: 2, W: 3, H: 30}
	sendMouse(s, flatte.MouseEvent{Target: toolPrefix + "agents", X: 158, Y: 3, Button: flatte.MouseLeft, Action: flatte.MousePress})
	sendMouse(s, flatte.MouseEvent{X: 1, Y: 10, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	if !s.railDrag.over {
		t.Fatal("motion did not reach the held rail button")
	}
	sendMouse(s, flatte.MouseEvent{X: 1, Y: 10, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	if tool, _ := s.toolFor("agents"); s.sideOf(tool) != sideLeft || s.hideSessions {
		t.Fatalf("release did not move the pane: side=%v hidden=%v", s.sideOf(tool), s.hideSessions)
	}
	sendMouse(s, flatte.MouseEvent{Target: toolPrefix + "agents", X: 1, Y: 3, Button: flatte.MouseLeft, Action: flatte.MousePress})
	sendMouse(s, flatte.MouseEvent{X: 158, Y: 10, Button: flatte.MouseLeft, Action: flatte.MouseMotion})
	sendMouse(s, flatte.MouseEvent{X: 158, Y: 10, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	if tool, _ := s.toolFor("agents"); s.sideOf(tool) != sideRight || s.hideSessions {
		t.Fatalf("drag back did not restore the pane: side=%v hidden=%v", s.sideOf(tool), s.hideSessions)
	}
	sendMouse(s, flatte.MouseEvent{Target: toolPrefix + "agents", X: 158, Y: 3, Button: flatte.MouseLeft, Action: flatte.MousePress})
	sendMouse(s, flatte.MouseEvent{X: 158, Y: 3, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	if !s.hideSessions {
		t.Fatal("a click without a drag did not toggle the pane")
	}
	if s.railDrag.hold.held || s.railDrag.id != "" {
		t.Fatal("rail hold remained after release")
	}
}
