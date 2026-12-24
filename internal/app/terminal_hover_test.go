package app

import (
	"regexp"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/penne/internal/term"
)

// underlines is a style with an underline, not a background color (48).
var underlines = regexp.MustCompile("\x1b\\[4[m;:]")

// Kept serial: it checks modifier-release routing between hover frames.
func TestCommandHoverUnderlinesAndClearsTerminalLink(t *testing.T) {
	d, _ := editing(t, "README.md")
	s := d.State()
	tm, _ := withTerminal(t, d)
	tm.screen.Feed([]byte("https://go.dev/doc"))
	d.Settle()
	r, ok := s.termRect(idTermBody)
	if !ok {
		t.Fatal("no terminal body")
	}
	move := func(x int, mod flatte.Mod) {
		d.Send(flatte.MouseEvent{X: x, Y: r.Y, Target: idTermBody, TargetRect: r, Button: flatte.MouseNone, Action: flatte.MouseMotion, Mod: mod})
	}

	move(r.X+1+12, flatte.ModSuper)
	if got := d.Frame().Pointer; got != flatte.PointerShapeHand {
		t.Fatalf("link pointer = %v, want hand", got)
	}
	if !underlines.MatchString(d.Frame().Content) {
		t.Fatal("hovered link is not underlined")
	}

	d.Send(flatte.ModifiersEvent{})
	if got := d.Frame().Pointer; got != flatte.PointerShapeDefault {
		t.Fatalf("pointer after Command release = %v", got)
	}
	if underlines.MatchString(d.Frame().Content) {
		t.Fatal("underline remained after Command release")
	}

	move(r.X+1+12, flatte.ModSuper)
	move(r.X+r.W+2, flatte.ModSuper)
	if got := d.Frame().Pointer; got != flatte.PointerShapeDefault {
		t.Fatalf("pointer after leaving link = %v", got)
	}
}

func TestTerminalSelectionFollowsScreenReflow(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	tm, _ := withTerminal(t, d)
	tm.screen.Resize(8, 3)
	tm.screen.Feed([]byte("abcdefghijkl"))
	tm.sel = term.Span{From: term.Pos{Line: 0, Col: 2}, To: term.Pos{Line: 0, Col: 6}}
	tm.resizeScreen(5, 3)
	if got := tm.screen.SpanText(tm.sel); got != "cdef" {
		t.Fatalf("selection after pane resize = %q, want %q", got, "cdef")
	}
}

// A terminal with a long scrollback reflows once its size has settled,
// not on every frame of a drag; a short one at once.
func TestALargeTerminalReflowsOnceTheSizeSettles(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "README.md")
	s := d.State()
	tm, _ := withTerminal(t, d)
	cols, rows := tm.screen.Size()
	p := s.terminalPane(tm)
	s.adoptTermSize(p, layout.Rect{W: cols - 2, H: rows})
	if c, _ := tm.screen.Size(); c != cols-2 {
		t.Fatalf("a short terminal waited: %d columns, want %d", c, cols-2)
	}
	for range reflowNowBelow + 10 {
		tm.screen.Feed([]byte("a line\r\n"))
	}
	for _, w := range []int{cols - 6, cols - 4} { // two frames of a drag
		s.adoptTermSize(p, layout.Rect{W: w, H: rows})
		d.Send(flatte.LayoutEvent{})
	}
	if c, _ := tm.screen.Size(); c != cols-2 {
		t.Fatalf("reflowed mid-drag: %d columns", c)
	}
	d.Advance(reflowSettle)
	d.Settle()
	if c, _ := tm.screen.Size(); c != cols-4 {
		t.Fatalf("after it settled: %d columns, want %d", c, cols-4)
	}
}
