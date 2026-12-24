package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/restore"
)

// keepWorkspace records root as a workspace kept in the state dir, so a new
// tab's picker lists it.
func keepWorkspace(t *testing.T, dir, root string) {
	t.Helper()
	if err := (*restore.Checkpoint)(nil).Save(dir, restore.FolderID(root), root, restore.Workspace{}); err != nil {
		t.Fatal(err)
	}
}

// newTabWindow is the new tab in front, after d.Settle.
func newTabWindow(t *testing.T, sh *Shell) *shellWindow {
	t.Helper()
	w := sh.keyWindow()
	if !w.s.onNewTab() {
		t.Fatalf("the workspace in front is no new tab: noFolder %v light %v newTab %v", w.s.noFolder, w.s.light, w.s.newTab)
	}
	return w
}

// windowText is window id's frame as text.
func windowText(t *testing.T, d *flatest.Driver[Shell], id string) string {
	t.Helper()
	frame, ok := shownFrame(d, d.State().windows[id])
	if !ok {
		t.Fatalf("window %q has no frame", id)
	}
	return frameText(frame)
}

// clickShell presses the screen cell of text's first occurrence in the
// frame, as a pointer would: the host routes it to the window box there
// and finds the node under it.
func clickShell(t *testing.T, d *flatest.Driver[Shell], text string) {
	t.Helper()
	for y, line := range strings.Split(frameText(d.Frame()), "\n") {
		if i := strings.Index(line, text); i >= 0 {
			x := len([]rune(line[:i])) + 1
			d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress})
			d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MouseRelease})
			d.Settle()
			return
		}
	}
	t.Fatalf("no %q on screen:\n%s", text, frameText(d.Frame()))
}

// ⌘T in the editor opens a window tab with the picker: the ways to open a
// workspace and the recent ones, none of the welcome's set-up or the Files
// and Agents panes of a workspace.
func TestCmdTOutsideATerminalOpensAWindowTab(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	a, b := realPath(copyFixture(t)), realPath(copyFixture(t))
	keepWorkspace(t, dir, b)
	runs, start := fakeStart(t)
	d, sh := launchShell(t, a, stateAt(dir), start)
	sh.windows[""].s.focus.Select(int(PaneEditor))

	d.Send(cmdKey('t'))
	d.Settle()
	if ws := shellWindows(sh); len(ws) != 1 || len(sh.natives[0].spaces) != 2 {
		t.Fatalf("windows %+v, want a new tab of the first", ws)
	}
	w := newTabWindow(t, sh)
	if sh.key != w.id || len(*runs) != 0 {
		t.Fatalf("key %q, shells started %v", sh.key, *runs)
	}
	text := windowText(t, d, w.id)
	for _, want := range []string{"New Tab", "Open Folder", "Open Workspace", "RECENT WORKSPACES", filepath.Base(b)} {
		if !strings.Contains(text, want) {
			t.Errorf("the picker lacks %q:\n%s", want, text)
		}
	}
	for _, not := range []string{"Welcome to Penne", "No folder open", "SET UP", "Clone"} {
		if strings.Contains(text, not) {
			t.Errorf("the picker shows %q:\n%s", not, text)
		}
	}
	if w.s.title() != "New Tab" || w.s.onboard.shown {
		t.Errorf("title %q, welcome shown %v", w.s.title(), w.s.onboard.shown)
	}
	if _, asked := d.Dialog(); asked {
		t.Fatal("a new tab asked for a folder")
	}
}

// With a terminal focused ⌘T opens a terminal, as it always did.
func TestCmdTInATerminalOpensATerminal(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	a := realPath(copyFixture(t))
	runs, start := fakeStart(t)
	d, sh := launchShell(t, a, stateOff(), start)
	first := sh.windows[""]

	d.Send(flatte.MenuEvent{ID: mNewTerm}) // a terminal, focused
	d.Settle()
	if first.s.focused() != PaneTerminal || len(*runs) != 1 {
		t.Fatalf("focus %v, shells %d", first.s.focused(), len(*runs))
	}
	d.Send(cmdKey('t'))
	d.Settle()
	if len(*runs) != 2 || len(first.s.terms.list) != 2 || len(sh.order()) != 1 {
		t.Fatalf("⌘T in a terminal: shells %d, terminals %d, windows %v", len(*runs), len(first.s.terms.list), sh.order())
	}

	// With the editor focused again it is a window tab.
	openIn(t, d, first, "README.md")
	first.s.pane = first.s.editorPaneIndex()
	first.s.focus.Select(int(PaneEditor))
	d.Send(cmdKey('t'))
	d.Settle()
	if len(sh.order()) != 2 || len(*runs) != 2 {
		t.Fatalf("⌘T in the editor: windows %v, shells %d", sh.order(), len(*runs))
	}
}

// Without windows (the terminal UI) ⌘T has no window tab to open: it
// opens a terminal.
func TestCmdTWithoutWindowsOpensATerminal(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	runs, start := fakeStart(t)
	d := launch(t, realPath(copyFixture(t)), start)
	d.Send(cmdKey('t'))
	d.Settle()
	if len(*runs) != 1 {
		t.Fatalf("shells started %v", *runs)
	}
}

// File ▸ New Tab shows ⌘T in a window shell (not in the terminal UI), and
// New Terminal keeps ⌥T; the IntelliJ keymap, whose ⌘T is Update Project,
// has no command there to give way: ⌘T is New Tab in every keymap.
func TestNewTabMenuItemAndKeymaps(t *testing.T) {
	t.Parallel()
	_, sh := launchShell(t, realPath(copyFixture(t)), stateOff())
	s := sh.windows[""].s
	s.line = 16
	file := Menus(s)[0]
	if file.Title != "File" || file.Items[0].ID != mNewTab || file.Items[0].Label != "New Tab" ||
		len(file.Items[0].Keys) != 1 || !chordEq(file.Items[0].Keys[0], cmdKey('t')) {
		t.Fatalf("File menu starts with %+v", file.Items[0])
	}
	if got := s.chord(mNewTerm); got != "⌥T" {
		t.Errorf("New Terminal shows %q", got)
	}
	for _, p := range presets {
		if p.swap { // ⌘ is Ctrl there
			continue
		}
		s.settings.cfg.Keymap.Preset = p.id
		s.resolveKeys()
		if !s.is(cmdKey('t'), mNewTab) || s.is(cmdKey('t'), mNewTerm) {
			t.Errorf("preset %q: ⌘T is not New Tab alone", p.id)
		}
	}
	alone := testState(t, t.TempDir())
	alone.line = 16
	if it := fileItem(alone, mNewTab); it.ID != "" {
		t.Errorf("a terminal UI has a New Tab item: %+v", it)
	}
}

// The header's "+" is the same as ⌘T outside a terminal, whatever has
// focus in the window.
func TestHeaderPlusOpensTheSamePicker(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	a, b := realPath(copyFixture(t)), realPath(copyFixture(t))
	keepWorkspace(t, dir, b)
	d, sh := launchShell(t, a, stateAt(dir))
	r := sh.windows[""].s.rects[idWorkTabNew]
	d.Send(flatte.MouseEvent{X: r.X, Y: r.Y, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Settle()
	w := newTabWindow(t, sh)
	if text := windowText(t, d, w.id); !strings.Contains(text, "Open Workspace") || !strings.Contains(text, filepath.Base(b)) {
		t.Fatalf("the picker:\n%s", text)
	}
}

// Picking a recent workspace turns the tab into it.
func TestNewTabBecomesThePickedWorkspace(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	a, b := realPath(copyFixture(t)), realPath(copyFixture(t))
	keepWorkspace(t, dir, b)
	d, sh := launchShell(t, a, stateAt(dir))
	d.Send(cmdKey('t'))
	d.Settle()
	w := newTabWindow(t, sh)
	waitForShell(t, d, "the recent list", func(*Shell) bool { return len(w.s.onboard.recent) > 0 })

	clickShell(t, d, filepath.Base(b)+" /")
	if len(sh.order()) != 2 || sh.windows[w.id] != w || w.s.noFolder || w.s.rootAbs() != b || w.s.newTab {
		t.Fatalf("windows %v, root %q noFolder %v newTab %v", sh.order(), w.s.rootAbs(), w.s.noFolder, w.s.newTab)
	}
	waitForShell(t, d, "its files", func(*Shell) bool { return !w.s.scanning && len(w.s.entries.Children) > 0 })
	text := windowText(t, d, w.id)
	if strings.Contains(text, "New Tab") || strings.Contains(text, "RECENT WORKSPACES") {
		t.Fatalf("the picked workspace still shows the picker:\n%s", text)
	}
	if w.s.title() != w.s.workspaceTitle() {
		t.Errorf("title %q", w.s.title())
	}
	if _, err := os.Stat(filepath.Join(dir, "settings.json")); err == nil && readSaved(t, dir).Welcomed {
		t.Error("picking from a new tab marked the welcome as seen")
	}
}

// ↑ ↓ move over the recent workspaces and Enter opens the one marked.
func TestNewTabKeysPickAWorkspace(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	a, b, c := realPath(copyFixture(t)), realPath(copyFixture(t)), realPath(copyFixture(t))
	keepWorkspace(t, dir, b)
	keepWorkspace(t, dir, c)
	d, sh := launchShell(t, a, stateAt(dir))
	d.Send(cmdKey('t'))
	d.Settle()
	w := newTabWindow(t, sh)
	waitForShell(t, d, "the recent list", func(*Shell) bool { return len(w.s.onboard.recent) >= 2 })
	roots := []string{w.s.onboard.recent[0].Root, w.s.onboard.recent[1].Root}

	d.Send(key(flatte.KeyDown))
	if w.s.onboard.pick != 1 {
		t.Fatalf("pick %d after ↓", w.s.onboard.pick)
	}
	d.Send(key(flatte.KeyDown)) // stops at the last
	d.Send(key(flatte.KeyDown))
	if want := min(len(w.s.onboard.recent), newTabRecentRows) - 1; w.s.onboard.pick != want {
		t.Fatalf("pick %d past the end, want %d", w.s.onboard.pick, want)
	}
	d.Send(key(flatte.KeyUp))
	d.Send(key(flatte.KeyUp))
	d.Send(key(flatte.KeyUp))
	if w.s.onboard.pick != 0 {
		t.Fatalf("pick %d at the top", w.s.onboard.pick)
	}
	d.Send(key(flatte.KeyDown))
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if w.s.noFolder || w.s.rootAbs() != roots[1] {
		t.Fatalf("Enter opened %q, want %q", w.s.rootAbs(), roots[1])
	}
}

// A workspace already open in another tab is gone to, and the empty tab
// closes.
func TestNewTabPickingAnOpenWorkspaceGoesThereAndCloses(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	a, b := realPath(copyFixture(t)), namedFixture(t, "other")
	keepWorkspace(t, dir, b)
	d, sh := launchShell(t, a, stateAt(dir))
	openFolderIn(t, d, b)
	bWindow := sh.order()[1]
	focusWindow(d, sh.windows[""])
	d.Send(cmdKey('t'))
	d.Settle()
	w := newTabWindow(t, sh)
	if len(sh.order()) != 3 {
		t.Fatalf("windows %v", sh.order())
	}
	waitForShell(t, d, "the recent list", func(*Shell) bool { return len(w.s.onboard.recent) > 0 })

	clickShell(t, d, "other /")
	if len(sh.order()) != 2 || sh.windows[w.id] != nil || sh.key != bWindow {
		t.Fatalf("windows %v key %q: want the empty tab closed and %q in front", sh.order(), sh.key, bWindow)
	}
	if ws := shellWindows(sh); len(ws) != 1 {
		t.Fatalf("declared %+v", ws)
	}
}

// Esc, ⌘W and the window's close button close an empty new tab, and a
// tab's neighbour comes forward.
func TestEmptyNewTabCloses(t *testing.T) {
	t.Parallel()
	closers := map[string]func(d *flatest.Driver[Shell], w *shellWindow){
		"Esc": func(d *flatest.Driver[Shell], _ *shellWindow) { d.Send(key(flatte.KeyEscape)) },
		"⌘W":  func(d *flatest.Driver[Shell], _ *shellWindow) { d.Send(cmdKey('w')) },
		"close": func(d *flatest.Driver[Shell], w *shellWindow) {
			closeWindow(d, w)
		},
	}
	for name, closeIt := range closers {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, sh := launchShell(t, realPath(copyFixture(t)), stateOff())
			d.Send(cmdKey('t'))
			d.Settle()
			w := newTabWindow(t, sh)
			closeIt(d, w)
			d.Settle()
			if len(sh.order()) != 1 || sh.windows[w.id] != nil || sh.key != "" {
				t.Fatalf("windows %v key %q", sh.order(), sh.key)
			}
			if d.Quit() {
				t.Fatal("closing the tab quit Penne")
			}
		})
	}
}

// Open Folder… and Open Workspace… are on the picker; a folder opened
// from it opens in the tab, and one already open is gone to.
func TestNewTabOpenButtons(t *testing.T) {
	t.Parallel()
	a, b := realPath(copyFixture(t)), realPath(copyFixture(t))
	d, sh := launchShell(t, a, stateOff())
	d.Send(cmdKey('t'))
	d.Settle()
	w := newTabWindow(t, sh)

	clickShell(t, d, "Open Folder…")
	dlg, ok := d.Dialog()
	if !ok || dlg.Open == nil || !dlg.Open.Folders {
		t.Fatalf("Open Folder… asked %+v", dlg)
	}
	d.Answer(flatte.DialogResult{}) // cancelled: the picker stays
	d.Settle()
	if !w.s.onNewTab() || !strings.Contains(windowText(t, d, w.id), "Open Workspace") {
		t.Fatal("cancelling Open Folder… left the picker")
	}

	clickShell(t, d, "Open Workspace…")
	dlg, ok = d.Dialog()
	if !ok || dlg.Open == nil || dlg.Open.Folders || !slices.Contains(dlg.Open.Types, strings.TrimPrefix(restore.FileExt, ".")) {
		t.Fatalf("Open Workspace… asked %+v", dlg)
	}
	d.Answer(flatte.DialogResult{})
	d.Settle()

	clickShell(t, d, "Open Folder…")
	d.Answer(flatte.DialogResult{Paths: []string{b}})
	d.Settle()
	if len(sh.order()) != 2 || w.s.rootAbs() != b || w.s.noFolder {
		t.Fatalf("windows %v root %q", sh.order(), w.s.rootAbs())
	}
}

// A folder open elsewhere, chosen with Open Folder… from the new tab, is
// gone to as well.
func TestNewTabOpenFolderAlreadyOpenGoesThere(t *testing.T) {
	t.Parallel()
	a, b := realPath(copyFixture(t)), realPath(copyFixture(t))
	d, sh := launchShell(t, a, stateOff())
	openFolderIn(t, d, b)
	focusWindow(d, sh.windows[""])
	d.Send(cmdKey('t'))
	d.Settle()
	w := newTabWindow(t, sh)
	clickShell(t, d, "Open Folder…")
	d.Answer(flatte.DialogResult{Paths: []string{b}})
	d.Settle()
	if len(sh.order()) != 2 || sh.windows[w.id] != nil {
		t.Fatalf("windows %v", sh.order())
	}
}

// A file opened in a new tab without picking a workspace makes the tab a
// light editor window.
func TestNewTabOpeningAFileBecomesTheLightEditor(t *testing.T) {
	t.Parallel()
	d, sh := launchShell(t, realPath(copyFixture(t)), stateOff())
	d.Send(cmdKey('t'))
	d.Settle()
	w := newTabWindow(t, sh)
	lone := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(lone, []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.Send(flatte.OpenFilesEvent{Paths: []string{lone}})
	d.Settle()
	waitForShell(t, d, "the file", func(*Shell) bool { return w.s.currentFile().ready() })
	if len(sh.order()) != 2 || !w.s.light || w.s.newTab || w.s.onNewTab() {
		t.Fatalf("windows %v light %v newTab %v", sh.order(), w.s.light, w.s.newTab)
	}
	if ws := shellWindows(sh); len(ws) != 2 || !slices.Equal(sh.natives[1].spaces, []string{w.id}) { // the light editor has its own
		t.Fatalf("windows %+v", ws)
	}
	if text := windowText(t, d, w.id); strings.Contains(text, "RECENT WORKSPACES") {
		t.Fatalf("the light editor shows the picker:\n%s", text)
	}
}

// Quick open in the new tab reaches the workspaces kept: typing a name
// there picks one as the picker's rows do.
func TestNewTabLauncherOpensAWorkspace(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	a := realPath(copyFixture(t))
	b := realPath(restoreRoot(t, map[string]string{"b.txt": "b\n"}))
	keepWorkspace(t, dir, b)
	d, sh := launchShell(t, a, stateAt(dir))
	d.Send(cmdKey('t'))
	d.Settle()
	w := newTabWindow(t, sh)
	waitForShell(t, d, "the recent list", func(*Shell) bool { return len(w.s.onboard.recent) > 0 })
	d.Send(cmdKey('p'))
	typeShell(d, filepath.Base(b))
	d.Settle()
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if w.s.noFolder || w.s.rootAbs() != b {
		t.Fatalf("the launcher opened %q (noFolder %v)", w.s.rootAbs(), w.s.noFolder)
	}
}

// typeShell types text into the key window.
func typeShell(d *flatest.Driver[Shell], text string) {
	for _, r := range text {
		d.Send(flatte.KeyEvent{Key: flatte.KeyCharacter, Rune: r})
	}
}
