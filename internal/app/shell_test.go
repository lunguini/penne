package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"

	"github.com/lunguini/penne/internal/restore"
)

// launchShell runs Penne with a window per workspace, its first window
// at root.
func launchShell(t *testing.T, root string, options ...testOption) (*flatest.Driver[Shell], *Shell) {
	t.Helper()
	sh := NewShell(testState(t, root, options...))
	d := flatest.Start(ShellApp(sh), 160)
	t.Cleanup(d.Close)
	d.Settle()
	return d, sh
}

// shellWindows is the windows as the host is told of them.
func shellWindows(sh *Shell) []flatte.Window { return sh.declare() }

// openFolderIn answers File ▸ Open Folder in the key window with dir.
func openFolderIn(t *testing.T, d *flatest.Driver[Shell], dir string) {
	t.Helper()
	d.Send(cmdKey('o', flatte.ModShift))
	dlg, ok := d.Dialog()
	if !ok || dlg.Open == nil || !dlg.Open.Folders {
		t.Fatalf("no Open Folder dialog: %+v", dlg)
	}
	d.Answer(flatte.DialogResult{Paths: []string{dir}})
	d.Settle()
}

// openIn opens a workspace file as a tab of window w and lets it load.
func openIn(t *testing.T, d *flatest.Driver[Shell], w *shellWindow, name string) {
	t.Helper()
	w.s.openTab(name, true, w.fx)
	d.Settle()
	waitForShell(t, d, name+" to load", func(*Shell) bool { return w.s.currentFile().ready() && w.s.currentFile().path == name })
}

// shownFrame is workspace w's frame, once its window shows it.
func shownFrame(d *flatest.Driver[Shell], w *shellWindow) (flatte.Frame, bool) {
	focusWindow(d, w)
	if n := d.State().nativeOf(w); n.id != "" {
		return d.WindowFrame(n.id)
	}
	return d.Frame(), true
}

// pressTab clicks workspace w's tab, or its close action (prefix), with the
// pointer where the header last drew it.
func pressTab(d *flatest.Driver[Shell], w *shellWindow, prefix string, button flatte.MouseButton) {
	sh := d.State()
	n := sh.nativeOf(w)
	at := func(id string) (x, y int) {
		r, ok := sh.windows[n.shown].s.rects[id]
		if !ok {
			panic("no " + id + " in the header")
		}
		return r.X, r.Y
	}
	x, y := at(workTabPrefix + w.id)
	d.Send(flatte.MouseEvent{X: x, Y: y, Action: flatte.MouseMotion}) // the close action shows under the pointer
	x, y = at(prefix + w.id)
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: button, Action: flatte.MousePress})
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: button, Action: flatte.MouseRelease})
}

// closeWindow closes workspace w as the user does: its tab's close action,
// or the close button of a window it has for itself.
func closeWindow(d *flatest.Driver[Shell], w *shellWindow) {
	n := d.State().nativeOf(w)
	if len(n.spaces) == 1 {
		d.Send(flatte.WindowEvent{Window: n.id, Kind: flatte.WindowCloseRequest})
		return
	}
	pressTab(d, w, workTabClose, flatte.MouseLeft)
}

func waitForShell(t *testing.T, d *flatest.Driver[Shell], what string, cond func(*Shell) bool) {
	t.Helper()
	for range 5000 {
		if cond(d.State()) {
			return
		}
		d.Settle()
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestShellOpenFolderOpensANewTab(t *testing.T) {
	t.Parallel()
	a, b := copyFixture(t), copyFixture(t)
	d, sh := launchShell(t, a)
	openFolderIn(t, d, b)

	if ws := shellWindows(sh); len(ws) != 1 || ws[0].TabGroup != "" {
		t.Fatalf("windows %+v, want the first alone, with no tabs of the system's", ws)
	}
	if ids := sh.order(); len(ids) != 2 || !slices.Equal(sh.natives[0].spaces, ids) {
		t.Fatalf("the folder did not open as a tab of the first window: %v", ids)
	}
	first, second := sh.windows[""], sh.windows[sh.order()[1]]
	if first.s.rootAbs() != a || second.s.rootAbs() != b || sh.key != second.id || sh.natives[0].shown != second.id {
		t.Fatalf("roots %q %q key %q", first.s.rootAbs(), second.s.rootAbs(), sh.key)
	}
	// Panes are each window's own.
	openIn(t, d, second, "README.md")
	if len(first.s.panes[0].tabs) != 0 || len(second.s.panes[0].tabs) != 1 {
		t.Fatalf("tabs: first %d, second %d", len(first.s.panes[0].tabs), len(second.s.panes[0].tabs))
	}
	if frame, ok := shownFrame(d, second); !ok || !strings.Contains(frameText(frame), "README") {
		t.Fatalf("the second window does not draw its own tabs:\n%s", frameText(frame))
	}
	if ws := shellWindows(sh); ws[0].File != filepath.Join(b, "README.md") {
		t.Fatalf("proxy file %q", ws[0].File)
	}
	if hint := first.s.switcherHint(); !strings.Contains(hint, "new tab") {
		t.Fatalf("the switcher says %q", hint)
	}
	// Opening the same folder again goes to its tab.
	focusWindow(d, sh.windows[""])
	if ws := shellWindows(sh); ws[0].File != "" {
		t.Fatalf("the first shows no file, the window has %q", ws[0].File)
	}
	openFolderIn(t, d, b)
	if len(sh.order()) != 2 || sh.key != second.id || sh.natives[0].shown != second.id {
		t.Fatalf("an open workspace opened again: %v key %q", sh.order(), sh.key)
	}
}

func TestShellKeysGoToTheKeyWindow(t *testing.T) {
	t.Parallel()
	a, b := copyFixture(t), copyFixture(t)
	d, sh := launchShell(t, a, stateOff())
	openFolderIn(t, d, b)
	first, second := sh.windows[""], sh.windows[sh.order()[1]]
	openIn(t, d, first, "README.md")
	focusWindow(d, sh.windows[""])
	d.Send(char('x'))
	d.Settle()
	if !first.s.currentFile().doc.Dirty() {
		t.Fatal("a key in the focused window did not reach it")
	}
	if second.s.currentFile().ready() {
		t.Fatal("the other window took the key")
	}
	if ws := shellWindows(sh); !ws[0].Edited || len(second.s.dirtyFiles()) != 0 {
		t.Fatalf("edited dot %v, %d in the other", ws[0].Edited, len(second.s.dirtyFiles()))
	}
}

func TestShellDropsAClosedWindowsWork(t *testing.T) {
	t.Parallel()
	a, b := copyFixture(t), copyFixture(t)
	d, sh := launchShell(t, a)
	openFolderIn(t, d, b)
	w := sh.windows[sh.order()[1]]
	landed := false
	flatte.Go(w.fx, "probe", func(context.Context) (int, error) { return 1, nil },
		func(*State, int, error) { landed = true })
	closeWindow(d, w)
	d.Settle()
	if sh.windows[w.id] != nil || len(shellWindows(sh)) != 1 {
		t.Fatalf("the window did not close: %v", sh.order())
	}
	if landed {
		t.Fatal("work started by a closed window landed in it")
	}
	if w.fx.Ctx().Err() == nil {
		t.Fatal("a closed window's work goes on")
	}
	if sh.key != "" {
		t.Fatalf("key %q after its window closed", sh.key)
	}
}

func TestShellClosingATabWithUnsavedChangesAsks(t *testing.T) {
	t.Parallel()
	a, b := copyFixture(t), copyFixture(t)
	d, sh := launchShell(t, a, stateOff())
	openFolderIn(t, d, b)
	w := sh.windows[sh.order()[1]]
	openIn(t, d, w, "README.md")
	d.Send(char('x'))
	d.Settle()
	closeWindow(d, w)
	dlg, ok := d.Dialog()
	if !ok || dlg.Alert == nil || !strings.Contains(dlg.Alert.Title, "before closing") {
		t.Fatalf("no unsaved alert: %+v", dlg)
	}
	d.Answer(flatte.DialogResult{Button: quitCancel})
	if sh.windows[w.id] == nil {
		t.Fatal("Cancel closed the window")
	}
	closeWindow(d, w)
	d.Answer(flatte.DialogResult{Button: quitDiscard})
	if sh.windows[w.id] != nil || d.Quit() {
		t.Fatalf("Don't Save: window kept %v, quit %v", sh.windows[w.id] != nil, d.Quit())
	}
}

func TestShellQuitAsksAboutABackgroundTab(t *testing.T) {
	t.Parallel()
	a, b := copyFixture(t), copyFixture(t)
	d, sh := launchShell(t, a, stateOff())
	openFolderIn(t, d, b)
	w := sh.windows[sh.order()[1]]
	openIn(t, d, w, "README.md")
	d.Send(char('x'))
	focusWindow(d, sh.windows[""]) // the edited one is behind
	d.Settle()

	d.Send(flatte.QuitRequest{})
	dlg, ok := d.Dialog()
	if !ok || dlg.Alert == nil || !strings.Contains(dlg.Alert.Title, "README.md") || d.Quit() {
		t.Fatalf("quit did not ask about the background tab: %+v quit=%v", dlg, d.Quit())
	}
	if sh.key != w.id {
		t.Fatalf("key %q: the asking window does not come forward", sh.key)
	}
	d.Answer(flatte.DialogResult{Button: quitCancel})
	if d.Quit() || sh.quitting {
		t.Fatal("Cancel quit")
	}
	d.Send(flatte.QuitRequest{})
	d.Answer(flatte.DialogResult{Button: quitDiscard})
	if !d.Quit() {
		t.Fatal("Don't Save did not quit")
	}
}

func TestShellLoneFilesOpenInTheLightEditorsWindow(t *testing.T) {
	t.Parallel()
	a := copyFixture(t)
	d, sh := launchShell(t, a)
	lone := filepath.Join(t.TempDir(), "notes.txt")
	other := filepath.Join(filepath.Dir(lone), "more.txt")
	for _, p := range []string{lone, other} {
		if err := os.WriteFile(p, []byte("hi\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d.Send(flatte.OpenFilesEvent{Paths: []string{lone}})
	d.Settle()
	ws := shellWindows(sh)
	if len(ws) != 2 || sh.shownIn(ws[1].ID) == nil {
		t.Fatalf("windows %+v, want a light editor window of its own", ws)
	}
	light := sh.shownIn(ws[1].ID)
	waitForShell(t, d, "the lone file", func(*Shell) bool { return light.s.currentFile().ready() })
	if !light.s.light || sh.windows[""].s.light || len(sh.windows[""].s.panes[0].tabs) != 0 {
		t.Fatal("the lone file did not open in the light editor's window")
	}
	// Another goes to the same window; a workspace file to its workspace.
	d.Send(flatte.OpenFilesEvent{Paths: []string{other, filepath.Join(a, "README.md")}})
	d.Settle()
	waitForShell(t, d, "the files", func(*Shell) bool { return len(light.s.lightFiles()) == 2 })
	waitForShell(t, d, "README", func(*Shell) bool { return sh.windows[""].s.currentFile().path == "README.md" })
	if len(sh.order()) != 2 {
		t.Fatalf("windows %v", sh.order())
	}
}

func TestShellNewTabShowsThePicker(t *testing.T) {
	t.Parallel()
	d, sh := launchShell(t, copyFixture(t))
	d.Send(cmdKey('t'))
	d.Settle()
	if ws := shellWindows(sh); len(ws) != 1 || len(sh.natives[0].spaces) != 2 {
		t.Fatalf("windows %+v", ws)
	}
	w := newTabWindow(t, sh)
	if _, asked := d.Dialog(); asked {
		t.Fatal("a new tab asked for a folder")
	}
	if s := w.s; !s.onNewTab() || s.onboard.shown {
		t.Fatalf("the new tab is not a picker: noFolder %v newTab %v welcome shown %v", s.noFolder, s.newTab, s.onboard.shown)
	}
	// A folder opened from it opens in it.
	b := copyFixture(t)
	openFolderIn(t, d, b)
	if len(sh.order()) != 2 || w.s.rootAbs() != b {
		t.Fatalf("windows %v", sh.order())
	}
}

func TestShellReopenAndRestore(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	a, b := copyFixture(t), copyFixture(t)
	d, sh := launchShell(t, a, stateAt(dir))
	openFolderIn(t, d, b)
	d.Send(flatte.QuitRequest{})
	if !d.Quit() {
		t.Fatal("did not quit")
	}
	opened := restore.Opened(dir)
	if len(opened) != 2 || opened[0].Root != a || opened[1].Root != b {
		t.Fatalf("opened %+v", opened)
	}

	// The next launch opens them all, the first as the main window.
	next := NewShell(NewIn(opened[0]))
	next.deps = sh.deps
	next.windows[""].s.deps = sh.deps
	next.RestoreOpen()
	d2 := flatest.Start(ShellApp(next), 160)
	t.Cleanup(d2.Close)
	d2.Settle()
	ws := shellWindows(next)
	ids := next.order()
	if len(ws) != 1 || len(ids) != 2 || next.windows[ids[0]].s.rootAbs() != a || next.windows[ids[1]].s.rootAbs() != b || next.natives[0].shown != ids[1] {
		t.Fatalf("restored %+v", ws)
	}

	// Closing every window leaves Penne running; the Dock reopens the last.
	for _, id := range next.order() {
		closeWindow(d2, next.windows[id])
	}
	if len(next.order()) != 0 || d2.Quit() {
		t.Fatalf("windows %v quit %v", next.order(), d2.Quit())
	}
	d2.Send(flatte.WindowEvent{Kind: flatte.WindowReopen})
	d2.Settle()
	if len(next.order()) != 1 || next.windows[next.order()[0]].s.noFolder {
		t.Fatalf("reopen: %v", next.order())
	}
}

// A workspace knows its own window: the shell asks it, and does not look
// through its windows for it, as a frame does several times. A closed one
// has none.
func TestAWorkspaceKnowsItsWindow(t *testing.T) {
	t.Parallel()
	d, sh, ws := openTabs(t, "penne", "vue", "flatte")
	had := sh.windows
	sh.windows = nil // nothing left to look through
	got, none := sh.windowOf(ws[1].s), sh.windowOf(nil)
	sh.windows = had
	if got != ws[1] {
		t.Fatalf("windowOf gave %v, want the workspace's own %v", got, ws[1])
	}
	if none != nil {
		t.Fatalf("windowOf(nil) gave %v", none)
	}
	pressTab(d, ws[1], workTabClose, flatte.MouseLeft)
	if got := sh.windowOf(ws[1].s); got != nil {
		t.Fatalf("a closed workspace still has %v", got)
	}
}

// A quit that cannot keep which windows were open stays open and says so,
// once: at the next launch every window's tabs would be gone, unsaid.
func TestShellQuitStaysWhenTheWindowsCannotBeKept(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	d, sh := launchShell(t, copyFixture(t), stateAt(dir))
	openFolderIn(t, d, copyFixture(t))
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	d.Send(flatte.QuitRequest{})
	d.Settle()
	if d.Quit() || sh.quitting {
		t.Fatalf("quit %v, quitting %v: the windows open were not kept", d.Quit(), sh.quitting)
	}
	key := sh.keyWindow().s
	if !strings.HasPrefix(key.notice, "Stayed open: ") || !strings.Contains(frameText(d.Frame()), "Stayed open: ") {
		t.Fatalf("not said:\n%s", frameText(d.Frame()))
	}
	d.Send(flatte.QuitRequest{})
	d.Settle()
	if !d.Quit() {
		t.Fatal("the second quit did not go on")
	}
}

func TestShellSecondaryWindowsTakeTheirSizeFromTheLayout(t *testing.T) {
	t.Parallel()
	a, b := copyFixture(t), copyFixture(t)
	d, sh := launchShell(t, a)
	openFolderIn(t, d, b)
	w := sh.windows[sh.order()[1]]
	d.Send(flatte.MenuEvent{ID: mMoveWorkTabOut})
	if len(sh.natives) != 2 {
		t.Fatalf("%d windows", len(sh.natives))
	}
	if _, ok := d.WindowFrame(sh.natives[1].id); !ok {
		t.Fatal("no frame")
	}
	d.Send(flatte.LayoutEvent{Window: sh.natives[1].id, Frame: layout.Rect{W: 101, H: 33}})
	if w.s.frameW != 101 || w.s.frameH != 33 || sh.windows[""].s.frameW == 101 {
		t.Fatalf("sizes %dx%d, main %d", w.s.frameW, w.s.frameH, sh.windows[""].s.frameW)
	}
}

func TestShellWindowsOpenedLaterTakeTheAppearance(t *testing.T) {
	t.Parallel()
	d, sh := launchShell(t, copyFixture(t))
	d.Send(flatte.AppearanceEvent{Appearance: flatte.AppearanceLight})
	d.Send(cmdKey('t'))
	d.Settle()
	if s := sh.windows[sh.order()[1]].s; s.appearance != flatte.AppearanceLight {
		t.Fatalf("a new tab is %v, the host light", s.appearance)
	}
}

// A press on an empty spot of the title strip must hit nothing: the host
// drags the window (and zooms it on a double click) only from a press that
// hits no node, so no node, the frame's root included, may cover the strip.
func TestTitleStripHasBareSpotsForDraggingTheWindow(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	m := windowMetrics
	cols, rows := 140, 40
	sc := layout.LayoutScene(View(d.State(), flatte.RenderContext{Width: cols, Height: rows, Graphical: true}).Root, float64(cols)*m.Column, float64(rows)*m.Line, m)
	// Beside the window buttons, in the middle of the strip.
	if id, _ := sc.HitTest(trafficLightsW/2, TitleBarPoints/2); id != "" {
		t.Fatalf("a press beside the window buttons hits %q, not the window", id)
	}
	bare := 0
	for x := 0.0; x < float64(cols)*m.Column; x += 4 {
		if id, _ := sc.HitTest(x, 4); id == "" {
			bare++
		}
	}
	if bare == 0 {
		t.Fatal("no bare spot along the top of the title strip")
	}
}

// Every window has Penne's header for its title bar, not the system's, and is
// no tab of the system's: one moved out and the light editor's too.
func TestShellWindowsHaveTheHeaderForATitleBar(t *testing.T) {
	t.Parallel()
	d, sh, _ := openTabs(t, "penne", "vue")
	d.Send(flatte.MenuEvent{ID: mMoveWorkTabOut})
	lone := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(lone, []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.Send(flatte.OpenFilesEvent{Paths: []string{lone}})
	d.Settle()
	ws := shellWindows(sh)
	if len(ws) != 3 {
		t.Fatalf("%d windows", len(ws))
	}
	for _, w := range ws {
		if !w.HideTitleBar || w.TabGroup != "" || w.TabWith != "" {
			t.Errorf("window %q: %+v", w.ID, w)
		}
	}
}
