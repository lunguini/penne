package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/restore"
)

// otherProject is a second workspace outside the first.
func otherProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "other.go"), []byte("package other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestOpenFileInsideTheWorkspace(t *testing.T) {
	t.Parallel()
	d, root := editing(t, "long.txt")
	openVia(t, d, false, filepath.Join(root, "README.md"))
	s := d.State()
	if s.currentFile().path != "README.md" || !s.currentFile().ready() || s.tree.CursorID() != "README.md" {
		t.Fatalf("opened %q ready=%v cursor=%q", s.currentFile().path, s.currentFile().ready(), s.tree.CursorID())
	}
	if !strings.HasSuffix(s.root, filepath.Base(root)) {
		t.Fatalf("root changed to %q", s.root)
	}
}

func TestOpenFolderSwitchesTheWorkspace(t *testing.T) {
	t.Parallel()
	d, root := editing(t, "long.txt")
	other := otherProject(t)
	openVia(t, d, true, other)
	s := d.State()
	// The tree and the tabs are the new folder's workspace's.
	if s.root != other || s.scanning || len(s.files) != 0 || s.currentFile().path != "" {
		t.Fatalf("root=%q scanning=%v files=%d file=%q", s.root, s.scanning, len(s.files), s.currentFile().path)
	}
	if findEntryPath(s.entries, "long.txt") != nil || !strings.Contains(frameText(d.Frame()), "other.go") {
		t.Fatal("the new folder's tree did not replace the original")
	}
	// The folder left comes back with its tab.
	openVia(t, d, true, root)
	if s.currentFile().path != "long.txt" || !s.currentFile().ready() {
		t.Fatalf("back in the first folder: file=%q", s.currentFile().path)
	}
}

func TestOpenFileElsewhereOpensBesideTheWorkspace(t *testing.T) {
	t.Parallel()
	d, _ := editing(t, "long.txt")
	other := otherProject(t)
	openVia(t, d, false, filepath.Join(other, "other.go"))
	s := d.State()
	if s.root == other || s.currentFile().path != realPath(filepath.Join(other, "other.go")) || !s.currentFile().ready() || s.focused() != PaneEditor {
		t.Fatalf("root=%q file=%q ready=%v focus=%v", s.root, s.currentFile().path, s.currentFile().ready(), s.focused())
	}
}

func TestNewAtAFileOpensIt(t *testing.T) {
	t.Parallel()
	other := otherProject(t)
	d := flatest.Start(App(testStateAt(t, filepath.Join(other, "other.go"))), 120)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	if s.root != other || s.currentFile().path != "other.go" || !s.currentFile().ready() {
		t.Fatalf("root=%q file=%q ready=%v", s.root, s.currentFile().path, s.currentFile().ready())
	}
}

func TestOpenFolderAsksAboutUnsavedChanges(t *testing.T) {
	t.Parallel()
	d, root := editing(t, "long.txt", stateOff())
	s := d.State()
	typeText(d, "x")
	other := otherProject(t)

	d.Send(cmdKey('o', flatte.ModShift))
	d.Answer(flatte.DialogResult{Paths: []string{other}})
	dlg, ok := d.Dialog()
	if !ok || dlg.Alert == nil || !strings.Contains(dlg.Alert.Title, "before opening") {
		t.Fatalf("no unsaved-changes alert: %+v", dlg)
	}
	d.Answer(flatte.DialogResult{Button: quitCancel})
	if s.root == other || !s.currentFile().doc.Dirty() {
		t.Fatal("Cancel still switched")
	}

	d.Send(cmdKey('o', flatte.ModShift))
	d.Answer(flatte.DialogResult{Paths: []string{other}})
	d.Answer(flatte.DialogResult{Button: quitSaveAll})
	d.Settle()
	if s.root != other {
		t.Fatalf("Save All did not switch: root=%q", s.root)
	}
	b, _ := os.ReadFile(filepath.Join(root, "long.txt"))
	if !strings.HasPrefix(string(b), "x") {
		t.Fatalf("not saved before switching: %q", string(b[:10]))
	}
}

func TestOpenFolderDiscardingChanges(t *testing.T) {
	t.Parallel()
	d, root := editing(t, "long.txt", stateOff())
	s := d.State()
	typeText(d, "x")
	other := otherProject(t)
	d.Send(cmdKey('o', flatte.ModShift))
	d.Answer(flatte.DialogResult{Paths: []string{other}})
	d.Answer(flatte.DialogResult{Button: quitDiscard})
	d.Settle()
	if s.root != other {
		t.Fatal("Don't Save did not switch")
	}
	if b, _ := os.ReadFile(filepath.Join(root, "long.txt")); strings.HasPrefix(string(b), "x") {
		t.Fatal("discarded changes were written")
	}
}

func TestOpenCancelledChangesNothing(t *testing.T) {
	t.Parallel()
	d, root := editing(t, "long.txt")
	d.Send(cmdKey('o'))
	d.Answer(flatte.DialogResult{})
	if s := d.State(); s.currentFile().path != "long.txt" || !strings.HasSuffix(s.root, filepath.Base(root)) {
		t.Fatalf("cancel changed state: %q %q", s.root, s.currentFile().path)
	}
}

func TestWithin(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		root, p, rel string
		ok           bool
	}{
		{"/a/b", "/a/b/c.go", "c.go", true},
		{"/a/b", "/a/b/d/e.go", "d/e.go", true},
		{"/a/b", "/a/b", "", false},
		{"/a/b", "/a/bc/x.go", "", false},
		{"/a/b", "/a/x.go", "", false},
		{"/a/b", "/a/b/..x/y", "..x/y", true},
	} {
		rel, ok := within(c.root, c.p)
		if rel != c.rel || ok != c.ok {
			t.Errorf("within(%q, %q) = %q, %v; want %q, %v", c.root, c.p, rel, ok, c.rel, c.ok)
		}
	}
}

// A file given on the command line opens in its repository, the tree
// showing it, though it is folders deep.
// A file given on the command line opens in the light editor, in its
// own folder; Open Folder as Project starts at its repository.
func TestNewAtAFileOpensTheLightEditor(t *testing.T) {
	t.Parallel()
	repo := realPath(t.TempDir())
	deep := filepath.Join(repo, "docs", "notes")
	for _, dir := range []string{filepath.Join(repo, ".git"), deep} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(deep, "plan.md"), []byte("# Plan\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := flatest.Start(App(testStateAt(t, filepath.Join(deep, "plan.md"))), 120)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	if !s.light || s.root != deep || s.currentFile().path != "plan.md" || !s.currentFile().ready() {
		t.Fatalf("light=%v root=%q file=%q ready=%v", s.light, s.root, s.currentFile().path, s.currentFile().ready())
	}
	d.Send(menuEvent(mOpenAsProject))
	if dlg, ok := d.Dialog(); !ok || dlg.Open == nil || dlg.Open.Directory != repo {
		t.Fatalf("Open Folder as Project at %+v, want %q", dlg, repo)
	}
}

// A repository at the home folder (dotfiles) is not a file's project: its
// own folder is.
func TestProjectOfStopsAtHome(t *testing.T) {
	t.Parallel()
	home := realPath(t.TempDir())
	dir := filepath.Join(home, "notes")
	for _, d := range []string{filepath.Join(home, ".git"), dir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(dir, "a.md")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := projectOf(file, home); got != dir {
		t.Fatalf("projectOf = %q, want the file's folder %q", got, dir)
	}
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := projectOf(filepath.Join(dir, "a.md"), home); got != dir {
		t.Fatalf("a repository under home: %q", got)
	}
}

// Penne started with a file opens the light editor, which leaves the
// session kept for the last workspace as it was.
func TestFileLaunchLeavesTheSessionAlone(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	state := stateAt(dir)
	a, b := otherProject(t), otherProject(t)
	d := launch(t, a, state)
	openAll(t, d, "other.go")
	d.Send(flatte.QuitRequest{})
	d = flatest.Start(App(testStateAt(t, filepath.Join(b, "other.go"), state)), 120)
	d.Settle()
	if s := d.State(); !s.light || s.currentFile().path != "other.go" {
		t.Fatalf("light %v shown %q", s.light, s.currentFile().path)
	}
	d.Send(flatte.QuitRequest{})
	d.Close()
	if got, _ := restore.Last(dir); got.Root != realPath(a) && got.Root != a {
		t.Fatalf("Last = %+v, want %q", got, a)
	}
	d = launch(t, a, state)
	requireSessionTabs(t, d.State(), realPath(filepath.Join(a, "other.go")))
}

// A path under the home folder the deps name is written ~/…; others, and
// the home folder's sibling with its name as a prefix, stay whole.
func TestTildePathUsesTheDepsHome(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	home := filepath.Join(string(filepath.Separator), "Users", "me")
	s.deps.homeDir = func() (string, error) { return home, nil }
	for p, want := range map[string]string{
		filepath.Join(home, "proj", "a.go"): "~" + string(filepath.Separator) + filepath.Join("proj", "a.go"),
		home + "2":                          home + "2",
		filepath.Join(string(filepath.Separator), "tmp", "x"): filepath.Join(string(filepath.Separator), "tmp", "x"),
	} {
		if got := s.tildePath(p); got != want {
			t.Errorf("tildePath(%q) = %q, want %q", p, got, want)
		}
	}
	s.deps.homeDir = func() (string, error) { return "", errors.New("no home") }
	if p := filepath.Join(home, "a"); s.tildePath(p) != p {
		t.Errorf("with no home: %q", s.tildePath(p))
	}
}
