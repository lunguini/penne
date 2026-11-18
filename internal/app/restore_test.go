package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/term"
)

// withState turns restoring on, kept in a directory of the test's own.
func withState(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	old := stateDir
	stateDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { stateDir = old })
	return dir
}

func restoreRoot(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func launch(t *testing.T, root string) *flatest.Driver[State] {
	t.Helper()
	d := flatest.Start(App(New(root)), 160)
	t.Cleanup(d.Close)
	d.Settle()
	return d
}

func lineText(f *openFile, i int) string { return f.doc.Line(i) }

func TestQuitKeepsTheWorkspaceAndUnsavedEditsComeBack(t *testing.T) {
	withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": numbered(40, nil), "b.txt": "b\n"})
	d := launch(t, root)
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
	d.State().hideSessions = true

	// Quit does not ask: the edits are kept, not lost.
	d.Send(flatte.QuitRequest{})
	if !d.Quit() || quitAlert(t, d) != nil {
		t.Fatalf("quit=%v alert=%v", d.Quit(), quitAlert(t, d))
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(b) != numbered(40, nil) {
		t.Fatal("quitting wrote the unsaved edit to disk")
	}

	d = launch(t, root)
	s := d.State()
	if got := tabPaths(s); got != "a.txt b.txt" || s.file.path != "b.txt" || !s.file.ready() {
		t.Fatalf("tabs %q showing %q (ready %v)", got, s.file.path, s.file.ready())
	}
	if s.sizes.treeW != 33 || !s.hideSessions {
		t.Fatalf("sizes %+v, agents hidden %v", s.sizes, s.hideSessions)
	}
	a := s.files["a.txt"]
	if a == nil || !a.ready() || !a.doc.Dirty() || lineText(a, 5) != "Xline 6" {
		t.Fatalf("a.txt restored as %+v", a)
	}
	if c := a.doc.Cursor(); c.Line != 5 || c.Col != 1 {
		t.Fatalf("a.txt cursor %+v, want 5:1", c)
	}
	// Undo goes back to what is on disk.
	d.State().focus.Select(int(PaneTree))
	selectPath(t, d, "a.txt")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	d.Send(cmdChord('z'))
	if s := d.State(); s.file.doc.Dirty() || lineText(s.file, 5) != "line 6" {
		t.Fatalf("undo after restore: dirty %v, line %q", s.file.doc.Dirty(), lineText(s.file, 5))
	}
}

func TestUnsavedEditsOfADeletedFileComeBackAsANewFile(t *testing.T) {
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	abs, _ := filepath.Abs(root)
	if err := restore.Save(dir, abs, restore.Workspace{
		Tabs: []restore.Tab{{Path: "gone.txt"}}, Path: "gone.txt",
		Unsaved: map[string]string{"gone.txt": "kept\ntext"},
	}); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root)
	s := d.State()
	if s.file.path != "gone.txt" || !s.file.ready() || !s.file.doc.Dirty() || lineText(s.file, 1) != "text" {
		t.Fatalf("restored %q ready %v", s.file.path, s.file.ready())
	}
	// Saving writes it back.
	d.Send(cmdChord('s'))
	d.Settle()
	if b, err := os.ReadFile(filepath.Join(root, "gone.txt")); err != nil || string(b) != "kept\ntext\n" {
		t.Fatalf("saved %q %v", b, err)
	}
}

func TestStateIsKeptWhileWorkingAndSplitPanesComeBack(t *testing.T) {
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": numbered(10, nil), "b.txt": "b\n"})
	d := launch(t, root)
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

	d = launch(t, root) // as after a crash: no quit
	s := d.State()
	if len(s.panes) != 2 || s.pane != 1 || s.file.path != "b.txt" || s.panes[0].path != "a.txt" {
		t.Fatalf("panes %+v active %d showing %q", s.panes, s.pane, s.file.path)
	}
	if f := s.files["a.txt"]; f == nil || !f.ready() {
		t.Fatal("the inactive pane's file did not load")
	}
	// Pages are not kept: Settings does not come back.
	d.Send(cmdChord(','))
	d.Send(flatte.QuitRequest{})
	d = launch(t, root)
	if slices.ContainsFunc(d.State().tabs, func(t editorTab) bool { return isPage(t.path) }) {
		t.Fatalf("a page came back: %v", tabPaths(d.State()))
	}
}

func TestTerminalsComeBackAsFreshShells(t *testing.T) {
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	sub := t.TempDir()
	abs, _ := filepath.Abs(root)
	restore.Save(dir, abs, restore.Workspace{TermOpen: true, Term: 1,
		Terms: []restore.Term{{Dir: abs}, {Dir: sub, Label: "agent"}}})
	// Shells are started where they were (not run: a test cannot hold
	// their output streams open).
	var dirs []string
	old := startTerm
	startTerm = func(_ []string, dir string, _ []string, _, _ int, _ *term.Queue) (*term.Proc, error) {
		dirs = append(dirs, dir)
		return nil, errors.New("not in tests")
	}
	t.Cleanup(func() { startTerm = old })
	d := launch(t, root)
	s := d.State()
	if !slices.Equal(dirs, []string{abs, sub}) || len(s.terms.list) != 2 || !s.terms.open || s.terms.cur != 1 {
		t.Fatalf("started in %v: %d terminals, open %v, current %d", dirs, len(s.terms.list), s.terms.open, s.terms.cur)
	}
	if tm := s.terms.list[1]; tm.dir != sub || tm.label != "agent" {
		t.Fatalf("second terminal: dir %q label %q", tm.dir, tm.label)
	}
	// A running terminal is kept; one that ended is not.
	s.terms.list[0].exited = false
	if w := s.snapshot(); len(w.Terms) != 1 || w.Terms[0].Dir != abs {
		t.Fatalf("snapshot terms %+v", w.Terms)
	}
}

func TestOpeningAnotherFolderKeepsTheEditsOfThisOne(t *testing.T) {
	withState(t)
	a := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	b := restoreRoot(t, map[string]string{"b.txt": "b\n"})
	// Switches arrive on F12 (the Open Folder dialog cannot run in tests).
	var to string
	app := App(New(a))
	handle := app.Handle
	app.Handle = func(s *State, ev flatte.Event, fx flatte.Effects[State]) {
		if k, ok := ev.(flatte.KeyEvent); ok && k.Key == flatte.KeyF12 {
			s.requestSwitch(to, "", fx)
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
