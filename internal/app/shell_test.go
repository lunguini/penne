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

	ws := shellWindows(sh)
	if len(ws) != 2 {
		t.Fatalf("windows %+v, want the first and a tab for the folder", ws)
	}
	if ws[1].TabGroup != tabsWorkspaces || ws[1].TabWith != "" || ws[0].TabGroup != tabsWorkspaces {
		t.Fatalf("the folder did not open as a tab of the first window: %+v", ws)
	}
	first, second := sh.windows[""], sh.windows[ws[1].ID]
	if first.s.rootAbs() != a || second.s.rootAbs() != b || sh.key != ws[1].ID {
		t.Fatalf("roots %q %q key %q", first.s.rootAbs(), second.s.rootAbs(), sh.key)
	}
	// Panes are each window's own.
	openIn(t, d, second, "README.md")
	if len(first.s.panes[0].tabs) != 0 || len(second.s.panes[0].tabs) != 1 {
		t.Fatalf("tabs: first %d, second %d", len(first.s.panes[0].tabs), len(second.s.panes[0].tabs))
	}
	if frame, ok := d.WindowFrame(ws[1].ID); !ok || !strings.Contains(frameText(frame), "README") {
		t.Fatalf("the second window does not draw its own tabs:\n%s", frameText(frame))
	}
	if ws := shellWindows(sh); ws[1].File != filepath.Join(b, "README.md") || ws[0].File != "" {
		t.Fatalf("proxy files %q %q", ws[0].File, ws[1].File)
	}
	if hint := first.s.switcherHint(); !strings.Contains(hint, "new tab") {
		t.Fatalf("the switcher says %q", hint)
	}
	// Opening the same folder again goes to its tab.
	d.Send(flatte.WindowEvent{Window: "", Kind: flatte.WindowFocused})
	openFolderIn(t, d, b)
	if len(sh.order) != 2 || sh.key != ws[1].ID {
		t.Fatalf("an open workspace opened again: %v key %q", sh.order, sh.key)
	}
}

func TestShellKeysGoToTheKeyWindow(t *testing.T) {
	t.Parallel()
	a, b := copyFixture(t), copyFixture(t)
	d, sh := launchShell(t, a, stateOff())
	openFolderIn(t, d, b)
	first, second := sh.windows[""], sh.windows[sh.order[1]]
	openIn(t, d, first, "README.md")
	d.Send(flatte.WindowEvent{Window: "", Kind: flatte.WindowFocused})
	d.Send(char('x'))
	d.Settle()
	if !first.s.currentFile().doc.Dirty() {
		t.Fatal("a key in the focused window did not reach it")
	}
	if second.s.currentFile().ready() {
		t.Fatal("the other window took the key")
	}
	if ws := shellWindows(sh); !ws[0].Edited || ws[1].Edited {
		t.Fatalf("edited dots %v %v", ws[0].Edited, ws[1].Edited)
	}
}

func TestShellDropsAClosedWindowsWork(t *testing.T) {
	t.Parallel()
	a, b := copyFixture(t), copyFixture(t)
	d, sh := launchShell(t, a)
	openFolderIn(t, d, b)
	w := sh.windows[sh.order[1]]
	landed := false
	flatte.Go(w.fx, "probe", func(context.Context) (int, error) { return 1, nil },
		func(*State, int, error) { landed = true })
	d.Send(flatte.WindowEvent{Window: w.id, Kind: flatte.WindowCloseRequest})
	d.Settle()
	if sh.windows[w.id] != nil || len(shellWindows(sh)) != 1 {
		t.Fatalf("the window did not close: %v", sh.order)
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
	w := sh.windows[sh.order[1]]
	openIn(t, d, w, "README.md")
	d.Send(char('x'))
	d.Settle()
	d.Send(flatte.WindowEvent{Window: w.id, Kind: flatte.WindowCloseRequest})
	dlg, ok := d.Dialog()
	if !ok || dlg.Alert == nil || !strings.Contains(dlg.Alert.Title, "before closing") {
		t.Fatalf("no unsaved alert: %+v", dlg)
	}
	d.Answer(flatte.DialogResult{Button: quitCancel})
	if sh.windows[w.id] == nil {
		t.Fatal("Cancel closed the window")
	}
	d.Send(flatte.WindowEvent{Window: w.id, Kind: flatte.WindowCloseRequest})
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
	w := sh.windows[sh.order[1]]
	openIn(t, d, w, "README.md")
	d.Send(char('x'))
	d.Send(flatte.WindowEvent{Window: "", Kind: flatte.WindowFocused}) // the edited one is behind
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
	if len(ws) != 2 || ws[1].TabGroup != tabsLight || ws[1].TabWith != "" {
		t.Fatalf("windows %+v, want a light editor window of its own", ws)
	}
	light := sh.windows[ws[1].ID]
	waitForShell(t, d, "the lone file", func(*Shell) bool { return light.s.currentFile().ready() })
	if !light.s.light || sh.windows[""].s.light || len(sh.windows[""].s.panes[0].tabs) != 0 {
		t.Fatal("the lone file did not open in the light editor's window")
	}
	// Another goes to the same window; a workspace file to its workspace.
	d.Send(flatte.OpenFilesEvent{Paths: []string{other, filepath.Join(a, "README.md")}})
	d.Settle()
	waitForShell(t, d, "the files", func(*Shell) bool { return len(light.s.lightFiles()) == 2 })
	waitForShell(t, d, "README", func(*Shell) bool { return sh.windows[""].s.currentFile().path == "README.md" })
	if len(sh.order) != 2 {
		t.Fatalf("windows %v", sh.order)
	}
}

func TestShellNewTabShowsThePicker(t *testing.T) {
	t.Parallel()
	d, sh := launchShell(t, copyFixture(t))
	d.Send(flatte.WindowEvent{Window: "", Kind: flatte.WindowNewTab})
	d.Settle()
	ws := shellWindows(sh)
	if len(ws) != 2 || ws[1].TabWith != "" || ws[1].TabGroup != tabsWorkspaces {
		t.Fatalf("windows %+v", ws)
	}
	if _, asked := d.Dialog(); asked {
		t.Fatal("a new tab asked for a folder")
	}
	if s := sh.windows[ws[1].ID].s; !s.onNewTab() || s.onboard.shown {
		t.Fatalf("the new tab is not a picker: noFolder %v newTab %v welcome shown %v", s.noFolder, s.newTab, s.onboard.shown)
	}
	// A folder opened from it opens in it.
	b := copyFixture(t)
	openFolderIn(t, d, b)
	if len(sh.order) != 2 || sh.windows[ws[1].ID].s.rootAbs() != b {
		t.Fatalf("windows %v", sh.order)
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
	if len(ws) != 2 || next.windows[ws[1].ID].s.rootAbs() != b || ws[1].TabWith != "" {
		t.Fatalf("restored %+v", ws)
	}

	// Closing every window leaves Penne running; the Dock reopens the last.
	for _, id := range slices.Clone(next.order) {
		d2.Send(flatte.WindowEvent{Window: id, Kind: flatte.WindowCloseRequest})
	}
	if len(next.order) != 0 || d2.Quit() {
		t.Fatalf("windows %v quit %v", next.order, d2.Quit())
	}
	d2.Send(flatte.WindowEvent{Kind: flatte.WindowReopen})
	d2.Settle()
	if len(next.order) != 1 || next.windows[next.order[0]].s.noFolder {
		t.Fatalf("reopen: %v", next.order)
	}
}

func TestShellSecondaryWindowsTakeTheirSizeFromTheLayout(t *testing.T) {
	t.Parallel()
	a, b := copyFixture(t), copyFixture(t)
	d, sh := launchShell(t, a)
	openFolderIn(t, d, b)
	w := sh.windows[sh.order[1]]
	if _, ok := d.WindowFrame(w.id); !ok {
		t.Fatal("no frame")
	}
	d.Send(flatte.LayoutEvent{Window: w.id, Frame: layout.Rect{W: 101, H: 33}})
	if w.s.frameW != 101 || w.s.frameH != 33 || sh.windows[""].s.frameW == 101 {
		t.Fatalf("sizes %dx%d, main %d", w.s.frameW, w.s.frameH, sh.windows[""].s.frameW)
	}
}

func TestShellWindowsOpenedLaterTakeTheAppearance(t *testing.T) {
	t.Parallel()
	d, sh := launchShell(t, copyFixture(t))
	d.Send(flatte.AppearanceEvent{Appearance: flatte.AppearanceLight})
	d.Send(flatte.WindowEvent{Window: "", Kind: flatte.WindowNewTab})
	d.Settle()
	if s := sh.windows[sh.order[1]].s; s.appearance != flatte.AppearanceLight {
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
