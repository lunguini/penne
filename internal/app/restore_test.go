package app

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/editor"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/term"
)

func lineText(f *openFile, i int) string { return f.doc.Line(i) }

func TestQuitKeepsTheWorkspaceAndUnsavedEditsComeBack(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": numbered(40, nil), "b.txt": "b\n"})
	d := launch(t, root, stateAt(dir))
	selectPath(t, d, "a.txt")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	for range 5 {
		d.Send(key(flatte.KeyDown))
	}
	typeText(d, "X")
	d.State().focus.Select(int(PaneTree))
	selectPath(t, d, "b.txt")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	d.State().sizes.treeW = 33
	d.State().setTool(toolAgents, false)

	// Quit does not ask: the edits are kept, not lost.
	d.Send(flatte.QuitRequest{})
	if !d.Quit() || quitAlert(t, d) != nil {
		t.Fatalf("quit=%v alert=%v", d.Quit(), quitAlert(t, d))
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(b) != numbered(40, nil) {
		t.Fatal("quitting wrote the unsaved edit to disk")
	}

	d = launch(t, root, stateAt(dir))
	s := d.State()
	if got := tabPaths(s); got != "a.txt b.txt" || s.currentFile().path != "b.txt" || !s.currentFile().ready() {
		t.Fatalf("tabs %q showing %q (ready %v)", got, s.currentFile().path, s.currentFile().ready())
	}
	if s.sizes.treeW != 33 || s.toolOn(toolAgents) {
		t.Fatalf("sizes %+v, agents hidden %v", s.sizes, !s.toolOn(toolAgents))
	}
	a := s.files["a.txt"]
	if a == nil || !a.ready() || !a.doc.Dirty() || lineText(a, 5) != "Xline 6" {
		t.Fatalf("a.txt restored as %+v", a)
	}
	if c := a.doc.View(editor.UnshownView).Cursor(); c.Line != 5 || c.Col != 1 {
		t.Fatalf("a.txt cursor %+v, want 5:1", c)
	}
	// Undo goes back to what is on disk.
	d.State().focus.Select(int(PaneTree))
	selectPath(t, d, "a.txt")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	d.Send(cmdChord('z'))
	if s := d.State(); s.currentFile().doc.Dirty() || lineText(s.currentFile().openFile, 5) != "line 6" {
		t.Fatalf("undo after restore: dirty %v, line %q", s.currentFile().doc.Dirty(), lineText(s.currentFile().openFile, 5))
	}
}

func TestUnsavedEditsOfADeletedFileComeBackAsANewFile(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	abs, _ := filepath.Abs(root)
	if err := restore.Save(dir, abs, restore.Workspace{
		Tabs: []restore.Tab{{Path: "gone.txt"}}, Path: "gone.txt",
		Unsaved: map[string]string{"gone.txt": "kept\ntext"},
	}); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root, stateAt(dir))
	s := d.State()
	if s.currentFile().path != "gone.txt" || !s.currentFile().ready() || !s.currentFile().doc.Dirty() || lineText(s.currentFile().openFile, 1) != "text" {
		t.Fatalf("restored %q ready %v", s.currentFile().path, s.currentFile().ready())
	}
	// Saving writes it back.
	d.Send(cmdChord('s'))
	d.Settle()
	if b, err := os.ReadFile(filepath.Join(root, "gone.txt")); err != nil || string(b) != "kept\ntext\n" {
		t.Fatalf("saved %q %v", b, err)
	}
}

func TestStateIsKeptWhileWorkingAndSplitPanesComeBack(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": numbered(10, nil), "b.txt": "b\n"})
	d := launch(t, root, stateAt(dir))
	selectPath(t, d, "a.txt")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	d.Send(cmdChord('\\')) // split
	d.State().focus.Select(int(PaneTree))
	selectPath(t, d, "b.txt")
	d.Send(key(flatte.KeyEnter))
	d.Settle()

	abs, _ := filepath.Abs(root)
	if _, ok, _ := restore.Load(dir, abs); ok {
		t.Fatal("state written before the autosave")
	}
	d.Advance(autosaveEvery)
	w, ok, err := restore.Load(dir, abs)
	if !ok || err != nil || len(w.Panes) != 2 {
		t.Fatalf("autosaved: %+v %v %v", w, ok, err)
	}

	d = launch(t, root, stateAt(dir)) // as after a crash: no quit
	s := d.State()
	if len(s.panes) != 2 || s.pane != 1 || s.currentFile().path != "b.txt" || s.panes[0].shownPath() != "a.txt" {
		t.Fatalf("panes %+v active %d showing %q", s.panes, s.pane, s.currentFile().path)
	}
	if f := s.files["a.txt"]; f == nil || !f.ready() {
		t.Fatal("the inactive pane's file did not load")
	}
	// Pages are not kept: Settings does not come back.
	d.Send(cmdChord(','))
	d.Send(flatte.QuitRequest{})
	d = launch(t, root, stateAt(dir))
	if slices.ContainsFunc(d.State().activeTabs(), func(t paneTab) bool { return isPage(t.path) }) {
		t.Fatalf("a page came back: %v", tabPaths(d.State()))
	}
}

// The autosave joins unsaved text off the loop and writes only when
// something changed: an edit to a draft is a change, a tick with none is
// not.
func TestAutosaveWritesDraftsOnlyWhenTheyChange(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	d := launch(t, root, stateAt(dir))
	openAll(t, d, "a.txt")
	s := d.State()
	f := s.files["a.txt"]
	s.viewForFile(f).Insert("draft ")
	fx, bodies := queuedEffects(t, s)
	s.writeState(fx)
	if len(*bodies) != 1 {
		t.Fatalf("%d writes queued", len(*bodies))
	}
	runQueued(bodies)
	abs, _ := filepath.Abs(root)
	if w, ok, _ := restore.Load(dir, abs); !ok || w.Unsaved["a.txt"] != "draft a" {
		t.Fatalf("kept %q", w.Unsaved)
	}
	s.writeState(fx)
	if len(*bodies) != 0 {
		t.Fatal("an unchanged state is written again")
	}
	s.viewForFile(f).Insert("more ")
	s.writeState(fx)
	runQueued(bodies)
	if w, _, _ := restore.Load(dir, abs); w.Unsaved["a.txt"] != "draft more a" {
		t.Fatalf("kept %q after another edit", w.Unsaved)
	}
}

func TestLegacySplitPaneViewsRestore(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": numbered(100, nil)})
	abs, _ := filepath.Abs(root)
	err := restore.Save(dir, abs, restore.Workspace{
		Panes: []restore.Pane{
			{Tabs: []restore.Tab{{Path: "a.txt"}}, Path: "a.txt", View: restore.View{Line: 4, Col: 1, Scroll: 3}},
			{Tabs: []restore.Tab{{Path: "a.txt"}}, Path: "a.txt", View: restore.View{Line: 60, Col: 2, Scroll: 45}},
		},
		Pane: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	d := launch(t, root, stateAt(dir))
	s := d.State()
	if len(s.panes) != 2 || s.pane != 1 {
		t.Fatalf("restored panes %+v active %d", s.panes, s.pane)
	}
	if c := s.currentFile().doc.Cursor(); c != (buffer.Pos{Line: 60, Col: 2}) || s.activePane().scroll != 45 {
		t.Fatalf("active restored view: cursor %v scroll %d", c, s.activePane().scroll)
	}
	s.activatePane(0)
	if c := s.currentFile().doc.Cursor(); c != (buffer.Pos{Line: 4, Col: 1}) || s.activePane().scroll != 3 {
		t.Fatalf("inactive restored view: cursor %v scroll %d", c, s.activePane().scroll)
	}
}

func TestSplitPaneViewsRestoreIndependently(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": numbered(100, nil)})
	d := launch(t, root, stateAt(dir))
	d.Resize(160, 50)
	openAll(t, d, "a.txt")
	s := d.State()
	d.Send(cmdChord('\\'))
	d.Settle()
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 60, Col: 2}, false)
	s.activePane().scroll = 45
	s.activatePane(0)
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 4, Col: 1}, false)
	s.activePane().scroll = 3

	w := s.snapshot()
	if len(w.Panes) != 2 || w.Panes[0].View.Line != 4 || w.Panes[1].View.Line != 60 {
		t.Fatalf("saved pane views %+v", w.Panes)
	}
	abs, _ := filepath.Abs(root)
	if err := restore.Save(dir, abs, w); err != nil {
		t.Fatal(err)
	}

	d2 := launch(t, root, stateAt(dir))
	s2 := d2.State()
	if len(s2.panes) != 2 {
		t.Fatalf("restored %d panes", len(s2.panes))
	}
	s2.activatePane(1)
	if c := s2.currentFile().doc.Cursor(); c != (buffer.Pos{Line: 60, Col: 2}) || s2.activePane().scroll != 45 {
		t.Fatalf("pane 1 restored cursor %v scroll %d", c, s2.activePane().scroll)
	}
	s2.activatePane(0)
	if c := s2.currentFile().doc.Cursor(); c != (buffer.Pos{Line: 4, Col: 1}) || s2.activePane().scroll != 3 {
		t.Fatalf("pane 0 restored cursor %v scroll %d", c, s2.activePane().scroll)
	}
}

func TestTabScrollsRestoreIndependently(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": numbered(100, nil), "b.txt": numbered(100, nil)})
	d := launch(t, root, stateAt(dir))
	d.Resize(120, 24)
	openAll(t, d, "a.txt")
	d.State().activePane().scroll = 20
	openAll(t, d, "b.txt")
	d.State().activePane().scroll = 60

	w := d.State().snapshot()
	delete(w.Views, "a.txt") // the tab's own view must be enough to restore it
	rootAbs, _ := filepath.Abs(root)
	if err := restore.Save(dir, rootAbs, w); err != nil {
		t.Fatal(err)
	}

	d = launch(t, root, stateAt(dir))
	if pos := d.State().panes[0].tabs[0].pos; pos == nil || pos.scroll != 20 {
		t.Fatalf("restored tab position = %+v, want scroll 20", pos)
	}
	openAll(t, d, "a.txt")
	if got := d.State().activePane().scroll; got != 20 {
		t.Fatalf("a.txt scroll after restore = %d, want 20", got)
	}
	openAll(t, d, "b.txt")
	if got := d.State().activePane().scroll; got != 60 {
		t.Fatalf("b.txt scroll after restore = %d, want 60", got)
	}
}

// Kept serial: it changes process-wide environment variables.
func TestTerminalsComeBackAsFreshShells(t *testing.T) {
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	sub := t.TempDir()
	abs, _ := filepath.Abs(root)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HISTFILE", "")
	t.Setenv("SHELL", "/bin/zsh")
	os.WriteFile(filepath.Join(home, ".zsh_history"), []byte("make test\n"), 0o600)
	restore.Save(dir, abs, restore.Workspace{TermOpen: true, Term: 1,
		Terms: []restore.Term{{Dir: abs, History: "penne_old"}, {Dir: sub, Label: "agent"}}})
	os.MkdirAll(filepath.Join(dir, "history"), 0o700)
	os.WriteFile(filepath.Join(dir, "history", "penne_old.zsh"), []byte("its own\n"), 0o600)
	// Shells are started where they were (not run: a test cannot hold
	// their output streams open).
	var dirs []string
	var envs [][]string
	start := func(d *deps) {
		d.startTerm = func(_ []string, dir string, env []string, _, _ int, _ *term.Queue) (term.Process, error) {
			dirs, envs = append(dirs, dir), append(envs, env)
			return nil, errors.New("not in tests")
		}
	}
	d := launch(t, root, stateAt(dir), start)
	s := d.State()
	if !slices.Equal(dirs, []string{abs, sub}) || len(s.terms.list) != 2 || !s.terms.open || s.terms.cur != 1 {
		t.Fatalf("started in %v: %d terminals, open %v, current %d", dirs, len(s.terms.list), s.terms.open, s.terms.cur)
	}
	if tm := s.terms.list[1]; tm.dir != sub || tm.label != "agent" {
		t.Fatalf("second terminal: dir %q label %q", tm.dir, tm.label)
	}
	// The first shell gets its own history back; the second, which had
	// none, a new one seeded from the global history.
	old0 := filepath.Join(dir, "history", "penne_old.zsh")
	if !slices.Contains(envs[0], "HISTFILE="+old0) {
		t.Fatalf("restored shell env %v, want HISTFILE=%s", envs[0], old0)
	}
	if b, _ := os.ReadFile(old0); string(b) != "its own\n" {
		t.Fatalf("its history was overwritten: %q", b)
	}
	second := s.terms.list[1]
	if !strings.HasPrefix(second.histName, "penne_") || !slices.Contains(envs[1], "HISTFILE="+second.hist.File) {
		t.Fatalf("new shell: name %q env %v", second.histName, envs[1])
	}
	if b, _ := os.ReadFile(second.hist.File); string(b) != "make test\n" {
		t.Fatalf("new history not seeded: %q", b)
	}
	// Each terminal keeps its own current folder across a quit and relaunch.
	outside := filepath.Join(sub, "folder with spaces")
	if err := os.Mkdir(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	second.screen.Feed([]byte("\x1b]7;" + (&url.URL{Scheme: "file", Path: outside}).String() + "\x07"))
	// Every terminal is kept with its history's name, ended ones too.
	if w := s.snapshot(); len(w.Terms) != 2 || w.Terms[0].Dir != abs || w.Terms[0].History != "penne_old" || w.Terms[1].Dir != outside || w.Terms[1].History != second.histName {
		t.Fatalf("snapshot terms %+v", w.Terms)
	}
	// Quitting keeps every history.
	d.Send(flatte.QuitRequest{})
	s.closeAllTerminals()
	for _, f := range []string{old0, second.hist.File} {
		if _, err := os.Stat(f); err != nil {
			t.Fatalf("quitting deleted %s: %v", f, err)
		}
	}
	dirs = nil
	launch(t, root, stateAt(dir), start)
	if !slices.Equal(dirs, []string{abs, outside}) {
		t.Fatalf("relaunched terminals in %v", dirs)
	}
	if err := os.Remove(outside); err != nil {
		t.Fatal(err)
	}
	dirs = nil
	launch(t, root, stateAt(dir), start)
	if !slices.Equal(dirs, []string{abs, abs}) {
		t.Fatalf("relaunched with a missing directory in %v", dirs)
	}
}

// Kept serial: it changes process-wide environment variables.
func TestClosingATerminalAsksBeforeDeletingItsHistory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HISTFILE", "")
	t.Setenv("SHELL", "/bin/zsh")
	os.WriteFile(filepath.Join(home, ".zsh_history"), []byte("make test\n"), 0o600)
	d := launch(t, restoreRoot(t, map[string]string{"a.txt": "a\n"}))
	d.Send(cmdChord('t'))
	d.Settle()
	s := d.State()
	if len(s.terms.list) != 1 {
		t.Fatalf("%d terminals", len(s.terms.list))
	}
	file := s.terms.list[0].hist.File
	s.focus.Select(int(PaneTerminal))
	d.Send(cmdChord('w'))
	dlg, ok := d.Dialog()
	if !ok || dlg.Alert == nil || !strings.Contains(dlg.Alert.Message, "history is deleted") {
		t.Fatalf("no confirmation: %+v %v", dlg, ok)
	}
	d.Answer(flatte.DialogResult{Button: 1}) // Cancel
	if len(d.State().terms.list) != 1 {
		t.Fatal("Cancel closed the terminal")
	}
	d.Send(cmdChord('w'))
	if dlg, _ := d.Dialog(); dlg.Alert == nil || dlg.Alert.Check != "Don't ask again" {
		t.Fatalf("no Don't ask again box: %+v", dlg.Alert)
	}
	d.Answer(flatte.DialogResult{Button: 0}) // Close
	if _, err := os.Stat(file); len(d.State().terms.list) != 0 || !os.IsNotExist(err) {
		t.Fatalf("after Close: %d terminals, history %v", len(d.State().terms.list), err)
	}
	if d.State().settings.cfg.Terminal.NoCloseConfirm {
		t.Fatal("closing without the box ticked stopped the question")
	}
	// Ticking Don't ask again as it closes turns the setting on: the next
	// terminal closes without asking.
	for _, dontAsk := range []bool{true, false} {
		d.Send(cmdChord('t'))
		d.Settle()
		s.focus.Select(int(PaneTerminal))
		d.Send(cmdChord('w'))
		if dontAsk {
			d.Answer(flatte.DialogResult{Button: 0, Checked: true})
			if !d.State().settings.cfg.Terminal.NoCloseConfirm {
				t.Fatal("Don't ask again did not change the setting")
			}
		} else if _, ok := d.Dialog(); ok || len(d.State().terms.list) != 0 {
			t.Fatalf("asked again, or did not close: %d terminals", len(d.State().terms.list))
		}
	}
}

func TestOpeningAnotherFolderKeepsTheEditsOfThisOne(t *testing.T) {
	t.Parallel()
	a := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	b := restoreRoot(t, map[string]string{"b.txt": "b\n"})
	// Switches arrive on F12 (the Open Folder dialog cannot run in tests).
	var to string
	app := App(testState(t, a))
	handle := app.Handle
	app.Handle = func(s *State, ev flatte.Event, fx flatte.Effects[State]) {
		if k, ok := ev.(flatte.KeyEvent); ok && k.Key == flatte.KeyF12 {
			s.requestSwitch(to, nil, fx)
			return
		}
		handle(s, ev, fx)
	}
	d := flatest.Start(app, 160)
	t.Cleanup(d.Close)
	d.Settle()
	selectPath(t, d, "a.txt")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	typeText(d, "Z")

	to = b
	d.Send(key(flatte.KeyF12))
	d.Settle()
	if s := d.State(); s.root != b || quitAlert(t, d) != nil {
		t.Fatalf("root %q alert %v", s.root, quitAlert(t, d))
	}
	to = a
	d.Send(key(flatte.KeyF12))
	d.Settle()
	s := d.State()
	if f := s.files["a.txt"]; s.root != a || f == nil || !f.ready() || !f.doc.Dirty() || lineText(f, 0) != "Za" {
		t.Fatalf("back in %q: a.txt %+v", s.root, s.files["a.txt"])
	}
}

// keptState saves a state whose a.txt has unsaved text, and returns what is
// kept of it now.
func keptState(t *testing.T, dir, root string) (now func() string) {
	t.Helper()
	abs, _ := filepath.Abs(root)
	if err := restore.Save(dir, abs, restore.Workspace{
		Tabs: []restore.Tab{{Path: "a.txt"}}, Path: "a.txt", Unsaved: map[string]string{"a.txt": "PRECIOUS"}, Bases: map[string]string{"a.txt": "00"},
	}); err != nil {
		t.Fatal(err)
	}
	return func() string {
		w, _, err := restore.Load(dir, abs)
		if err != nil {
			t.Fatal(err)
		}
		return w.Unsaved["a.txt"]
	}
}

func TestQuittingBeforeTheStateLoadsKeepsUnsavedEdits(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	kept := keptState(t, dir, root)
	d := flatest.Start(App(testState(t, root, stateAt(dir))), 160)
	defer d.Close()
	d.Send(flatte.QuitRequest{})
	if !d.Quit() || kept() != "PRECIOUS" {
		t.Fatalf("quit %v, kept %q", d.Quit(), kept())
	}
}

func TestUnsavedEditsStayKeptUntilTheirFileLoads(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	kept := keptState(t, dir, root)
	s := testState(t, root, stateAt(dir))
	s.restore.dir, s.restore.loaded = dir, true
	s.restore.unsaved = map[string]keptText{"a.txt": {text: "PRECIOUS", base: "00"}}
	s.files["a.txt"] = loadingFile("a.txt")
	if !s.keepState() || kept() != "PRECIOUS" {
		t.Fatalf("kept %q", kept())
	}
}

func TestUnsavedEditsOfAFileThatCannotLoadStayKept(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\x00\n"})
	kept := keptState(t, dir, root)
	for range 2 {
		d := launch(t, root, stateAt(dir))
		if s := d.State(); !strings.Contains(s.notice, "a.txt are kept") || s.currentFile().loading {
			t.Fatalf("notice %q, loading %v", s.notice, s.currentFile().loading)
		}
		d.Advance(2 * autosaveEvery)
		d.Settle()
		d.Send(flatte.QuitRequest{})
		if kept() != "PRECIOUS" {
			t.Fatalf("kept %q", kept())
		}
	}
	// Its file readable again, they come back.
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root, stateAt(dir))
	if f := d.State().currentFile(); !f.ready() || !f.doc.Dirty() || lineText(f.openFile, 0) != "PRECIOUS" || len(d.State().restore.unsaved) != 0 {
		t.Fatalf("restored %+v", f)
	}
}

// A file opened in the same moment as the state loads takes its kept text,
// whichever load lands first.
func TestKeptEditsReachAFileOpenedMeanwhile(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	keptState(t, dir, root)
	d := flatest.Start(App(testState(t, root, stateAt(dir))), 160)
	defer d.Close()
	s := d.State()
	s.setActiveTabs([]paneTab{{path: "a.txt"}})
	l, err := loadFile(t.Context(), root, "a.txt", "", 0)
	s.files["a.txt"] = s.openedFile(l, "a.txt", err)
	s.setCurrentFile(s.files["a.txt"])
	d.Settle()
	if f := d.State().currentFile(); !f.ready() || lineText(f.openFile, 0) != "PRECIOUS" {
		t.Fatalf("shown %q", lineText(d.State().currentFile().openFile, 0))
	}
	d.State().focus.Select(int(PaneTree))
	selectPath(t, d, "a.txt")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	d.Send(cmdChord('z'))
	if got := lineText(d.State().currentFile().openFile, 0); got != "a" {
		t.Fatalf("undo to %q", got)
	}
}

func TestADamagedStateIsSetAside(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	abs, _ := filepath.Abs(root)
	os.WriteFile(restore.StoreFile(dir), []byte(`{"unsaved": PRECIOUS`), 0o600)
	d := launch(t, root, stateAt(dir))
	if !strings.Contains(d.State().notice, ".damaged-") {
		t.Fatalf("notice %q", d.State().notice)
	}
	d.Send(flatte.QuitRequest{})
	aside, _ := filepath.Glob(filepath.Join(dir, "*.damaged-*"))
	if len(aside) != 1 {
		t.Fatalf("set aside %q", aside)
	}
	if b, _ := os.ReadFile(aside[0]); string(b) != `{"unsaved": PRECIOUS` {
		t.Fatalf("holds %q", b)
	}
	if _, ok, err := restore.Load(dir, abs); !ok || err != nil {
		t.Fatalf("a new state: %v %v", ok, err)
	}
}

func TestRestoredEditsKeepOtherLinesEndings(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "one\r\ntwo\nthree\r\nfour\n"})
	abs, _ := filepath.Abs(root)
	if err := restore.Save(dir, abs, restore.Workspace{
		Tabs: []restore.Tab{{Path: "a.txt"}}, Path: "a.txt", Unsaved: map[string]string{"a.txt": "one\ntwo\nTHREE\nfour"},
	}); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root, stateAt(dir))
	d.Send(cmdChord('s'))
	d.Settle()
	if b, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(b) != "one\r\ntwo\nTHREE\r\nfour\n" {
		t.Fatalf("saved %q", b)
	}
}

// TestClosingAKeptDraftThatCannotLoadAsksAndDropsIt: closing the tab of
// edits kept for a file that no longer loads asks first; discarded, they
// do not come back at the next launch.
func TestClosingAKeptDraftThatCannotLoadAsksAndDropsIt(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\x00\n"})
	kept := keptState(t, dir, root)
	d := launch(t, root, stateAt(dir))
	if s := d.State(); s.tabIndex("a.txt") < 0 || !strings.Contains(s.notice, "a.txt are kept") {
		t.Fatalf("tabs %q, notice %q", tabPaths(s), s.notice)
	}
	d.Send(flatte.MenuEvent{ID: mCloseTab})
	dlg, ok := d.Dialog()
	if !ok || dlg.Alert == nil || !strings.Contains(dlg.Alert.Title, "a.txt") {
		t.Fatalf("closing the draft's tab did not ask: %+v", dlg.Alert)
	}
	d.Answer(flatte.DialogResult{Button: 1}) // Cancel
	d.Settle()
	if d.State().tabIndex("a.txt") < 0 {
		t.Fatal("Cancel closed the tab")
	}
	d.Send(flatte.MenuEvent{ID: mCloseTab})
	d.Answer(flatte.DialogResult{Button: 0}) // Discard
	d.Settle()
	d.Send(flatte.QuitRequest{})
	if !d.Quit() || kept() != "" {
		t.Fatalf("quit %v, kept %q after discarding", d.Quit(), kept())
	}
	d = launch(t, root, stateAt(dir))
	if s := d.State(); s.tabIndex("a.txt") >= 0 || strings.Contains(s.notice, "a.txt") {
		t.Fatalf("the discarded draft came back: tabs %q, notice %q", tabPaths(s), s.notice)
	}
}

// TestRestoredFileGetsTheLintersProblems: a file restored from the session
// shows what the linters found in it, as a file opened by hand does.
func TestRestoredFileGetsTheLintersProblems(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "one\ntwo\n"})
	app := App(testState(t, root))
	handle := app.Handle
	app.Handle = func(s *State, ev flatte.Event, fx flatte.Effects[State]) {
		if k, ok := ev.(flatte.KeyEvent); ok && k.Key == flatte.KeyF12 {
			s.problems.elsewhere = map[string]map[string][]lsp.Diagnostic{"a.txt": {lintOrigin("x"): {{Range: lsp.Range{Start: lsp.Position{Line: 1}, End: lsp.Position{Line: 1, Character: 3}}, Message: "found"}}}}
			s.loadRestored("a.txt", fx)
			return
		}
		handle(s, ev, fx)
	}
	d := flatest.Start(app, 160)
	t.Cleanup(d.Close)
	d.Settle()
	d.Send(key(flatte.KeyF12))
	waitFor(t, d, "a.txt loaded", func(s *State) bool { f := s.files["a.txt"]; return f != nil && f.ready() })
	if _, ok := d.State().files["a.txt"].diagnostics.at(1, 0); !ok {
		t.Fatalf("the restored file lacks the linter's problem: %+v", d.State().files["a.txt"].diagnostics.items)
	}
}

// After a restart the keyboard is where the work was: in the file shown.
func TestARestartPutsTheKeyboardInTheFile(t *testing.T) {
	t.Parallel()
	for _, split := range []bool{false, true} {
		root, state := restoreRoot(t, map[string]string{"a.txt": "one\n", "b.txt": "two\n"}), t.TempDir()
		d := launch(t, root, stateAt(state))
		d.Resize(160, 40)
		openAll(t, d, "a.txt", "b.txt")
		if split {
			d.State().splitEditor(dropRight)
			d.Settle()
		}
		if !d.State().keepState() {
			t.Fatal(d.State().notice)
		}
		d.Close()
		d = launch(t, root, stateAt(state))
		d.Resize(160, 40)
		d.Settle()
		typeText(d, "x")
		if f := d.State().currentFile(); f.path != "b.txt" || !strings.Contains(f.doc.Text().FileString(), "x") {
			t.Errorf("split %v: typed into %v, %q has %q", split, d.State().focused(), f.path, f.doc.Text().FileString())
		}
	}
}
