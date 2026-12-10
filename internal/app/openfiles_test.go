package app

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
)

// openFilesEvent is the system asking Penne to open paths (Finder, the
// Dock, `open -a Penne`).
func openFilesEvent(paths ...string) flatte.OpenFilesEvent {
	return flatte.OpenFilesEvent{Paths: paths}
}

// noKeptState makes the workspace state impossible to keep, so leaving a
// workspace with unsaved edits would lose them.
func noKeptState(d *deps) {
	d.stateDir = func() (string, error) { return "", errors.New("no state in this test") }
}

func TestOpenFilesInTheWorkspaceOpenAsTabs(t *testing.T) {
	t.Parallel()
	root := realPath(restoreRoot(t, map[string]string{"a.txt": "a\n", "sub/b.md": "# b\n"}))
	d := openWorkspace(t, root, 160)
	d.Send(openFilesEvent(filepath.Join(root, "a.txt"), filepath.Join(root, "sub", "b.md")))
	d.Settle()
	s := d.State()
	if s.root != root || tabPaths(s) != "a.txt sub/b.md" || s.currentFile().path != "sub/b.md" {
		t.Fatalf("root %q tabs %q active %q", s.root, tabPaths(s), s.currentFile().path)
	}
}

// Files a launch was asked to open arrive with the first events, before
// the workspace scan and the restored session land: they open once both
// have.
func TestOpenFilesAtLaunchWaitForTheScan(t *testing.T) {
	t.Parallel()
	root := realPath(restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"}))
	d := flatest.Start(App(testState(t, root)), 160)
	t.Cleanup(d.Close)
	d.Send(openFilesEvent(filepath.Join(root, "a.txt"), filepath.Join(root, "b.txt")))
	d.Settle()
	s := d.State()
	if tabPaths(s) != "a.txt b.txt" || s.currentFile().path != "b.txt" {
		t.Fatalf("tabs %q active %q", tabPaths(s), s.currentFile().path)
	}
}

func TestOpenFileElsewhereOpensItsProject(t *testing.T) {
	t.Parallel()
	root := realPath(restoreRoot(t, map[string]string{"a.txt": "a\n"}))
	other := realPath(restoreRoot(t, map[string]string{"notes/c.md": "# c\n", ".git/HEAD": "ref: refs/heads/main\n"}))
	d := openWorkspace(t, root, 160)
	d.Send(openFilesEvent(filepath.Join(other, "notes", "c.md")))
	d.Settle()
	s := d.State()
	if s.root != other || tabPaths(s) != "notes/c.md" || s.currentFile().path != "notes/c.md" {
		t.Fatalf("root %q tabs %q active %q, want the file in %q", s.root, tabPaths(s), s.currentFile().path, other)
	}
}

// Opening another project would lose unsaved edits it cannot keep: the
// file opens on its own beside this workspace instead, with no question.
func TestOpenFileElsewhereWithUnsavedEditsOpensOnItsOwn(t *testing.T) {
	t.Parallel()
	root := realPath(restoreRoot(t, map[string]string{"a.txt": "a\n"}))
	other := realPath(restoreRoot(t, map[string]string{"c.md": "# c\n"}))
	d := openWorkspace(t, root, 160, noKeptState)
	selectPath(t, d, "a.txt")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	typeText(d, "Z")
	c := filepath.Join(other, "c.md")
	d.Send(openFilesEvent(c))
	d.Settle()
	s := d.State()
	if _, asked := d.Dialog(); asked || s.root != root || s.currentFile().path != c || !s.files["a.txt"].doc.Dirty() {
		t.Fatalf("asked %v root %q active %q tabs %q", asked, s.root, s.currentFile().path, tabPaths(s))
	}
}

func TestOpenFolderBecomesTheWorkspace(t *testing.T) {
	t.Parallel()
	root := realPath(restoreRoot(t, map[string]string{"a.txt": "a\n"}))
	other := realPath(restoreRoot(t, map[string]string{"c.md": "# c\n"}))
	d := openWorkspace(t, root, 160)
	d.Send(openFilesEvent(other))
	d.Settle()
	if s := d.State(); s.root != other || !treeHas(s, "c.md") {
		t.Fatalf("root %q, want %q", s.root, other)
	}
}

// A launch from Finder with a file in another project opens that project
// rather than the one restored last, whose kept edits stay kept (the
// session's tabs come along, as with any switch).
func TestLaunchWithAFileElsewhereWinsOverTheLastProject(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	last := realPath(restoreRoot(t, map[string]string{"a.txt": "a\n"}))
	kept := keptState(t, dir, last)
	other := realPath(restoreRoot(t, map[string]string{"c.md": "# c\n"}))
	d := flatest.Start(App(testState(t, last, stateAt(dir))), 160)
	t.Cleanup(d.Close)
	d.Send(openFilesEvent(filepath.Join(other, "c.md")))
	d.Settle()
	s := d.State()
	if s.root != other || s.currentFile().path != "c.md" {
		t.Fatalf("root %q tabs %q, want c.md in %q", s.root, tabPaths(s), other)
	}
	if got := kept(); got != "PRECIOUS" {
		t.Fatalf("the last project's unsaved edit = %q", got)
	}
}

// A path from outside is looked at off the loop (a network volume can
// take seconds), and paths open in the order they came.
func TestOpenFilesLookOffTheLoopInOrder(t *testing.T) {
	t.Parallel()
	root := realPath(restoreRoot(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"}))
	d := openWorkspace(t, root, 160)
	s := d.State()
	fx, bodies := queuedEffects(t, s)
	s.openFiles([]string{filepath.Join(root, "b.txt"), filepath.Join(root, "missing.txt"), filepath.Join(root, "a.txt")}, fx)
	if len(*bodies) != 1 || s.notice != "" || tabPaths(s) != "" {
		t.Fatalf("looked on the loop: %d queued, notice %q, tabs %q", len(*bodies), s.notice, tabPaths(s))
	}
	runQueued(bodies)
	d.Settle()
	if tabPaths(s) != "b.txt a.txt" || !strings.Contains(s.notice, "missing.txt") {
		t.Fatalf("tabs %q notice %q", tabPaths(s), s.notice)
	}
}
