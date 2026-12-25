package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"
)

// The terminal's bottom line keeps its parts apart at every width, with whole
// hints only, and a file's path shows once.
func TestTheTerminalsBarsHaveRoom(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"src/store/auth/index.ts": "export const a = 1\n"})
	d := launch(t, root)
	s := d.State()
	s.openTab("src/store/auth/index.ts", true, firstFx(s))
	d.Settle()
	for width := 60; width <= 170; width += 5 {
		d.Resize(width, 24)
		lines := strings.Split(strings.TrimRight(frameText(d.Frame()), "\n"), "\n")
		last := strings.TrimSpace(lines[len(lines)-1])
		parts := strings.FieldsFunc(strings.ReplaceAll(last, "   ", "\x00"), func(r rune) bool { return r == 0 })
		for i, want := range []string{"Ln 1, Col 1", "TypeScript", "Tabs", "⌃P go to file", "Esc: files", "⌃S save", "⌥D changes", "F6 language"} {
			if i < len(parts) && strings.TrimSpace(parts[i]) != want {
				t.Errorf("at %d the bottom line is %q", width, last)
				break
			}
		}
		if n := strings.Count(strings.Join(lines, "\n"), "store › auth"); n > 1 {
			t.Errorf("at %d the path shows %d times", width, n)
		}
		if strings.Contains(lines[0], "…⌃") {
			t.Errorf("at %d the search field runs together: %q", width, lines[0])
		}
	}
	s.openQuick()
	d.Settle()
	d.Resize(140, 40)
	frame := frameText(d.Frame())
	for _, chord := range []string{"⌃G", "⌃E", "⌃⌥←"} {
		if !strings.Contains(frame, chord) {
			t.Errorf("the launcher has no %s:\n%s", chord, frame)
		}
	}
}

// The shown tab stays in view when the strip loses room: the window made
// narrower, a pane opened, a split.
func TestTheShownTabStaysInView(t *testing.T) {
	t.Parallel()
	files := map[string]string{}
	names := []string{"first-component.vue", "second-component.vue", "third-component.vue", "fourth-component.vue", "fifth-component.vue", "sixth-component.vue"}
	for _, name := range names {
		files[name] = "<template />\n"
	}
	d := launch(t, restoreRoot(t, files))
	d.Resize(190, 40)
	s := d.State()
	for _, name := range names {
		s.openTab(name, true, firstFx(s))
		d.Settle()
	}
	inView := func(when string) {
		t.Helper()
		d.Settle()
		rects := onScreen(d)
		tab, view := rects[tabPrefix+"5"], rects[idTabs+".view"]
		if tab.W == 0 || view.W == 0 || tab.X < view.X || tab.X+tab.W > view.X+view.W {
			t.Errorf("%s: the shown tab is at %+v in %+v", when, tab, view)
		}
	}
	inView("at first")
	for _, w := range []int{150, 120, 100, 130, 90} {
		d.Resize(w, 40)
		inView("resized")
	}
	d.Resize(120, 40)
	s.setTool(toolOutline, true)
	inView("with the Outline")
	// Scrolled away by hand it stays away, while the room stays the same.
	d.Resize(110, 40)
	d.Settle()
	view := onScreen(d)[idTabs+".view"]
	for range 20 {
		d.Send(flatte.MouseEvent{X: view.X + 2, Y: view.Y, Button: flatte.MouseWheelUp, Action: flatte.MousePress, Target: idTabs + ".view"})
	}
	if s.activePane().tabScroll.off != 0 {
		t.Errorf("the wheel leaves the strip at %d", s.activePane().tabScroll.off)
	}
}

// The file shown in Files has its folder in sight: pinned, or above it.
func TestTheRevealedFileHasItsFolderInSight(t *testing.T) {
	t.Parallel()
	files := map[string]string{}
	for _, dir := range []string{"about", "banner", "content", "footer", "header", "logo", "menu", "search", "sider", "tab"} {
		files["src/layouts/modules/"+dir+"/index.vue"] = "<template />\n"
		files["src/store/"+dir+"/index.ts"] = "\n"
		files["src/store/"+dir+"/shared.ts"] = "\n"
	}
	d := launch(t, restoreRoot(t, files))
	s := d.State()
	for _, height := range []int{14, 18, 25} {
		d.Resize(150, height)
		for _, dir := range []string{"tab", "logo", "about", "search", "banner", "sider", "footer"} {
			for _, name := range []string{"src/store/" + dir + "/index.ts", "src/layouts/modules/" + dir + "/index.vue", "src/store/" + dir + "/shared.ts"} {
				s.openTab(name, false, firstFx(s))
				d.Settle()
				d.Frame()
				tree := s.filesTree()
				at, _ := tree.IndexOf(name)
				folder, _ := tree.IndexOf(parentPath(name))
				pins := tree.Pinned()
				top := tree.Offset() + len(pins)
				if at < top || at >= tree.Offset()+s.treeRows {
					t.Fatalf("%d high: %s, row %d, is not in %d…%d", height, name, at, top, tree.Offset()+s.treeRows)
				}
				if folder < top && !slices.ContainsFunc(pins, func(r flatui.TreeRow) bool { return r.ID == parentPath(name) }) {
					t.Errorf("%d high: the folder of %s is out of sight:\n%s", height, name, frameText(d.Frame()))
				}
			}
		}
	}
}
