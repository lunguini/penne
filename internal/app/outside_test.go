package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/term"
)

func TestOutsideFileOpensEditsSavesAndDiffs(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := gitWorkspace(t, map[string]string{"a.txt": "a\n"}, nil)
	lib, _ := filepath.EvalSymlinks(gitWorkspace(t, map[string]string{"sub/x.txt": "one\ntwo\nthree\n"}, nil))
	x := filepath.Join(lib, "sub", "x.txt")
	d := launch(t, root, stateAt(dir))
	d.Resize(160, 40)
	s := d.State()
	s.jumps = map[string]place{x: {path: x, line: 2, col: 2}}
	openVia(t, d, false, x) // File ▸ Open does not leave the workspace
	if s.root != root || s.currentFile().path != x || !s.currentFile().ready() {
		t.Fatalf("root %q shows %q ready %v", s.root, s.currentFile().path, s.currentFile().ready())
	}
	if c := s.currentFile().doc.Cursor(); c.Line != 1 || c.Col != 1 {
		t.Errorf("cursor %v, want 1,1", c)
	}
	if got, want := s.tabName(x), "x.txt · "+filepath.Base(lib); got != want {
		t.Errorf("tab %q, want %q", got, want)
	}
	s.currentFile().doc.SelectAll()
	s.currentFile().doc.Insert("new")
	d.Send(cmdKey('s'))
	d.Settle()
	if b, _ := os.ReadFile(x); string(b) != "new\n" {
		t.Fatalf("saved %q", b)
	}
	d.Send(cmdChord('d', flatte.ModShift))
	d.Settle()
	dv := s.shownDiff()
	if dv == nil || dv.err != nil || len(dv.base.Lines) != 3 || len(dv.work) != 1 {
		t.Fatalf("its diff against its own repository: %+v", dv)
	}
	if got := s.tabName(s.currentFile().path); !strings.Contains(got, filepath.Base(lib)) {
		t.Errorf("diff tab %q", got)
	}
	d.Send(cmdChord('d', flatte.ModShift)) // and back
	d.Settle()
	if s.currentFile().path != x {
		t.Errorf("back to %q", s.currentFile().path)
	}

	// It comes back after a relaunch.
	d.Send(flatte.QuitRequest{})
	d = launch(t, root, stateAt(dir))
	if s = d.State(); s.tabIndex(x) < 0 || s.currentFile().path != x || !s.currentFile().ready() {
		t.Errorf("after a relaunch: %v, shows %q", s.activeTabs(), s.currentFile().path)
	}
}

func TestWorktreeFileSaysItsBranch(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t, map[string]string{"a.txt": "a\n"}, nil)
	root, _ = filepath.EvalSymlinks(root)
	for _, tree := range []string{filepath.Join(t.TempDir(), "wt"), filepath.Join(root, "trees", "in")} {
		branch := "b-" + filepath.Base(tree)
		if out, err := exec.Command("git", "-C", root, "worktree", "add", "-q", "-b", branch, tree).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		p := nameIn(root, filepath.Join(tree, "a.txt"))
		o := originIn(context.Background(), root, p)
		if !o.Linked || o.Branch != branch || o.Repo != filepath.Base(root) {
			t.Errorf("%s: %+v", p, o)
		}
		s := testState(t, root)
		s.files[p] = &openFile{path: p, origin: o}
		if got, want := s.tabName(p), "a.txt · "+filepath.Base(root)+" ⎇ "+branch; got != want {
			t.Errorf("tab %q, want %q", got, want)
		}
	}
	if o := originIn(context.Background(), root, "a.txt"); o.Repo != "" {
		t.Errorf("the workspace's own file: %+v", o)
	}
}

func TestNameIn(t *testing.T) {
	t.Parallel()
	root, out := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(root, "a"), nil, 0o644)
	os.WriteFile(filepath.Join(out, "b"), nil, 0o644)
	os.Symlink(out, filepath.Join(root, "link"))
	os.Symlink(root, filepath.Join(out, "back"))
	for in, want := range map[string]string{
		filepath.Join(root, "a"):         "a",
		filepath.Join(out, "back", "a"):  "a",
		filepath.Join(root, "link", "b"): "link/b",
		filepath.Join(out, "b"):          realPath(filepath.Join(out, "b")),
	} {
		if got := nameIn(root, in); got != want {
			t.Errorf("nameIn(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLinkSearch(t *testing.T) {
	t.Parallel()
	root := gitWorkspace(t, map[string]string{"main.go": "m\n", "deep/in/util.go": "u\n"}, nil)
	lib := gitWorkspace(t, map[string]string{"main.go": "m\n", "window/theme.go": "t\n"}, nil)
	loose := filepath.Join(t.TempDir(), "notes", "n.md")
	os.MkdirAll(filepath.Dir(loose), 0o755)
	os.WriteFile(loose, nil, 0o644)
	look := linkSearch{root: root, bases: []string{root, lib}, repos: []string{root, lib}, files: []string{loose}}
	find := func(l term.Link) (out []string) {
		for _, p := range look.find(context.Background(), []term.Link{l}) {
			if p.line != l.Line {
				t.Errorf("%+v: line %d", l, p.line)
			}
			out = append(out, filepath.Base(filepath.Dir(p.path))+"/"+filepath.Base(p.path))
		}
		return out
	}
	for _, tc := range []struct {
		path string
		want []string
	}{
		{"window/theme.go", []string{"window/theme.go"}},
		{"a/window/theme.go", []string{"window/theme.go"}},
		{"theme.go", []string{"window/theme.go"}},
		{"in/util.go", []string{"in/util.go"}},
		{"notes/n.md", []string{"notes/n.md"}},
		{"main.go", []string{"./main.go", filepath.Base(lib) + "/main.go"}}, // both: the user chooses
		{"window", nil}, // a folder
		{"nothing.go", nil},
		{"../" + filepath.Base(lib) + "/nope", nil},
	} {
		if got := find(term.Link{Path: tc.path, Line: 3}); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.path, got, tc.want)
		}
	}
}

// Opening a file again asks when the disk has another version.
func TestOpenAtChecksTheDisk(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "one\n"})
	d := launch(t, root)
	d.Resize(120, 40)
	openAll(t, d, "a.txt")
	s := d.State()
	again := func() {
		t.Helper()
		s.choosePlace([]place{{path: "a.txt", line: 2}, {path: "b.txt"}})
		if !strings.Contains(frameText(d.Frame()), "Which file?") {
			t.Fatal("no chooser")
		}
		d.Send(key(flatte.KeyHome))
		s.quick.cursor = 0
		d.Send(key(flatte.KeyEnter))
		d.Settle()
	}
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("one\ntwo\n"), 0o644)
	again()
	if s.currentFile().disk == nil || s.currentFile().doc.Lines() != 1 {
		t.Fatalf("a change on disk: asked %v, %d lines", s.currentFile().disk != nil, s.currentFile().doc.Lines())
	}
	press(t, d, idDiskUse)
	if s.currentFile().doc.Lines() != 2 || s.currentFile().doc.Cursor().Line != 1 {
		t.Fatalf("%d lines, cursor %v", s.currentFile().doc.Lines(), s.currentFile().doc.Cursor())
	}
	s.currentFile().doc.Insert("mine")
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("other\n"), 0o644)
	again()
	if s.currentFile().disk == nil || !strings.Contains(s.currentFile().doc.Line(1), "mine") {
		t.Fatal("unsaved edits: not asked, or replaced")
	}
}
