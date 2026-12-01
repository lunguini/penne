package app

import (
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
)

// Every border a window can drag asks for the resize pointer across it:
// left-right for one between columns (the side panels' edges, panes side
// by side), up-down for one between rows (stacked panes, stacked side
// panels, a terminal's header).
func TestSplittersAskForTheirResizePointer(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	d := launch(t, root)
	d.Resize(200, 60)
	openAll(t, d, "a.txt")
	s := d.State()
	s.splitEditor(dropRight)
	s.splitEditor(dropBottom)
	d.Settle()
	m := windowMetrics
	scene := layout.LayoutScene(View(s, flatte.RenderContext{Width: 200, Height: 60, Graphical: true}).Root, 200*m.Column, 60*m.Line, m)
	kinds := map[string]layout.Resize{}
	for _, op := range scene.Ops {
		box, ok := op.(layout.BoxOp)
		if !ok || box.Box.Resize == layout.ResizeNone {
			continue
		}
		kinds[box.ID] = box.Box.Resize
		want := layout.ResizeRows
		if box.Rect.H > box.Rect.W {
			want = layout.ResizeColumns
		}
		if box.Box.Resize != want {
			t.Errorf("%s (%+v) asks for %v, want %v", box.ID, box.Rect, box.Box.Resize, want)
		}
	}
	for _, id := range []string{idSplitTree, idSplitSessions} {
		if kinds[id] != layout.ResizeColumns {
			t.Errorf("side panel edge %s: %v, want columns", id, kinds[id])
		}
	}
	rows, cols := 0, 0
	for _, k := range kinds {
		switch k {
		case layout.ResizeRows:
			rows++
		case layout.ResizeColumns:
			cols++
		}
	}
	if rows < 1 || cols < 3 {
		t.Errorf("%d row and %d column borders: %v", rows, cols, kinds)
	}
}
