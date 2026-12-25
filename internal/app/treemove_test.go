package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui"
)

// onRow sends the left button's action a on row id of Files, dx cells in.
func onRow(t *testing.T, d *flatest.Driver[State], id string, dx int, a flatte.MouseAction) {
	t.Helper()
	r, ok := frameLayout(d).Rects[treeRowPrefix+id]
	if !ok {
		t.Fatalf("%s is not shown:\n%s", id, frameText(d.Frame()))
	}
	d.Send(flatte.MouseEvent{X: r.X + 6 + dx, Y: r.Y, Button: flatte.MouseLeft, Action: a, Clicks: 1})
}

// A file opens as its row is let go, the row being selected at once; one that
// was dragged, or let go of with Escape, does not open.
func TestADraggedFileDoesNotOpen(t *testing.T) {
	t.Parallel()
	start := func(t *testing.T) (*flatest.Driver[State], *State) {
		d, _, _ := openWeb(t)
		s := d.State()
		s.reveal("src/lib/note.txt")
		d.Settle()
		onRow(t, d, "src/cart.ts", 0, flatte.MousePress)
		if s.filesTree().CursorID() != "src/cart.ts" || len(s.allTabs()) != 0 {
			t.Fatalf("pressed: selected %q, tabs %v", s.filesTree().CursorID(), tabPaths(s))
		}
		return d, s
	}
	t.Run("click", func(t *testing.T) {
		t.Parallel()
		d, s := start(t)
		onRow(t, d, "src/cart.ts", 1, flatte.MouseMotion) // a hand is not that still
		onRow(t, d, "src/cart.ts", 1, flatte.MouseRelease)
		d.Settle()
		if s.currentPath() != "src/cart.ts" || !s.activeTabs()[0].preview {
			t.Errorf("shows %q", s.currentPath())
		}
	})
	t.Run("drop", func(t *testing.T) {
		t.Parallel()
		d, s := start(t)
		onRow(t, d, "src/cart.ts", 5, flatte.MouseMotion)
		onRow(t, d, "src/lib", 0, flatte.MouseMotion)
		onRow(t, d, "src/lib", 0, flatte.MouseRelease)
		waitFor(t, d, "the preview", func(s *State) bool { return s.renamePreview != nil && len(s.renamePreview.rows) > 0 })
		if len(s.allTabs()) != 0 {
			t.Errorf("opened %v", tabPaths(s))
		}
	})
	for name, moved := range map[string]bool{"escape while dragged": true, "escape while held": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, s := start(t)
			if moved {
				onRow(t, d, "src/cart.ts", 5, flatte.MouseMotion)
				onRow(t, d, "src/lib", 0, flatte.MouseMotion)
			}
			d.Send(key(flatte.KeyEscape))
			onRow(t, d, "src/lib", 0, flatte.MouseRelease)
			d.Settle()
			if s.treeDrag.hold.held || s.fileOp != nil || s.renamePreview != nil || len(s.allTabs()) != 0 {
				t.Errorf("still at it: %+v, tabs %v", s.treeDrag, tabPaths(s))
			}
		})
	}
}

// A closed folder opens under what is dragged once it is held there, and
// closes again unless that is where it goes.
func TestDraggingOverAClosedFolder(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		end  func(*testing.T, *flatest.Driver[State])
		open bool
	}{
		"into it": {func(t *testing.T, d *flatest.Driver[State]) { onRow(t, d, "src/lib", 0, flatte.MouseRelease) }, true},
		"into a file of it": {func(t *testing.T, d *flatest.Driver[State]) {
			onRow(t, d, "src/lib/note.txt", 0, flatte.MouseMotion)
			onRow(t, d, "src/lib/note.txt", 0, flatte.MouseRelease)
		}, true},
		"elsewhere": {func(t *testing.T, d *flatest.Driver[State]) {
			onRow(t, d, "src/pages", 0, flatte.MouseMotion)
			onRow(t, d, "src/pages", 0, flatte.MouseRelease)
		}, false},
		"where it was": {func(t *testing.T, d *flatest.Driver[State]) {
			onRow(t, d, "src/tax.ts", 0, flatte.MouseMotion)
			onRow(t, d, "src/tax.ts", 0, flatte.MouseRelease)
		}, false},
		"escape": {func(_ *testing.T, d *flatest.Driver[State]) { d.Send(key(flatte.KeyEscape)) }, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, _, _ := openWeb(t)
			s := d.State()
			s.reveal("src/cart.ts")
			d.Settle()
			onRow(t, d, "src/cart.ts", 0, flatte.MousePress)
			onRow(t, d, "src/cart.ts", 5, flatte.MouseMotion)
			onRow(t, d, "src/pages", 0, flatte.MouseMotion)
			d.Advance(springDelay / 2)
			onRow(t, d, "src/lib", 0, flatte.MouseMotion)
			d.Advance(springDelay * 3 / 4)
			if s.expanded("src/pages") || s.expanded("src/lib") {
				t.Fatal("a folder passed over opened")
			}
			onRow(t, d, "src/lib", 1, flatte.MouseMotion) // it is still held there
			d.Advance(springDelay / 2)
			if !s.expanded("src/lib") {
				t.Fatal("the folder did not open")
			}
			c.end(t, d)
			d.Settle()
			if s.expanded("src/lib") != c.open || s.expanded("src/pages") {
				t.Errorf("lib open: %v, pages open: %v", s.expanded("src/lib"), s.expanded("src/pages"))
			}
			d.Advance(springDelay * 2)
			if s.expanded("src/pages") || s.expanded("src/lib") != c.open {
				t.Error("a folder opened after the drag")
			}
		})
	}
}

// The tree scrolls while something is held at its top or bottom edge, and
// what is under the pointer is where it would go.
func TestDraggingAtTheTreesEdge(t *testing.T) {
	t.Parallel()
	files := map[string]string{"a.txt": "a\n"}
	for i := range 80 {
		files[fmt.Sprintf("d%02d/x.txt", i)] = "x\n"
	}
	d := launch(t, restoreRoot(t, files))
	d.Resize(120, 30)
	s := d.State()
	d.Settle()
	first := s.filesTree().VisibleRows()[0].ID
	body := frameLayout(d).Rects[idTreeBody]
	move := func(y int) {
		id, _ := frameLayout(d).HitTest(body.X+6, y)
		d.Send(flatte.MouseEvent{X: body.X + 6, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseMotion, Target: id})
	}
	under := func(y int) string {
		id, _ := frameLayout(d).HitTest(body.X+6, y)
		return strings.TrimPrefix(id, treeRowPrefix)
	}
	onRow(t, d, first, 0, flatte.MousePress)
	onRow(t, d, first, 5, flatte.MouseMotion)
	bottom := body.Y + body.H - 1
	move(bottom)
	for range 12 {
		d.Advance(edgeDelay)
	}
	down := s.filesTree().Offset()
	if down < 5 {
		t.Fatalf("scrolled %d rows down", down)
	}
	if got := under(bottom); s.treeDrag.over != got {
		t.Errorf("it would go to %q, the pointer is on %q", s.treeDrag.over, got)
	}
	if open := slices.ContainsFunc(s.filesTree().VisibleRows(), func(r flatui.TreeRow) bool { return r.Expanded }); open {
		t.Error("a folder scrolled past opened")
	}
	move(body.Y + body.H/2)
	at := s.filesTree().Offset()
	d.Advance(2 * time.Second)
	if s.filesTree().Offset() != at {
		t.Error("it scrolls on, away from the edge")
	}
	move(body.Y)
	for range 100 {
		d.Advance(edgeDelay)
	}
	if s.filesTree().Offset() != 0 {
		t.Errorf("%d rows from the top", s.filesTree().Offset())
	}
	move(bottom)
	d.Send(key(flatte.KeyEscape))
	at = s.filesTree().Offset()
	d.Advance(2 * time.Second)
	if s.filesTree().Offset() != at {
		t.Error("it scrolls after Escape")
	}
}
