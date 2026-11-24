package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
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

// openVia asks for the open dialog with ⌘O (or ⇧⌘O for folders) and
// answers it with path.
func openVia(t *testing.T, d *flatest.Driver[State], folders bool, path string) {
	t.Helper()
	k := cmdKey('o')
	if folders {
		k = cmdKey('o', flatte.ModShift)
	}
	d.Send(k)
	dlg, ok := d.Dialog()
	if !ok || dlg.Open == nil || dlg.Open.Folders != folders {
		t.Fatalf("no open dialog (folders=%v): %+v", folders, dlg)
	}
	d.Answer(flatte.DialogResult{Paths: []string{path}})
	d.Settle()
}

func TestOpenFileInsideTheWorkspace(t *testing.T) {
	d, root := editing(t, "long.txt")
	openVia(t, d, false, filepath.Join(root, "README.md"))
	s := d.State()
	if s.file.path != "README.md" || !s.file.ready() || s.tree.CursorID() != "README.md" {
		t.Fatalf("opened %q ready=%v cursor=%q", s.file.path, s.file.ready(), s.tree.CursorID())
	}
	if !strings.HasSuffix(s.root, filepath.Base(root)) {
		t.Fatalf("root changed to %q", s.root)
	}
}

func TestOpenFolderSwitchesTheWorkspace(t *testing.T) {
	d, _ := editing(t, "long.txt")
	other := otherProject(t)
	openVia(t, d, true, other)
	s := d.State()
	if s.root != other || s.scanning || len(s.files) != 0 || s.file.path != "" {
		t.Fatalf("root=%q scanning=%v files=%d file=%q", s.root, s.scanning, len(s.files), s.file.path)
	}
	if f := frameText(d.Frame()); !strings.Contains(f, "other.go") || strings.Contains(f, "long.txt") {
		t.Fatalf("tree not replaced:\n%s", f)
	}
}

func TestOpenFileElsewhereOpensBesideTheWorkspace(t *testing.T) {
	d, _ := editing(t, "long.txt")
	other := otherProject(t)
	openVia(t, d, false, filepath.Join(other, "other.go"))
	s := d.State()
	if s.root == other || s.file.path != realPath(filepath.Join(other, "other.go")) || !s.file.ready() || s.focused() != PaneEditor {
		t.Fatalf("root=%q file=%q ready=%v focus=%v", s.root, s.file.path, s.file.ready(), s.focused())
	}
}

func TestNewAtAFileOpensIt(t *testing.T) {
	other := otherProject(t)
	d := flatest.Start(App(NewAt(filepath.Join(other, "other.go"))), 120)
	t.Cleanup(d.Close)
	d.Settle()
	s := d.State()
	if s.root != other || s.file.path != "other.go" || !s.file.ready() {
		t.Fatalf("root=%q file=%q ready=%v", s.root, s.file.path, s.file.ready())
	}
}

func TestOpenFolderAsksAboutUnsavedChanges(t *testing.T) {
	d, root := editing(t, "long.txt")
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
	if s.root == other || !s.file.doc.Dirty() {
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
	d, root := editing(t, "long.txt")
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
	d, root := editing(t, "long.txt")
	d.Send(cmdKey('o'))
	d.Answer(flatte.DialogResult{})
	if s := d.State(); s.file.path != "long.txt" || !strings.HasSuffix(s.root, filepath.Base(root)) {
		t.Fatalf("cancel changed state: %q %q", s.root, s.file.path)
	}
}

func TestWithin(t *testing.T) {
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
