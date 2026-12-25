package app

import (
	"strconv"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/config"
)

const treeCols = 22 // the tree pane's columns at the test width

func TestSingleClickPreviewsDoubleClickKeeps(t *testing.T) {
	t.Parallel()
	d := flatest.Start(App(testState(t, copyFixture(t))), 120)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()

	clickText(t, d, "long.txt", 0, treeCols, flatte.MouseLeft, 1)
	if got := tabPaths(s); got != "(long.txt)" || s.currentFile().path != "long.txt" {
		t.Fatalf("single click: tabs %q file %q", got, s.currentFile().path)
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
	if s.currentFile().path != "README.md" || s.focused() != PaneEditor {
		t.Fatalf("tab click showed %q focus %v", s.currentFile().path, s.focused())
	}
}

func TestTabKeysStepAndClose(t *testing.T) {
	t.Parallel()
	d := flatest.Start(App(testState(t, copyFixture(t))), 120)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	for _, p := range []string{"long.txt", "README.md", ".gitignore"} {
		s.focus.Select(int(PaneTree))
		selectPath(t, d, p)
		d.Send(key(flatte.KeyEnter))
		d.Settle()
	}
	if got := tabPaths(s); got != "long.txt README.md .gitignore" || s.currentFile().path != ".gitignore" {
		t.Fatalf("Enter opened %q, showing %q", got, s.currentFile().path)
	}
	d.Send(cmdKey(']', flatte.ModShift))
	d.Settle()
	if s.currentFile().path != "long.txt" {
		t.Fatalf("⇧⌘] wrapped to %q", s.currentFile().path)
	}
	d.Send(flatte.KeyEvent{Key: flatte.KeyTab, Mod: flatte.ModCtrl | flatte.ModShift})
	d.Settle()
	if s.currentFile().path != ".gitignore" {
		t.Fatalf("Ctrl+Shift+Tab went to %q", s.currentFile().path)
	}
	d.Send(cmdKey('w'))
	d.Settle()
	if got := tabPaths(s); got != "long.txt README.md" || s.currentFile().path != "README.md" {
		t.Fatalf("⌘W: tabs %q showing %q", got, s.currentFile().path)
	}
	d.Send(menuEvent(mCloseTab))
	d.Send(menuEvent(mCloseTab))
	d.Settle()
	if len(s.activeTabs()) != 0 || s.currentFile().path != "" || !strings.Contains(frameText(d.Frame()), "No file open") {
		t.Fatalf("closing every tab: %q file %q", tabPaths(s), s.currentFile().path)
	}
}

func TestClosingAnUnsavedTabAsks(t *testing.T) {
	t.Parallel()
	d, root := editing(t, "long.txt")
	s := d.State()
	typeText(d, "x")
	d.Send(cmdKey('w'))
	dlg, ok := d.Dialog()
	if !ok || dlg.Alert == nil || !strings.Contains(dlg.Alert.Title, "long.txt") {
		t.Fatalf("no save alert: %+v", dlg)
	}
	d.Answer(flatte.DialogResult{Button: closeCancel})
	if len(s.activeTabs()) != 1 || !s.currentFile().doc.Dirty() {
		t.Fatal("Cancel closed the tab")
	}
	d.Send(cmdKey('w'))
	d.Answer(flatte.DialogResult{Button: closeSave})
	d.Settle()
	if len(s.activeTabs()) != 0 {
		t.Fatalf("Save did not close the tab once saved: %q", tabPaths(s))
	}
	if b := readFile(t, root, "long.txt"); !strings.HasPrefix(b, "x") {
		t.Fatalf("not saved: %q", b[:10])
	}
}

func TestClosingAnUnsavedTabDiscarding(t *testing.T) {
	t.Parallel()
	d, root := editing(t, "long.txt")
	s := d.State()
	typeText(d, "x")
	d.Send(cmdKey('w'))
	d.Answer(flatte.DialogResult{Button: closeDiscard})
	d.Settle()
	if len(s.activeTabs()) != 0 || len(s.files) != 0 {
		t.Fatalf("Don't Save left tabs %q files %d", tabPaths(s), len(s.files))
	}
	if b := readFile(t, root, "long.txt"); strings.HasPrefix(b, "x") {
		t.Fatal("discarded changes were written")
	}
}

// ⌘W in the terminal closes the terminal, not the tab (it arrives as the
// menu's shortcut in a window).
func TestCloseTabMenuInTheTerminalClosesIt(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	s := d.State()
	s.terms.list = append(s.terms.list, fakeTerminal(t))
	s.terms.open = true
	s.focus.Select(int(PaneTerminal))
	d.Send(menuEvent(mCloseTab))
	if len(s.terms.list) != 0 || len(s.activeTabs()) != 1 {
		t.Fatalf("terminals %d tabs %d", len(s.terms.list), len(s.activeTabs()))
	}
}

// Files with one name are told apart by the nearest folder that differs, at
// the name's start, where a narrow tab is cut last.
func TestSameNamesSayTheFolderThatDiffers(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ paths, want string }{
		{"a/main.go b/main.go x.go", "a/main.go b/main.go x.go"},
		{"v/login/index.vue v/register/index.vue v/login/code.vue", "login/index.vue register/index.vue code.vue"},
		{"api/src/index.ts web/src/index.ts", "api/…/index.ts web/…/index.ts"},
		{"index.ts src/index.ts", "index.ts src/index.ts"},
		{"src/index.ts web/src/index.ts", "src/index.ts web/…/index.ts"},
		{"x/a/i.go x/b/i.go y/a/i.go", "x/a/i.go b/i.go y/…/i.go"},
		{"x/a/i.go x/b/i.go y/a/i.go y/b/i.go", "x/a/i.go x/b/i.go y/a/i.go y/b/i.go"},
		{"/lib/a/x.go /lib/b/x.go", "a/x.go b/x.go"},
	} {
		if got := strings.Join(distinctNames(strings.Fields(tc.paths)), " "); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.paths, got, tc.want)
		}
	}
}

// Every pane's tabs count, and a page is told apart by its file.
func TestTabsWithOneNameSayTheirFolder(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.setActiveTabs([]paneTab{{path: "v/login/index.vue"}, {path: "x.go"}, {path: diffTab(diffKey("v/home/index.vue", stagedRev))}})
	s.panes = append(s.panes, paneState{viewID: 99, tabs: []paneTab{{path: "v/register/index.vue"}}})
	for path, want := range map[string]string{
		"v/login/index.vue": "login/index.vue", "v/register/index.vue": "register/index.vue", "x.go": "x.go",
		diffTab(diffKey("v/home/index.vue", stagedRev)): "home/index.vue (staged)", historyPrefix + "v/about/index.vue": "History · about/index.vue",
	} {
		if got := s.tabName(path); got != want {
			t.Errorf("%s is %q, want %q", path, got, want)
		}
	}
}

// A tab too narrow for its name keeps the folder that differs.
func TestNarrowTabsKeepTheFolderThatDiffers(t *testing.T) {
	t.Parallel()
	files := map[string]string{}
	var paths []string
	for _, dir := range []string{"login", "register", "home", "about", "user", "role"} {
		files["src/"+dir+"/index.vue"] = "x\n"
		paths = append(paths, "src/"+dir+"/index.vue")
	}
	d, fx := launchFx(t, restoreRoot(t, files))
	d.Resize(190, 30)
	for _, p := range paths {
		d.State().openTab(p, true, fx)
	}
	d.Settle()
	strip := strings.Split(frameText(d.Frame()), "\n")[1]
	for _, dir := range []string{"login/", "register/", "home/", "about/", "user/", "role/"} {
		if !strings.Contains(strip, dir) {
			t.Errorf("no %s in %q", dir, strip)
		}
	}
}

func menuEvent(id string) flatte.MenuEvent { return flatte.MenuEvent{ID: id} }

// Tabs fit against the host's measured text and the width of kit.Tabs itself.
func TestTabsFitByTerminalDisplayWidth(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		label   func(int) string
		tabs    int
		crowded bool
	}{
		{"CJK", func(i int) string { return strings.Repeat("界", 10) + strconv.Itoa(i) }, 4, true},
		{"emoji", func(i int) string { return strings.Repeat("😀", 10) + strconv.Itoa(i) }, 4, true},
		{"combining marks", func(i int) string { return strings.Repeat("e\u0301", 8) + strconv.Itoa(i) }, 4, false},
		{"many tabs", func(i int) string { return "file-" + strconv.Itoa(i) + ".go" }, 24, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := testState(t, t.TempDir())
			tabs := make([]paneTab, tc.tabs)
			for i := range tabs {
				tabs[i].path = tc.label(i)
			}
			s.setActiveTabs(tabs)

			c := layout.Compose(s.tabStrip(false), 80, 1)
			_, gotCrowded := c.Rects[idTabs+".fill"]
			if gotCrowded != tc.crowded {
				t.Fatalf("fill branch = %v, want %v; frame %q", gotCrowded, tc.crowded, c.Frame)
			}
			if tc.name == "CJK" && !strings.Contains(c.Frame, "…") {
				t.Fatalf("long CJK labels were not truncated: %q", c.Frame)
			}
		})
	}
}

func TestTabsFitByGraphicalTextMetrics(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	var tabs []paneTab
	for i := range 4 {
		tabs = append(tabs, paneTab{path: strings.Repeat("W", 8) + strconv.Itoa(i)})
	}
	s.setActiveTabs(tabs)

	measure := func(perW float64) layout.Metrics {
		m := windowMetrics
		m.MeasureText = func(text string, _ layout.TextStyle, _ float64) (float64, float64) {
			w := 0.0
			for _, r := range text {
				if r == 'W' {
					w += perW
				} else {
					w += m.Column
				}
			}
			return w, m.Line
		}
		return m
	}
	compose := func(m layout.Metrics) layout.Scene {
		return layout.LayoutScene(s.tabStrip(true), 80*m.Column, m.Line, m)
	}
	mono := compose(measure(windowMetrics.Column))
	if _, crowded := mono.Rects[idTabs+".fill"]; crowded {
		t.Fatal("monospace text unexpectedly needs filled tabs")
	}
	proportional := compose(measure(windowMetrics.Column * 1.8))
	if _, crowded := proportional.Rects[idTabs+".fill"]; !crowded {
		t.Fatal("wide GUI text did not select filled tabs")
	}
}

// The shown file's folder takes what the tabs leave of the strip, in the
// frame they are drawn in: never their room, and nothing when that is too
// little to read.
func TestTheFolderTakesWhatTheTabsLeave(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	dir := "some/long/folder"
	s.setCurrentFile(fileAt(dir + "/a.go"))
	s.setActiveTabs([]paneTab{{path: dir + "/a.go"}, {path: dir + "/b.go"}})
	if c := layout.Compose(s.tabStrip(true), 80, 1); strings.Contains(c.Frame, "some") {
		t.Errorf("a window's strip has the folder (the breadcrumbs have it): %q", c.Frame)
	}
	if s.statusPath() != nil {
		t.Error("the status bar repeats the breadcrumbs")
	}
	s.settings.cfg.Editor.Breadcrumbs = config.BreadcrumbsOff
	if path, ok := s.statusPath().(layout.Label); !ok || path.Text != "some/long/folder/a.go" || path.KeepEnd != len("a.go") {
		t.Errorf("status bar path: %+v", s.statusPath())
	}
	for _, g := range []bool{false} {
		wide := layout.Compose(s.tabStrip(g), 80, 1)
		if !strings.Contains(wide.Frame, "some › long › folder") {
			t.Errorf("window %v: no folder on a wide strip: %q", g, wide.Frame)
		}
		last := wide.Rects[tabPrefix+"1"]
		for w := 80; w > 0; w-- {
			c := layout.Compose(s.tabStrip(g), w, 1)
			view := c.Rects[s.id(idTabs)+".view"]
			shown := strings.Contains(c.Frame, "some")
			if _, filled := c.Rects[idTabsFill]; filled {
				if shown {
					t.Fatalf("window %v, %d columns: folder shown after tabs needed the strip", g, w)
				}
				break
			}
			if view.W == 0 { // a fitted unfilled kit.Tabs row does not need a scroller
				view = c.Rects[idTabs]
			}
			if tab := c.Rects[tabPrefix+"1"]; tab != last || shown && tab.X+tab.W > view.X+view.W {
				t.Fatalf("window %v, %d columns: the folder took the last tab's room: tab %+v (was %+v), view %+v", g, w, tab, last, view)
			}
			if shown && c.Rects[tabPrefix+"1"].X+c.Rects[tabPrefix+"1"].W+10 > w {
				t.Fatalf("window %v, %d columns: the folder in less than ten columns: %q", g, w, c.Frame)
			}
		}
	}
}

// TestTabKeepsItsScroll: each tab shows its file where it was left, and
// a tab shown for the first time in a pane shows its caret.
func TestTabKeepsItsScroll(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": numbered(60, nil), "b.txt": numbered(60, nil)})
	d := launch(t, root)
	s := d.State()
	openAll(t, d, "a.txt", "b.txt")
	showTab := func(i int) {
		t.Helper()
		r, ok := tabRectAt(s, s.pane, i)
		if !ok {
			t.Fatalf("no tab %d", i)
		}
		clickXY(d, r.X+1, r.Y)
	}
	showTab(0)
	for range 3 {
		d.Send(key(flatte.KeyPageDown))
		d.Settle()
	}
	aTop, aLine := s.currentFile().scroll, s.currentFile().doc.Cursor().Line
	if aTop == 0 {
		t.Fatal("PageDown did not scroll")
	}
	showTab(1)
	if f := s.currentFile(); f.path != "b.txt" || f.scroll != 0 {
		t.Fatalf("b.txt (%q) shown from line %d: its caret on line %d is off screen", f.path, f.scroll, f.doc.Cursor().Line)
	}
	showTab(0)
	if f := s.currentFile(); f.path != "a.txt" || f.scroll != aTop || f.doc.Cursor().Line != aLine {
		t.Fatalf("back on a.txt: %q from line %d, caret %d; want line %d, caret %d", f.path, f.scroll, f.doc.Cursor().Line, aTop, aLine)
	}
}

// TestSaveAndCloseLandingInAnotherPaneDisarms: a tab's "Save" before
// closing that lands while another pane is active leaves the tab open, and
// the next save of the file does not close it.
func TestSaveAndCloseLandingInAnotherPaneDisarms(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
	d := launch(t, root)
	s := d.State()
	openAll(t, d, "a.txt")
	d.Send(flatte.MenuEvent{ID: mSplit})
	d.Settle()
	openAll(t, d, "b.txt")
	s.closeTab("a.txt", flatte.Effects[State]{}) // pane 1: b.txt; pane 0: a.txt
	if len(s.panes) != 2 || tabPaths(s) != "b.txt" {
		t.Fatalf("pane 1 has %q", tabPaths(s))
	}
	s.activatePane(0)
	typeText(d, "!")
	d.Send(flatte.MenuEvent{ID: mCloseTab})
	d.Answer(flatte.DialogResult{Button: closeSave}) // the save starts, slowly
	s.activatePane(1)                                // the user moves on before it lands
	d.Settle()
	if len(s.panes) != 2 || s.panes[0].shownPath() != "a.txt" || s.files["a.txt"].doc.Dirty() {
		t.Fatalf("the save closed a tab in a pane not active, or did not land: %d panes", len(s.panes))
	}
	s.activatePane(0)
	typeText(d, "?")
	d.Send(cmdChord('s'))
	d.Settle()
	if len(s.panes) != 2 || s.panes[0].shownPath() != "a.txt" {
		t.Fatalf("a later save closed a.txt's tab and its pane: %d panes", len(s.panes))
	}
}

// TestOpeningAnotherFileWhileOneLoadsLoadsBoth: opening b.txt while a.txt
// still loads (a slow volume, a large file) does not leave a.txt's tab
// loading for ever.
func TestOpeningAnotherFileWhileOneLoadsLoadsBoth(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
	d := launch(t, root)
	s := d.State()
	for _, p := range []string{"a.txt", "b.txt"} { // no settling between: a.txt is still loading
		s.focus.Select(int(PaneTree))
		selectPath(t, d, p)
		d.Send(key(flatte.KeyEnter))
	}
	d.Settle()
	if tabPaths(s) != "a.txt b.txt" {
		t.Fatalf("tabs %q", tabPaths(s))
	}
	if f := s.files["a.txt"]; f == nil || !f.ready() {
		t.Fatalf("a.txt is still loading: %+v", f)
	}
	clickText(t, d, "a.txt", treeCols, 200, flatte.MouseLeft, 1)
	if strings.Contains(frameText(d.Frame()), "Loading") {
		t.Fatalf("a.txt's tab shows Loading:\n%s", frameText(d.Frame()))
	}
}

// A terminal's tab shows its number: with a prompt before it in a
// terminal, where no icon says it is a terminal; alone in a window, whose
// terminal icon says so already.
func TestTerminalTabNumberPromptOnlyWithoutIcon(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	p := addFakeTerminal(s, fakeTerminal(t))
	s.terms.open = true // its tab shows
	labels := func(g bool) string {
		strip := s.paneView(p).tabStripLayout(g, nil)
		if !g {
			frame, _ := layout.SolveAndCompose(strip, 60, 1)
			return frame
		}
		m := layout.Metrics{Column: 8, Line: 16, Step: 6, DefaultPadding: true}
		var b strings.Builder
		for _, op := range layout.LayoutScene(strip, 600, 40, m).Ops {
			if t, ok := op.(layout.TextOp); ok {
				b.WriteString(t.Text + "|")
			}
		}
		return b.String()
	}
	if got := labels(false); !strings.Contains(got, "›1") {
		t.Fatalf("terminal: %q", got)
	}
	if got := labels(true); strings.Contains(got, "›1") || !strings.Contains(got, "1|") {
		t.Fatalf("window: %q", got)
	}
}
