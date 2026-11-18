package app

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/term"
)

// clickText presses (clicks times, then releases) on the nth (from 0)
// occurrence of text in the frame, at its first cell, within columns
// [minX, maxX).
func clickText(t *testing.T, d *flatest.Driver[State], text string, minX, maxX int, button flatte.MouseButton, clicks int) {
	t.Helper()
	for y, line := range strings.Split(frameText(d.Frame()), "\n") {
		for from := 0; ; {
			i := strings.Index(line[from:], text)
			if i < 0 {
				break
			}
			x := utf8.RuneCountInString(line[:from+i])
			from += i + len(text)
			if x < minX || x >= maxX {
				continue
			}
			for c := 1; c <= clicks; c++ {
				d.Send(flatte.MouseEvent{X: x, Y: y, Button: button, Action: flatte.MousePress, Clicks: c})
				d.Send(flatte.MouseEvent{X: x, Y: y, Button: button, Action: flatte.MouseRelease})
			}
			d.Settle()
			return
		}
	}
	t.Fatalf("%q not in columns %d–%d of:\n%s", text, minX, maxX, frameText(d.Frame()))
}

// tabPaths lists the tabs, a preview's path in parentheses.
func tabPaths(s *State) string {
	var out []string
	for _, tb := range s.tabs {
		if tb.preview {
			out = append(out, "("+tb.path+")")
		} else {
			out = append(out, tb.path)
		}
	}
	return strings.Join(out, " ")
}

const treeCols = 22 // the tree pane's columns at the test width

func TestSingleClickPreviewsDoubleClickKeeps(t *testing.T) {
	d := flatest.Start(App(New(copyFixture(t))), 120)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()

	clickText(t, d, "long.txt", 0, treeCols, flatte.MouseLeft, 1)
	if got := tabPaths(s); got != "(long.txt)" || s.file.path != "long.txt" {
		t.Fatalf("single click: tabs %q file %q", got, s.file.path)
	}
	clickText(t, d, "README.md", 0, treeCols, flatte.MouseLeft, 1)
	if got := tabPaths(s); got != "(README.md)" {
		t.Fatalf("a second preview did not replace the first: %q", got)
	}
	if _, ok := s.files["long.txt"]; ok {
		t.Fatal("the replaced preview's buffer was kept")
	}
	clickText(t, d, "README.md", 0, treeCols, flatte.MouseLeft, 2)
	clickText(t, d, "long.txt", 0, treeCols, flatte.MouseLeft, 1)
	if got := tabPaths(s); got != "README.md (long.txt)" {
		t.Fatalf("double click did not keep the tab: %q", got)
	}
	// Editing a preview keeps it.
	s.focus.Select(int(PaneEditor))
	typeText(d, "x")
	if got := tabPaths(s); got != "README.md long.txt" {
		t.Fatalf("an edited preview is still a preview: %q", got)
	}
	frame := frameText(d.Frame())
	if !strings.Contains(frame, "README.md ✕") || !strings.Contains(frame, "long.txt ●") {
		t.Fatalf("tab strip:\n%s", frame)
	}
	// Clicking a tab shows its file.
	clickText(t, d, "README.md", treeCols, 200, flatte.MouseLeft, 1)
	if s.file.path != "README.md" || s.focused() != PaneEditor {
		t.Fatalf("tab click showed %q focus %v", s.file.path, s.focused())
	}
}

func TestTabKeysStepAndClose(t *testing.T) {
	d := flatest.Start(App(New(copyFixture(t))), 120)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	for _, p := range []string{"long.txt", "README.md", ".gitignore"} {
		s.focus.Select(int(PaneTree))
		selectPath(t, d, p)
		d.Send(key(flatte.KeyEnter))
		d.Settle()
	}
	if got := tabPaths(s); got != "long.txt README.md .gitignore" || s.file.path != ".gitignore" {
		t.Fatalf("Enter opened %q, showing %q", got, s.file.path)
	}
	d.Send(cmdKey(']', flatte.ModShift))
	d.Settle()
	if s.file.path != "long.txt" {
		t.Fatalf("⇧⌘] wrapped to %q", s.file.path)
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyTab, Mod: flatte.ModCtrl | flatte.ModShift})
	d.Settle()
	if s.file.path != ".gitignore" {
		t.Fatalf("Ctrl+Shift+Tab went to %q", s.file.path)
	}
	d.Send(cmdKey('w'))
	d.Settle()
	if got := tabPaths(s); got != "long.txt README.md" || s.file.path != "README.md" {
		t.Fatalf("⌘W: tabs %q showing %q", got, s.file.path)
	}
	d.Send(menuEvent(mCloseTab))
	d.Send(menuEvent(mCloseTab))
	d.Settle()
	if len(s.tabs) != 0 || s.file.path != "" || !strings.Contains(frameText(d.Frame()), "No file open") {
		t.Fatalf("closing every tab: %q file %q", tabPaths(s), s.file.path)
	}
}

func TestClosingAnUnsavedTabAsks(t *testing.T) {
	d, root := editing(t, "long.txt")
	s := d.State()
	typeText(d, "x")
	d.Send(cmdKey('w'))
	dlg, ok := d.Dialog()
	if !ok || dlg.Alert == nil || !strings.Contains(dlg.Alert.Title, "long.txt") {
		t.Fatalf("no save alert: %+v", dlg)
	}
	d.Answer(flatte.DialogResult{Button: closeCancel})
	if len(s.tabs) != 1 || !s.file.doc.Dirty() {
		t.Fatal("Cancel closed the tab")
	}
	d.Send(cmdKey('w'))
	d.Answer(flatte.DialogResult{Button: closeSave})
	d.Settle()
	if len(s.tabs) != 0 {
		t.Fatalf("Save did not close the tab once saved: %q", tabPaths(s))
	}
	if b := readFile(t, root, "long.txt"); !strings.HasPrefix(b, "x") {
		t.Fatalf("not saved: %q", b[:10])
	}
}

func TestClosingAnUnsavedTabDiscarding(t *testing.T) {
	d, root := editing(t, "long.txt")
	s := d.State()
	typeText(d, "x")
	d.Send(cmdKey('w'))
	d.Answer(flatte.DialogResult{Button: closeDiscard})
	d.Settle()
	if len(s.tabs) != 0 || len(s.files) != 0 {
		t.Fatalf("Don't Save left tabs %q files %d", tabPaths(s), len(s.files))
	}
	if b := readFile(t, root, "long.txt"); strings.HasPrefix(b, "x") {
		t.Fatal("discarded changes were written")
	}
}

// ⌘W in the terminal closes the terminal, not the tab (it arrives as the
// menu's shortcut in a window).
func TestCloseTabMenuInTheTerminalClosesIt(t *testing.T) {
	d, _ := editing(t, "long.txt")
	s := d.State()
	s.terms.list = append(s.terms.list, fakeTerminal(t))
	s.terms.open = true
	s.focus.Select(int(PaneTerminal))
	d.Send(menuEvent(mCloseTab))
	if len(s.terms.list) != 0 || len(s.tabs) != 1 {
		t.Fatalf("terminals %d tabs %d", len(s.terms.list), len(s.tabs))
	}
}

func TestSameNameTabsShowTheirFolder(t *testing.T) {
	s := New(t.TempDir())
	s.tabs = []editorTab{{path: "a/main.go"}, {path: "b/main.go"}, {path: "x.go"}}
	if got := s.tabName("a/main.go"); got != "main.go · a" {
		t.Fatalf("tabName = %q", got)
	}
	if got := s.tabName("x.go"); got != "x.go" {
		t.Fatalf("tabName = %q", got)
	}
}

// copyFixture is a writable copy of the test project.
func copyFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(fixture)); err != nil {
		t.Fatal(err)
	}
	return root
}

func readFile(t *testing.T, root, path string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func menuEvent(id string) flatte.MenuEvent { return flatte.MenuEvent{ID: id} }

// fakeTerminal is a terminal with a screen and no process.
func fakeTerminal(t *testing.T) *terminal {
	t.Helper()
	return &terminal{screen: term.NewScreen(80, 10, term.NewQueue())}
}

// Many tabs share the strip: names are capped so all of them fit.
func TestTabsShareTheStrip(t *testing.T) {
	s := New(t.TempDir())
	s.editorBody.W = 80
	s.tabs = []editorTab{{path: "a.go"}, {path: "b.go"}}
	if w := s.tabNameWidth(); w != 0 {
		t.Fatalf("two short tabs capped to %d", w)
	}
	for i := range 2 {
		s.tabs = append(s.tabs, editorTab{path: strings.Repeat("x", 30) + strconv.Itoa(i) + ".go"})
	}
	// Four tabs in 78 usable cells: each name gets 78/4 less the overhead,
	// and then they all fit.
	if w := s.tabNameWidth(); w != 78/4-tabOverhead || 4*(w+tabOverhead) > 78 {
		t.Fatalf("cap %d for 4 tabs", w)
	}
	for i := range 20 {
		s.tabs = append(s.tabs, editorTab{path: strings.Repeat("y", 10) + strconv.Itoa(i) + ".go"})
	}
	if w := s.tabNameWidth(); w != 6 {
		t.Fatalf("too many tabs: cap %d, want the 6-cell minimum", w)
	}
}
