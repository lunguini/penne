package app

import (
	"slices"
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
	if l, r := ids(true), ids(false); slices.Index(l, toolPrefix+"agents") != slices.Index(l, toolPrefix+"commit")+1 || len(r) != 1 || r[0] != toolPrefix+"outline" {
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
	if len(menu) != 1 || menu[0].Label != "Move to" || menu[0].Items[groupRightTop].Label != "Right Top" {
		t.Fatalf("button menu: %+v", menu)
	}
	d.Send(flatte.MenuEvent{ID: menu[0].Items[groupRightTop].ID})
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
	s.toolClick(flatte.MouseEvent{Target: toolPrefix + "agents", X: 158, Y: 3})
	s.dragRailButton(flatte.MouseEvent{X: 80, Y: 10})
	if s.railDrag.over {
		t.Fatal("over the editor is no drop target")
	}
	s.dragRailButton(flatte.MouseEvent{X: 1, Y: 10})
	if !s.railDrag.over || s.railDrag.to != groupLeftTop {
		t.Fatalf("the left bar's top is not the drop target: %+v", s.railDrag)
	}
	s.dropRailButton(flatte.MouseEvent{X: 1, Y: 10}, fx)
	if s.groupOf("agents") != groupLeftTop || !s.toolOn(toolAgents) {
		t.Fatalf("dropped: group %v hidden %v", s.groupOf("agents"), !s.toolOn(toolAgents))
	}
	// Dropped back where it came from: nothing moves, nothing toggles.
	s.toolClick(flatte.MouseEvent{Target: toolPrefix + "agents", X: 1, Y: 3})
	s.dragRailButton(flatte.MouseEvent{X: 1, Y: 14})
	s.dropRailButton(flatte.MouseEvent{X: 1, Y: 14}, fx)
	if s.groupOf("agents") != groupLeftTop || !s.toolOn(toolAgents) {
		t.Fatal("a drag within its own place changed the pane")
	}
}

// Where the panes are and how the stack is split are kept with the
// workspace.
func TestSidesAreKept(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	s.moveToolTo("agents", groupLeftTop, -1)
	s.moveToolTo("files", groupRightTop, -1)
	s.sizes.stackL = 9
	w := s.snapshot()
	if !slices.Contains(w.Rails["left"], "agents") || !slices.Contains(w.Rails["right"], "files") {
		t.Fatalf("saved rails: %v", w.Rails)
	}
	s.toolRails, s.sizes.stackL = railLayout{}, 0
	s.applyState(w, false, flatte.Effects[State]{})
	if s.groupOf("agents") != groupLeftTop || s.groupOf("files") != groupRightTop {
		t.Fatal("sides not restored")
	}
	if got := s.sizes.stackL; got != 9 {
		t.Fatalf("stack rows restored as %d", got)
	}
}
