//go:build !windows

package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/flatte/flatui/layout"
)

func chooseRow(t *testing.T, d *flatest.Driver[State], id string) {
	t.Helper()
	s := d.State()
	s.reveal(id)
	if s.tree.CursorID() != id {
		t.Fatalf("%s is not in the tree: at %q", id, s.tree.CursorID())
	}
	s.focus.Select(int(PaneTree))
	d.Send(flatte.FocusEvent{Focused: true})
	d.Settle()
}

// The title, branch, new terminals, agents and change lists are the chosen
// project's: an added folder, or a repository within one.
func TestTheWindowFollowsTheProjectChosen(t *testing.T) {
	realBranches(t)
	noShells(t)
	withState(t)
	root := gitWorkspace(t, map[string]string{"a.txt": "a\n"}, nil)
	other := gitWorkspace(t, map[string]string{"b.txt": "b\n"}, map[string]string{"b.txt": "changed\n"})
	other, _ = filepath.EvalSymlinks(other)
	gitIn(t, other, "checkout", "-q", "-b", "feat/other")
	plain, _ := filepath.EvalSymlinks(t.TempDir())
	plain = filepath.Join(plain, "notes")
	os.MkdirAll(filepath.Join(plain, "inner"), 0o755)
	os.WriteFile(filepath.Join(plain, "n.txt"), []byte("n\n"), 0o644)
	gitIn(t, filepath.Join(plain, "inner"), "init", "-q", "-b", "nested")
	os.WriteFile(filepath.Join(plain, "inner", "x.txt"), []byte("x\n"), 0o644)

	d := launch(t, root)
	d.Resize(160, 50)
	s := d.State()
	t.Cleanup(s.closeAllTerminals)
	abs := s.rootAbs()
	if s.project() != abs || s.branches.info.Branch != "main" && s.branches.info.Branch != "master" {
		t.Fatalf("alone: %s on %q", s.project(), s.branches.info.Branch)
	}
	mine := s.branches.info.Branch
	d.Send(flatte.MenuEvent{ID: actAddFolder + actSep + other})
	d.Settle()
	d.Send(flatte.MenuEvent{ID: actAddFolder + actSep + plain})
	d.Settle()

	chooseRow(t, d, other)
	if s.project() != other || s.branches.info.Branch != "feat/other" || !strings.HasPrefix(s.title(), filepath.Base(other)) {
		t.Fatalf("the other repo: %s on %q, title %q", s.project(), s.branches.info.Branch, s.title())
	}
	if !strings.Contains(frameText(d.Frame()), "feat/other") {
		t.Error("its branch is not in the title bar")
	}
	d.Send(flatte.MenuEvent{ID: mNewTerm})
	d.Settle()
	if tm := s.terms.current(); tm == nil || tm.dir != other {
		t.Fatalf("new terminal: %+v", tm)
	}
	d.Send(flatte.MenuEvent{ID: mNewAgent})
	d.Settle()
	if tm := s.terms.current(); tm.dir != other {
		t.Errorf("new agent in %s", tm.dir)
	}
	d.Send(flatte.MenuEvent{ID: mChangedFiles})
	d.Settle()
	if cl := s.shownChanges(); cl == nil || cl.dir != other || len(cl.rows) != 1 {
		t.Errorf("changed files: %+v", cl)
	}

	chooseRow(t, d, plain+"/n.txt")
	if s.project() != plain || s.branches.info.Top != "" {
		t.Errorf("a plain folder: %s, repository %q", s.project(), s.branches.info.Top)
	}
	chooseRow(t, d, plain+"/inner/x.txt")
	if s.project() != plain+"/inner" || s.branches.info.Branch != "nested" {
		t.Errorf("a repository in it: %s on %q", s.project(), s.branches.info.Branch)
	}
	chooseRow(t, d, rootID)
	if s.project() != abs || s.branches.info.Branch != mine {
		t.Errorf("back: %s on %q", s.project(), s.branches.info.Branch)
	}
	// Showing another project's file turns to it too; removing its folder
	// turns back.
	s.focus.Select(int(PaneTree))
	chooseRow(t, d, other+"/b.txt")
	chooseRow(t, d, "a.txt")
	d.Send(flatte.MenuEvent{ID: actOpen + actSep + other + "/b.txt"})
	d.Settle()
	if s.project() != other {
		t.Errorf("opening its file: %s", s.project())
	}
	d.Send(flatte.MenuEvent{ID: actRemoveFolder + actSep + other})
	d.Settle()
	if want, _ := s.projectOf(s.tree.CursorID()); s.project() != want || want == other { // where the selection went
		t.Errorf("after it left the tree: %s, selected %s", s.project(), want)
	}
}

// Repositories carry their own icon; folders do not.
func TestRepositoriesAreMarkedInTheTree(t *testing.T) {
	withState(t)
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "plain"), 0o755)
	os.WriteFile(filepath.Join(root, "plain", "p.txt"), nil, 0o644)
	os.MkdirAll(filepath.Join(root, "repo"), 0o755)
	os.WriteFile(filepath.Join(root, "repo", "r.txt"), nil, 0o644)
	gitIn(t, filepath.Join(root, "repo"), "init", "-q")
	os.MkdirAll(filepath.Join(root, "linked"), 0o755)
	os.WriteFile(filepath.Join(root, "linked", ".git"), []byte("gitdir: elsewhere\n"), 0o644)
	d := launch(t, root)
	s := d.State()
	if !s.repos["repo"] || !s.repos["linked"] || s.repos["plain"] {
		t.Fatalf("repos %v", s.repos)
	}
	for _, row := range s.tree.VisibleRows() {
		n := s.treeRowNode(row, treeRowPrefix, "", true, true).(layout.Row)
		branch := false
		for _, k := range n.Children {
			if i, ok := k.(layout.Icon); ok && i.Name == layout.IconBranch {
				branch = true
			}
		}
		if branch != s.repos[row.ID] {
			t.Errorf("%s: branch icon %v", row.ID, branch)
		}
	}
	if !strings.Contains(frameText(d.Frame()), "⎇") {
		t.Error("no mark in a terminal")
	}
	// One that becomes a repository is marked.
	gitIn(t, filepath.Join(root, "plain"), "init", "-q")
	d.Advance(treeWatchEvery)
	d.Settle()
	if !s.repos["plain"] {
		t.Error("a new repository is not marked")
	}
}

// A branch question stays about its own repository.
func TestAnOpenBranchPopoverKeepsItsRepository(t *testing.T) {
	realBranches(t)
	withState(t)
	root := gitWorkspace(t, map[string]string{"a.txt": "a\n"}, nil)
	other := gitWorkspace(t, map[string]string{"b.txt": "b\n"}, nil)
	other, _ = filepath.EvalSymlinks(other)
	gitIn(t, other, "checkout", "-q", "-b", "feat/other")
	d := launch(t, root)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: actAddFolder + actSep + other})
	d.Settle()
	chooseRow(t, d, "a.txt")
	top := s.branches.info.Top
	d.Send(flatte.MenuEvent{ID: mBranches})
	d.Settle()
	chooseRow(t, d, other)
	if s.branches.info.Top != top {
		t.Fatalf("the open popover turned to %s", s.branches.info.Top)
	}
	d.Send(key(flatte.KeyEscape))
	d.Settle()
	if s.branches.info.Branch != "feat/other" {
		t.Fatalf("closed: on %q", s.branches.info.Branch)
	}
}

// The first click on a repository chooses it; only a click on the chosen one
// opens or closes it. A folder opens on the first.
func TestAProjectFoldsFromItsChevronOrADoubleClick(t *testing.T) {
	withState(t)
	root := t.TempDir()
	for _, dir := range []string{"plain", "repo"} {
		os.MkdirAll(filepath.Join(root, dir), 0o755)
		os.WriteFile(filepath.Join(root, dir, "f.txt"), nil, 0o644)
	}
	gitIn(t, filepath.Join(root, "repo"), "init", "-q")
	d := launch(t, root)
	d.Resize(160, 50)
	s := d.State()
	clickRow := func(id string, clicks int) {
		t.Helper()
		// The rows start below the pane's header.
		pane, at := s.rects[idTreePane], -1
		for i, row := range s.tree.VisibleRows() {
			if row.ID == id {
				at = i
			}
		}
		if at < 0 || !strings.Contains(treeLines(d, pane, at+2)[at+1], id) {
			t.Fatalf("no row %s", id)
		}
		m := click(pane.X+6, pane.Y+1+at)
		m.Clicks = clicks
		d.Send(m)
		d.Settle()
	}

	clickRow("plain", 1)
	if !s.expanded("plain") {
		t.Error("a folder did not open on the first click")
	}
	clickRow("repo", 1)
	if s.expanded("repo") || s.tree.CursorID() != "repo" || s.project() != filepath.Join(s.rootAbs(), "repo") {
		t.Fatalf("first click: open %v, at %q, project %s", s.expanded("repo"), s.tree.CursorID(), s.project())
	}
	// Its name only selects it, however often it is clicked.
	clickRow("repo", 1)
	if s.expanded("repo") {
		t.Fatal("a single click on a project's name opened it")
	}
	// A double click opens and closes it.
	clickRow("repo", 2)
	if !s.expanded("repo") {
		t.Fatal("a double click did not open it")
	}
	clickRow("repo", 1)
	clickRow("repo", 2)
	if s.expanded("repo") {
		t.Fatal("a double click did not close it")
	}
	// Its chevron folds it with one click, without choosing it.
	clickRow("plain", 1)
	x, y := textAt(t, d, "▸ repo")
	d.Send(click(x, y))
	d.Settle()
	if !s.expanded("repo") || s.tree.CursorID() != "plain" {
		t.Fatalf("chevron: open %v, at %q", s.expanded("repo"), s.tree.CursorID())
	}
	x, y = textAt(t, d, "▾ repo")
	d.Send(click(x, y))
	d.Settle()
	if s.expanded("repo") {
		t.Fatal("the chevron did not close it")
	}
}

// The tree's bold row is the window's project, whichever row is selected.
func TestTheProjectsRowIsBold(t *testing.T) {
	withState(t)
	root := t.TempDir()
	for _, dir := range []string{"one", "two"} {
		os.MkdirAll(filepath.Join(root, dir), 0o755)
		os.WriteFile(filepath.Join(root, dir, "f.txt"), nil, 0o644)
		gitIn(t, filepath.Join(root, dir), "init", "-q")
	}
	other, _ := filepath.EvalSymlinks(t.TempDir())
	os.WriteFile(filepath.Join(other, "o.txt"), nil, 0o644)
	d := launch(t, root)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: actAddFolder + actSep + other})
	d.Settle()
	bold := func() (out []string) {
		for _, row := range s.tree.VisibleRows() {
			for _, k := range s.treeRowNode(row, treeRowPrefix, s.tree.CursorID(), true, true).(layout.Row).Children {
				if l, ok := k.(layout.Label); ok && l.Text == row.Label && l.Style.Role == layout.TextStrong {
					out = append(out, row.ID)
				}
			}
		}
		return out
	}
	for _, c := range [][2]string{{"one", "one"}, {"two/f.txt", "two"}, {rootID, rootID}, {other + "/o.txt", other}} {
		chooseRow(t, d, c[0])
		if got := bold(); len(got) != 1 || got[0] != c[1] {
			t.Errorf("at %s: bold %q, want %q", c[0], got, c[1])
		}
	}
}
