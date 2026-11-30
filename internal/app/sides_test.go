package app

import (
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
)

// The agents pane moves under the files from its menu, its button with
// it, and back.
func TestAgentsMoveUnderTheFiles(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	menu := ContextMenu(s, idSessionsPane)
	item := menu[len(menu)-1]
	if item.Label != "Move to Left Side" {
		t.Fatalf("agents menu ends with %q", item.Label)
	}
	d.Send(flatte.MenuEvent{ID: item.ID})
	d.Settle()
	if got := s.sidePanes(true, 160); len(got) != 2 || got[1] != "agents" {
		t.Fatalf("left side: %v", got)
	}
	ids := func(left bool) []string {
		var out []string
		for _, n := range s.toolBar(left).(layout.Col).Children {
			if r, ok := n.(layout.Row); ok {
				out = append(out, r.ID)
			}
		}
		return out
	}
	if l, r := ids(true), ids(false); len(l) < 2 || l[1] != toolPrefix+"agents" || len(r) != 1 || r[0] != toolPrefix+"outline" {
		t.Fatalf("bars: left %v right %v", l, r)
	}
	if s.sideIcon("agents") != layout.IconSidebarLeft {
		t.Error("the title bar's agents toggle still points right")
	}
	// Stacked, the lower pane has a border to drag above it.
	_, rects := layout.SolveAndCompose(View(s, flatte.RenderContext{Width: 160, Height: 40, Graphical: true}).Root, 160, 40)
	tree, agents := rects[idTreePane], rects[idSessionsPane]
	if agents.X != tree.X || agents.Y <= tree.Y+tree.H-1 || rects[idSplitStackL].W == 0 {
		t.Fatalf("not stacked: files %+v agents %+v border %+v", tree, agents, rects[idSplitStackL])
	}
	menu = ContextMenu(s, toolPrefix+"agents")
	if len(menu) != 1 || menu[0].Label != "Move to Right Side" {
		t.Fatalf("button menu: %+v", menu)
	}
	d.Send(flatte.MenuEvent{ID: menu[0].ID})
	d.Settle()
	if s.sidePanes(true, 160)[len(s.sidePanes(true, 160))-1] == "agents" || !s.rightShown(160) {
		t.Fatal("agents did not move back")
	}
}

// Dragging a side bar button onto the other bar moves its pane there; a
// press and release in place still shows or hides it.
func TestARailButtonDragsToTheOtherSide(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	s.rects[idRailLeft] = layout.Rect{X: 0, Y: 2, W: 3, H: 30}
	s.rects[idRailRight] = layout.Rect{X: 157, Y: 2, W: 3, H: 30}
	fx := flatte.Effects[State]{}
	s.toolClick(flatte.MouseEvent{Target: toolPrefix + "agents", X: 158, Y: 3}, fx)
	s.dragRailButton(flatte.MouseEvent{X: 80, Y: 10})
	if s.railDrag.over || s.dragTarget(false) {
		t.Fatal("over the editor is no drop target; the agents' own bar never is")
	}
	s.dragRailButton(flatte.MouseEvent{X: 1, Y: 10})
	if !s.railDrag.over || !s.dragTarget(true) {
		t.Fatal("the left bar is not lit as the drop target")
	}
	if b := s.toolBar(true).(layout.Col); b.Box.Fill != layout.FillSelection {
		t.Fatalf("left bar while over it: %+v", b.Box)
	}
	s.dropRailButton(flatte.MouseEvent{X: 1, Y: 10}, fx)
	if t0, _ := s.toolFor("agents"); s.sideOf(t0) != sideLeft || s.hideSessions {
		t.Fatalf("dropped: side %v hidden %v", s.sideOf(t0), s.hideSessions)
	}
	// Dropped back where it came from: nothing moves, nothing toggles.
	s.toolClick(flatte.MouseEvent{Target: toolPrefix + "agents", X: 1, Y: 3}, fx)
	s.dragRailButton(flatte.MouseEvent{X: 1, Y: 20})
	s.dropRailButton(flatte.MouseEvent{X: 1, Y: 20}, fx)
	if t0, _ := s.toolFor("agents"); s.sideOf(t0) != sideLeft || s.hideSessions {
		t.Fatal("a drag within its own bar changed the pane")
	}
}

// Where the panes are and how the stack is split are kept with the
// workspace.
func TestSidesAreKept(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	s.moveTool("agents", sideLeft)
	s.moveTool("files", sideRight)
	s.sizes.stackL = 9
	w := s.snapshot()
	if w.Sides["agents"] != "left" || w.Sides["files"] != "right" {
		t.Fatalf("saved sides: %v", w.Sides)
	}
	s.toolSides, s.sizes.stackL = nil, 0
	s.applyState(w, false, flatte.Effects[State]{})
	if a, _ := s.toolFor("agents"); s.sideOf(a) != sideLeft {
		t.Fatal("agents side not restored")
	}
	if f, _ := s.toolFor("files"); s.sideOf(f) != sideRight {
		t.Fatal("files side not restored")
	}
	if got := s.sizes.stackL; got != 9 {
		t.Fatalf("stack rows restored as %d", got)
	}
	w.Sides = map[string]string{"agents": "up", "terminal": "left"}
	s.applyState(w, false, flatte.Effects[State]{})
	if len(s.toolSides) != 0 {
		t.Fatalf("bad sides were taken: %v", s.toolSides)
	}
}
