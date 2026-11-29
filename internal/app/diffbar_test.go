package app

import (
	"sort"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"
)

func nodeByID(root layout.Node, id string) layout.Node {
	if n, ok := root.(interface{ GetID() string }); ok && n.GetID() == id {
		return root
	}
	if parent, ok := root.(interface{ GetChildren() []layout.Node }); ok {
		for _, child := range parent.GetChildren() {
			if found := nodeByID(child, id); found != nil {
				return found
			}
		}
	}
	return nil
}

// Kept serial: the terminal test host shares one cell palette.
func TestDiffBarFitsAsItsPaneShrinks(t *testing.T) {
	root := gitWorkspace(t,
		map[string]string{"a.go": "package a\n\nfunc value() int { return 1 }\n"},
		map[string]string{"a.go": "package a\n\nfunc value() int { return 2 }\n"})

	for _, graphical := range []bool{false, true} {
		t.Run(map[bool]string{false: "terminal", true: "window"}[graphical], func(t *testing.T) {
			t.Parallel()
			widths := []int{200, 120, 90, 72, 56, 40, 32}
			d := flatest.StartWith(App(testState(t, root)), flatest.Options{Width: 200, Height: 32, Graphical: graphical})
			t.Cleanup(d.Close)
			d.Settle()
			openForDiff(t, d, "a.go")

			full, icons, overflow := false, false, false
			for _, width := range widths {
				d.Resize(width, 32)
				frame := d.Frame()
				state := d.State()
				rootNode := frame.Root
				rects := layout.Solve(rootNode, width, 32)
				bar, ok := rects[state.id(idDiffBar)]
				if !ok {
					t.Fatalf("width %d: diff bar has no layout rect", width)
				}
				if bar.W <= 0 {
					continue
				}
				var controls []layout.Rect
				for _, id := range []string{idDiffPrev, idDiffNext, idDiffAll, idDiffMode, idDiffText, idDiffOverflow} {
					r, visible := rects[state.id(id)]
					if !visible {
						continue
					}
					if r.W <= 0 {
						continue
					}
					if r.X < bar.X || r.X+r.W > bar.X+bar.W || r.W <= 0 {
						t.Fatalf("width %d: %s rect %+v escapes bar %+v", width, id, r, bar)
					}
					controls = append(controls, r)
				}
				sort.Slice(controls, func(i, j int) bool { return controls[i].X < controls[j].X })
				for i := 1; i < len(controls); i++ {
					if controls[i-1].X+controls[i-1].W > controls[i].X {
						t.Fatalf("width %d: controls overlap: %+v and %+v", width, controls[i-1], controls[i])
					}
				}

				mode := nodeByID(rootNode, state.id(idDiffMode))
				all := nodeByID(rootNode, state.id(idDiffAll))
				text := nodeByID(rootNode, state.id(idDiffText))
				if _, ok := mode.(layout.Button); ok {
					if _, ok := all.(layout.Button); ok {
						if _, ok := text.(layout.Button); ok {
							full = true
						}
					}
				}
				if _, ok := mode.(layout.Row); ok {
					icons = true
					if layoutTooltip(rootNode, state.id(idDiffMode)) == "" {
						t.Fatalf("width %d: icon-only mode button has no tooltip", width)
					}
				}
				if _, ok := mode.(layout.Button); ok && layoutTooltip(rootNode, state.id(idDiffMode)) == "" {
					t.Fatalf("width %d: text mode button has no tooltip", width)
				}
				if nodeByID(rootNode, state.id(idDiffOverflow)) != nil {
					overflow = true
				}
			}
			if !full || !icons || !overflow {
				t.Fatalf("missing a responsive state: full=%v icons=%v overflow=%v", full, icons, overflow)
			}
		})
	}
}

func TestDiffBarOverflowMenuClosesWithEscapeAndOutsideClick(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t,
		map[string]string{"a.go": "package a\n\nfunc value() int { return 1 }\n"},
		map[string]string{"a.go": "package a\n\nfunc value() int { return 2 }\n"})
	d := flatest.StartWith(App(testState(t, root)), flatest.Options{Width: 200, Height: 32})
	t.Cleanup(d.Close)
	d.Settle()
	openForDiff(t, d, "a.go")
	d.Resize(40, 32)
	s := d.State()
	frame := d.Frame()
	rects := layout.Solve(frame.Root, 40, 32)
	overflow, ok := rects[s.id(idDiffOverflow)]
	if !ok {
		t.Fatal("narrow diff bar has no overflow button")
	}
	d.Send(click(overflow.X, overflow.Y))
	if s.activeOverlay() != overlayDiffOverflow || !strings.Contains(frameText(d.Frame()), "Unified") {
		t.Fatal("overflow menu did not open")
	}
	frame = d.Frame()
	if text := frameText(frame); !strings.Contains(text, "Previous change") || !strings.Contains(text, "Text diff") {
		t.Fatalf("overflow menu is incomplete:\n%s", text)
	}
	panel := layout.Solve(frame.Root, 40, 32)[s.id(idDiffOverflowPanel)]
	if panel.W <= 0 || panel.X < 0 || panel.X+panel.W > 40 {
		t.Fatalf("overflow panel escapes the window: %+v", panel)
	}
	if layoutTooltip(d.Frame().Root, s.id(idDiffMode)) == "" {
		t.Fatal("overflow mode button has no tooltip")
	}
	for range 3 {
		d.Send(key(flatte.KeyDown))
	}
	d.Send(key(flatte.KeyEnter))
	if !s.diffUnified || s.activeOverlay() != overlayNone {
		t.Fatal("keyboard selection did not switch to unified")
	}
	frame = d.Frame()
	rects = layout.Solve(frame.Root, 40, 32)
	overflow = rects[s.id(idDiffOverflow)]
	d.Send(click(overflow.X, overflow.Y))
	x, y := textAt(t, d, "Side by side")
	d.Send(click(x, y))
	if s.diffUnified || s.activeOverlay() != overlayNone {
		t.Fatal("the overflow mode action did not switch back to side by side")
	}
	frame = d.Frame()
	rects = layout.Solve(frame.Root, 40, 32)
	overflow = rects[s.id(idDiffOverflow)]
	d.Send(click(overflow.X, overflow.Y))
	d.Send(key(flatte.KeyEscape))
	if s.activeOverlay() != overlayNone {
		t.Fatal("Escape did not close the overflow menu")
	}

	frame = d.Frame()
	rects = layout.Solve(frame.Root, 40, 32)
	overflow = rects[s.id(idDiffOverflow)]
	d.Send(click(overflow.X, overflow.Y))
	bar := rects[s.id(idDiffBar)]
	d.Send(click(bar.X, bar.Y))
	if s.activeOverlay() != overlayNone {
		t.Fatal("clicking outside did not close the overflow menu")
	}
}
