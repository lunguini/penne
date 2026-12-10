package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/config"
)

// stickySource is a Python class with a long method: Outer 0.., method 1..,
// its body (n lines) from 2, then a second method and a function.
func stickySource(n int) string {
	var b strings.Builder
	b.WriteString("class Outer:\n    def method(self):\n")
	for i := range n {
		fmt.Fprintf(&b, "        v%d = %d\n", i, i)
	}
	b.WriteString("\n    def other(self):\n        pass\n\ndef top():\n    pass\n")
	for range 40 {
		b.WriteString("    z = 0\n")
	}
	return b.String()
}

// nestedSource is five definitions deep (A to D, then f), f's body n lines.
func nestedSource(n int) string {
	var b strings.Builder
	b.WriteString("class A:\n    class B:\n        class C:\n            class D:\n                def f(self):\n")
	for i := range n {
		fmt.Fprintf(&b, "                    v%d = %d\n", i, i)
	}
	return b.String()
}

// scrollTo wheels the code until its top line is top (a multiple of the
// wheel's step), over the code's middle.
func scrollTo(t *testing.T, d *flatest.Driver[State], top int) {
	t.Helper()
	s := d.State()
	body := s.editorBody
	for range 200 {
		if s.currentFile().scroll >= top {
			break
		}
		d.Send(flatte.MouseEvent{X: body.X + 20, Y: body.Y + body.H/2, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
	}
	if got := s.currentFile().scroll; got != top {
		t.Fatalf("scrolled to %d, want %d", got, top)
	}
}

// pinned are the names of the headers pinned over the code.
func pinned(s *State) (out []string) {
	v := s.paneView(s.pane)
	for _, i := range v.stickyScopes() {
		out = append(out, v.file.structure.scopes.syms[i].Name)
	}
	return out
}

// codeRow is the text of row y of the code view (0 the top), past the gutter.
func codeRow(d *flatest.Driver[State], y int) string {
	s := d.State()
	lines := strings.Split(frameText(d.Frame()), "\n")
	row := []rune(lines[s.editorBody.Y+y])
	return strings.TrimSpace(string(row[min(s.editorBody.X, len(row)):]))
}

// Scrolling a long method pins the class and the method over the code, the
// method's header last, and the headers leave as the scroll leaves them.
func TestStickyScrollPinsTheEnclosingHeaders(t *testing.T) {
	t.Parallel()
	d := crumbApp(t, map[string]string{"s.py": stickySource(60)}, "s.py", 120)
	s := d.State()
	if got := pinned(s); len(got) != 0 {
		t.Fatalf("pinned at the top: %q", got)
	}
	scrollTo(t, d, 3) // the method's header (line 1) is above the top now
	if got, want := pinned(s), []string{"Outer", "method"}; !slices.Equal(got, want) {
		t.Fatalf("pinned %q, want %q", got, want)
	}
	if got := codeRow(d, 0); !strings.Contains(got, "class Outer:") {
		t.Errorf("row 0 is %q, want the class's header", got)
	}
	if got := codeRow(d, 1); !strings.Contains(got, "def method(self):") {
		t.Errorf("row 1 is %q, want the method's header", got)
	}
	if got := codeRow(d, 2); !strings.Contains(got, "v3 = 3") {
		t.Errorf("row 2 is %q, want the first line below the covered two (v3)", got)
	}
	scrollTo(t, d, 30)
	if got, want := pinned(s), []string{"Outer", "method"}; !slices.Equal(got, want) {
		t.Fatalf("deep in the method: pinned %q, want %q", got, want)
	}
	// Where the method ends, the next one's header takes its place.
	scrollTo(t, d, 63)
	if got, want := pinned(s), []string{"Outer", "other"}; !slices.Equal(got, want) {
		t.Fatalf("at the next method: pinned %q, want %q", got, want)
	}
	// Past the class nothing is pinned.
	scrollTo(t, d, 66)
	if got := pinned(s); len(got) != 0 {
		t.Fatalf("past the class: pinned %q", got)
	}
	// Back at the top nothing is pinned.
	for s.currentFile().scroll > 0 {
		d.Send(flatte.MouseEvent{X: s.editorBody.X + 20, Y: s.editorBody.Y + 5, Button: flatte.MouseWheelUp, Action: flatte.MousePress})
	}
	if got := pinned(s); len(got) != 0 {
		t.Fatalf("pinned back at the top: %q", got)
	}
}

// A Go method pins its own header; there is no enclosing type to add.
func TestStickyScrollPinsAGoFunction(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	b.WriteString("package p\n\ntype T struct{}\n\nfunc (t T) Long() {\n")
	for i := range 60 {
		fmt.Fprintf(&b, "\t_ = %d\n", i)
	}
	b.WriteString("}\n")
	d := crumbApp(t, map[string]string{"p.go": b.String()}, "p.go", 120)
	scrollTo(t, d, 9)
	if got, want := pinned(d.State()), []string{"Long"}; !slices.Equal(got, want) {
		t.Fatalf("pinned %q, want %q", got, want)
	}
	if got := codeRow(d, 0); !strings.Contains(got, "func (t T) Long() {") {
		t.Errorf("row 0 is %q", got)
	}
}

// A press on a pinned header goes to it, and the caret is not left under
// the headers that cover the rows above.
func TestStickyScrollHeaderPressJumps(t *testing.T) {
	t.Parallel()
	d := crumbApp(t, map[string]string{"s.py": stickySource(60)}, "s.py", 120)
	s := d.State()
	scrollTo(t, d, 30)
	clickTarget(t, d, stickyPrefix+"1") // def method
	if got := s.currentFile().doc.Cursor().Line; got != 1 {
		t.Fatalf("caret on line %d, want 1 (the method's header)", got)
	}
	_, y, ok := s.cellOf(s.currentFile().doc.Cursor())
	if !ok || y < len(pinned(s)) {
		t.Fatalf("the caret is at row %d (shown %v) under %d pinned headers", y, ok, len(pinned(s)))
	}
	if got := codeRow(d, y); !strings.Contains(got, "def method(self):") {
		t.Errorf("the caret's row shows %q", got)
	}
	// The class's header is a press away too.
	scrollTo(t, d, s.currentFile().scroll+3)
	clickTarget(t, d, stickyPrefix+"0")
	if got := s.currentFile().doc.Cursor().Line; got != 0 {
		t.Fatalf("caret on line %d, want the class's 0", got)
	}
}

// Moving the caret up toward the top never leaves it under the headers:
// the view scrolls to keep it in the open.
func TestStickyScrollKeepsTheCaretBelowTheHeaders(t *testing.T) {
	t.Parallel()
	for _, wrap := range []bool{false, true} {
		t.Run(fmt.Sprintf("wrap=%v", wrap), func(t *testing.T) {
			t.Parallel()
			d := crumbApp(t, map[string]string{"s.py": stickySource(60)}, "s.py", 120)
			s := d.State()
			s.settings.cfg.Editor.SoftWrap = wrap
			goToLine(d, 50)
			for line := 50; line >= 0; line-- {
				goToLine(d, line)
				_, y, ok := s.cellOf(s.currentFile().doc.Cursor())
				if n := len(pinned(s)); !ok || y < n {
					t.Fatalf("caret on line %d is at row %d (shown %v) under %d pinned headers (top %d)", line, y, ok, n, s.currentFile().scroll)
				}
			}
		})
	}
}

// The setting caps the headers (outermost kept) or turns them off; large
// files have none.
func TestStickyScrollSettingAndLargeFiles(t *testing.T) {
	t.Parallel()
	d := crumbApp(t, map[string]string{"n.py": nestedSource(60)}, "n.py", 120)
	s := d.State()
	scrollTo(t, d, 12)
	if got, want := pinned(s), []string{"A", "B", "C", "D", "f"}; !slices.Equal(got, want) {
		t.Fatalf("default: pinned %q, want all five", got)
	}
	s.settings.cfg.Editor.StickyScroll = config.StickyThree
	if got, want := pinned(s), []string{"A", "B", "C"}; !slices.Equal(got, want) {
		t.Fatalf("up to 3: pinned %q, want %q", got, want)
	}
	if got := codeRow(d, 2); !strings.Contains(got, "class C:") {
		t.Errorf("row 2 is %q, want the third header", got)
	}
	s.settings.cfg.Editor.StickyScroll = config.StickyOff
	if got := pinned(s); len(got) != 0 {
		t.Fatalf("off: pinned %q", got)
	}
	s.settings.cfg.Editor.StickyScroll = ""
	s.currentFile().large = true
	if got := pinned(s); len(got) != 0 {
		t.Fatalf("a large file: pinned %q", got)
	}
}

// The wheel over a pinned header scrolls the code beneath it.
func TestStickyScrollLetsTheWheelThrough(t *testing.T) {
	t.Parallel()
	d := crumbApp(t, map[string]string{"s.py": stickySource(60)}, "s.py", 120)
	s := d.State()
	scrollTo(t, d, 30)
	before := s.currentFile().scroll
	d.Send(flatte.MouseEvent{X: s.editorBody.X + 12, Y: s.editorBody.Y, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
	if got := s.currentFile().scroll; got != before+wheelLines {
		t.Fatalf("the wheel over a header moved the view from %d to %d, want %d", before, got, before+wheelLines)
	}
}

// Folded lines above the top take no rows: the headers are still the
// definitions around the first row shown.
func TestStickyScrollWithFolds(t *testing.T) {
	t.Parallel()
	src := "class First:\n    def a(self):\n        pass\n\n" + stickySource(60)
	d := crumbApp(t, map[string]string{"s.py": src}, "s.py", 120)
	s := d.State()
	s.FoldForSnapshot(1) // First's method: two lines out of view
	d.Settle()
	if len(s.currentFile().doc.Folds()) != 1 {
		t.Fatalf("folds %v", s.currentFile().doc.Folds())
	}
	for range 3 { // the fold's two lines are one row: the top steps past them
		d.Send(flatte.MouseEvent{X: s.editorBody.X + 20, Y: s.editorBody.Y + s.editorBody.H/2, Button: flatte.MouseWheelDown, Action: flatte.MousePress})
	}
	if got, want := pinned(s), []string{"Outer", "method"}; !slices.Equal(got, want) {
		t.Fatalf("pinned %q, want %q (top %d)", got, want, s.currentFile().scroll)
	}
}

// With soft wrap the headers follow the first row shown.
func TestStickyScrollWithSoftWrap(t *testing.T) {
	t.Parallel()
	d := crumbApp(t, map[string]string{"s.py": stickySource(60)}, "s.py", 120)
	s := d.State()
	s.settings.cfg.Editor.SoftWrap = true
	d.Settle()
	scrollTo(t, d, 12)
	if got, want := pinned(s), []string{"Outer", "method"}; !slices.Equal(got, want) {
		t.Fatalf("pinned %q, want %q", got, want)
	}
	if got := codeRow(d, 1); !strings.Contains(got, "def method(self):") {
		t.Errorf("row 1 is %q", got)
	}
}
