package app

import (
	"reflect"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
)

const fixture = "testdata/project"

func start(t *testing.T, width int) *flatest.Driver[State] {
	t.Helper()
	d := flatest.Start(App(New(fixture)), width)
	t.Cleanup(d.Close)
	d.Settle()
	return d
}

func key(k flatte.Key) flatte.KeyEvent { return flatte.KeyEvent{Key: k} }
func char(r rune) flatte.KeyEvent      { return flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: r} }

func frameText(f flatte.Frame) string { return flatest.CleanFrame(f.Content) }

// selectPath moves the tree cursor to path, expanding parents on the way.
func selectPath(t *testing.T, d *flatest.Driver[State], path string) {
	t.Helper()
	parts := strings.Split(path, "/")
	for i := range parts {
		want := strings.Join(parts[:i+1], "/")
		found := false
		for range 200 {
			if d.State().tree.CursorID() == want {
				found = true
				break
			}
			d.Send(key(flatte.KeyDown))
		}
		if !found {
			t.Fatalf("tree never reached %q", want)
		}
		if i < len(parts)-1 {
			d.Send(key(flatte.KeyRight))
		}
	}
}

func TestScanFillsTreeAndHeader(t *testing.T) {
	d := flatest.Start(App(New(fixture)), 120)
	defer d.Close()
	if got := frameText(d.Frame()); !strings.Contains(got, "Scanning…") || !strings.Contains(got, "scanning…") {
		t.Fatalf("pre-scan frame lacks scanning state:\n%s", got)
	}
	f := d.Settle()
	flatest.AssertGoldenFrame(t, "testdata/initial.golden", f)
	s := d.State()
	if s.scanning || s.scanErr != nil || s.fileCount != 8 {
		t.Fatalf("scan state: scanning=%v err=%v count=%d", s.scanning, s.scanErr, s.fileCount)
	}
}

func TestOpenFileShowsLinesWithGutter(t *testing.T) {
	d := start(t, 120)
	selectPath(t, d, "cmd/demo/main.go")
	f := d.Send(key(flatte.KeyEnter))
	if !strings.Contains(frameText(f), "Loading…") {
		t.Fatalf("open did not show loading:\n%s", frameText(f))
	}
	if d.State().focused() != PaneEditor {
		t.Fatalf("focus = %v, want editor", d.State().focused())
	}
	flatest.AssertGoldenFrame(t, "testdata/open.golden", d.Settle())
}

func TestNarrowFrameHidesSessions(t *testing.T) {
	d := start(t, 80)
	got := frameText(d.Frame())
	if strings.Contains(got, "Sessions") {
		t.Fatalf("80-col frame shows sessions pane:\n%s", got)
	}
	flatest.AssertGoldenFrame(t, "testdata/narrow.golden", d.Frame())
}

func TestEditorScrollClamps(t *testing.T) {
	d := start(t, 120)
	selectPath(t, d, "long.txt")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	s := d.State()
	rows := measure(120, 24).bodyRows

	d.Send(key(flatte.KeyUp))
	if s.file.scroll != 0 {
		t.Fatalf("scroll above top = %d", s.file.scroll)
	}
	d.Send(char('G'))
	if want := 60 - rows; s.file.scroll != want {
		t.Fatalf("G scroll = %d, want %d", s.file.scroll, want)
	}
	d.Send(key(flatte.KeyDown))
	if want := 60 - rows; s.file.scroll != want {
		t.Fatalf("scroll past end = %d, want %d", s.file.scroll, want)
	}
	if got := frameText(d.Frame()); !strings.Contains(got, "line 60") || !strings.Contains(got, "of 60") {
		t.Fatalf("bottom frame:\n%s", got)
	}
	d.Send(char('g'))
	d.Send(key(flatte.KeyPageDown))
	if s.file.scroll != rows {
		t.Fatalf("page down = %d, want %d", s.file.scroll, rows)
	}
	// Shrinking the frame keeps scroll valid.
	d.Send(flatte.ResizeEvent{Width: 120, Height: 80})
	if s.file.scroll != 0 {
		t.Fatalf("scroll after grow = %d, want 0 (everything fits)", s.file.scroll)
	}
}

func TestBinaryFileShowsMessage(t *testing.T) {
	d := start(t, 120)
	selectPath(t, d, "logo.bin")
	d.Send(key(flatte.KeyEnter))
	if got := frameText(d.Settle()); !strings.Contains(got, "Binary file — not shown.") {
		t.Fatalf("binary frame:\n%s", got)
	}
}

func TestLatestOpenWins(t *testing.T) {
	d := start(t, 120)
	selectPath(t, d, "README.md")
	d.Send(key(flatte.KeyEnter))
	d.Send(key(flatte.KeyTab)) // editor -> sessions
	d.Send(key(flatte.KeyTab)) // sessions -> tree
	d.Send(key(flatte.KeyUp))
	if id := d.State().tree.CursorID(); id != "long.txt" {
		t.Fatalf("cursor = %q", id)
	}
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if p := d.State().file.path; p != "long.txt" || len(d.State().file.lines) != 60 {
		t.Fatalf("open file = %q (%d lines), want long.txt", p, len(d.State().file.lines))
	}
}

func TestTreeLeftCollapsesThenSelectsParent(t *testing.T) {
	d := start(t, 120)
	selectPath(t, d, "cmd/demo/main.go")
	d.Send(key(flatte.KeyLeft))
	if id := d.State().tree.CursorID(); id != "cmd/demo" {
		t.Fatalf("left from file -> %q, want cmd/demo", id)
	}
	d.Send(key(flatte.KeyLeft))
	if row, _ := d.State().cursorRow(); row.Expanded {
		t.Fatal("left on expanded dir did not collapse it")
	}
	d.Send(key(flatte.KeyLeft))
	if id := d.State().tree.CursorID(); id != "cmd" {
		t.Fatalf("left from collapsed dir -> %q, want cmd", id)
	}
}

func TestFocusAndQuitBindings(t *testing.T) {
	d := start(t, 120)
	s := d.State()
	for _, want := range []Pane{PaneEditor, PaneSessions, PaneTree} {
		d.Send(key(flatte.KeyTab))
		if s.focused() != want {
			t.Fatalf("focus = %v, want %v", s.focused(), want)
		}
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyTab, Mod: flatte.ModShift})
	if s.focused() != PaneSessions {
		t.Fatalf("shift-tab focus = %v", s.focused())
	}
	d.Send(char('q'))
	if d.Quit() {
		t.Fatal("plain q quit the app")
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: 'q', Mod: flatte.ModCtrl})
	if !d.Quit() {
		t.Fatal("ctrl+q did not quit")
	}
}

func TestScanErrorIsShown(t *testing.T) {
	d := flatest.Start(App(New("testdata/missing")), 120)
	defer d.Close()
	got := frameText(d.Settle())
	if !strings.Contains(got, "scan failed") || !strings.Contains(got, "no such file") {
		t.Fatalf("scan error frame:\n%s", got)
	}
}

func TestViewIsPure(t *testing.T) {
	d := start(t, 120)
	selectPath(t, d, "README.md")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	s := d.State()
	before := *s
	a := View(s, flatte.RenderContext{Width: 120})
	b := View(s, flatte.RenderContext{Width: 120})
	if !reflect.DeepEqual(a, b) {
		t.Fatal("View is not deterministic")
	}
	if !reflect.DeepEqual(before, *s) {
		t.Fatal("View mutated state")
	}
}

func TestTinyFramesDoNotPanic(t *testing.T) {
	d := start(t, 120)
	for _, size := range [][2]int{{0, 0}, {1, 1}, {5, 2}, {20, 3}, {200, 4}} {
		d.Send(flatte.ResizeEvent{Width: size[0], Height: size[1]})
		_ = View(d.State(), flatte.RenderContext{Width: size[0]})
	}
}

func TestExpandTabs(t *testing.T) {
	got := expandTabs([]string{"\tx", "ab\tc", "none", "a\t\tb"})
	want := []string{"    x", "ab  c", "none", "a       b"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expandTabs = %q, want %q", got, want)
	}
}

func TestBaseName(t *testing.T) {
	for in, want := range map[string]string{"/a/b": "b", "/a/b/": "b", "b": "b", "/": "/", `C:\x\y`: "y"} {
		if got := baseName(in); got != want {
			t.Fatalf("baseName(%q) = %q, want %q", in, got, want)
		}
	}
}
