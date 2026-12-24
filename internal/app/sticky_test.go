package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"
)

// Scrolling the files keeps a scrolled-past folder pinned at the top of the
// tree, and clicking the pin goes back to the folder's row.
func TestTreeKeepsScrolledFoldersPinned(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "pkg", "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range 60 {
		os.WriteFile(filepath.Join(root, "pkg", "inner", fmt.Sprintf("f%02d.go", i)), nil, 0o644)
	}
	if err := os.WriteFile(filepath.Join(root, "pkg", "z.go"), nil, 0o644); err != nil { // pkg keeps a row of its own
		t.Fatal(err)
	}
	d := openWorkspace(t, root, 120)
	selectPath(t, d, "pkg/inner")
	d.Send(key(flatte.KeyEnter)) // open inner; pkg opened on the way
	d.Settle()
	s := d.State()
	if s.treeRows <= 3 {
		t.Fatalf("tree rows %d", s.treeRows)
	}
	// The pane's first line is its header; the rows start below it.
	pane := s.rects[idTreePane]
	body := layout.Rect{X: pane.X, Y: pane.Y + 1, W: pane.W, H: pane.H - 1}
	for range 4 {
		d.Send(flatte.MouseEvent{X: body.X + 2, Y: body.Y + 2, Button: flatte.MouseWheelDown})
	}
	d.Settle()
	top := treeLines(d, body, 2)
	if !strings.Contains(top[0], "pkg") || !strings.Contains(top[1], "inner") {
		t.Fatalf("top of the tree after scrolling:\n%s", strings.Join(top, "\n"))
	}
	// Clicking the pinned inner folder goes back to its row, selected and
	// in view (not under a pin).
	d.Send(flatte.MouseEvent{X: body.X + 6, Y: body.Y + 1, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Send(flatte.MouseEvent{X: body.X + 6, Y: body.Y + 1, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
	d.Settle()
	if s.tree.CursorID() != "pkg/inner" {
		t.Fatalf("clicked the pin: cursor %q", s.tree.CursorID())
	}
	if p := len(s.tree.Pinned()); s.tree.Offset()+p > 1 {
		t.Errorf("inner's row (1) under the pins: offset %d pins %d", s.tree.Offset(), p)
	}
}

// treeLines is the first n lines of the frame's text inside r.
func treeLines(d *flatest.Driver[State], r layout.Rect, n int) []string {
	lines := strings.Split(frameText(d.Frame()), "\n")
	var out []string
	for y := r.Y; y < r.Y+n && y < len(lines); y++ {
		l := []rune(lines[y])
		out = append(out, string(l[min(r.X, len(l)):min(r.X+r.W, len(l))]))
	}
	return out
}

// With a file selected, a trackpad scrolls on past it as it reaches the
// pinned folders, every line moving the tree (it stuck there).
func TestTreeWheelScrollsPastTheSelectionAtThePins(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range 80 {
		os.WriteFile(filepath.Join(root, "pkg", fmt.Sprintf("f%02d.go", i)), nil, 0o644)
	}
	d := openWorkspace(t, root, 120)
	selectPath(t, d, "pkg/f05.go")
	s := d.State()
	pane := s.rects[idTreePane]
	for notch := range 12 {
		before := s.tree.Offset()
		d.Send(flatte.MouseEvent{X: pane.X + 2, Y: pane.Y + 4, Button: flatte.MouseWheelDown, Scroll: 1, HasPrecise: true})
		d.Settle()
		s.tree.SetHeight(s.treeRows) // a window lays out (and sets the height) every frame
		if s.tree.Offset() <= before {
			t.Fatalf("notch %d: offset %d, was %d (selection %q)", notch, s.tree.Offset(), before, s.tree.CursorID())
		}
	}
}
