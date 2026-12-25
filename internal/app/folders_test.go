package app

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/vcs"
	"github.com/lunguini/penne/internal/workspace"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
)

func TestAddFolderBrowsesAnotherProject(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	root := gitWorkspace(t, map[string]string{"a.txt": "a\n", "sub/b.txt": "b\n"}, nil)
	lib := realPath(gitWorkspace(t, map[string]string{"x.txt": "x\n", "deep/in/theme.txt": "t\n"}, nil))
	d := launch(t, root, stateAt(dir))
	d.Resize(160, 40)
	s := d.State()
	if s.isSection(rootID) || !hasRow(s, "a.txt") {
		t.Fatal("one folder has a section")
	}
	d.Send(flatte.MenuEvent{ID: mAddFolder})
	d.Answer(flatte.DialogResult{Paths: []string{lib}})
	d.Settle()
	if len(s.folders) != 1 || s.root != root || !hasRow(s, rootID) || !hasRow(s, "a.txt") || !hasRow(s, lib) || !hasRow(s, lib+"/x.txt") {
		t.Fatalf("folders %d, rows %v", len(s.folders), rowIDs(s))
	}
	// A file opens from it; so does one deep inside, shown in the tree.
	s.selectTreeID(lib + "/x.txt")
	s.focus.Select(int(PaneTree))
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.currentFile().path != lib+"/x.txt" || !s.currentFile().ready() {
		t.Fatalf("opened %q", s.currentFile().path)
	}
	s.openAt(place{path: lib + "/deep/in/theme.txt"}, flatte.Effects[State]{})
	pick(t, d, tabPrefix+"1", "Show in Projects")
	if s.tree.CursorID() != lib+"/deep/in/theme.txt" {
		t.Errorf("cursor %q", s.tree.CursorID())
	}
	s.reveal("sub/b.txt")
	if s.tree.CursorID() != "sub/b.txt" {
		t.Errorf("the workspace's own: cursor %q", s.tree.CursorID())
	}

	if got := s.trail(lib + "/deep/in/theme.txt"); got != filepath.Base(lib)+"/deep/in" {
		t.Errorf("breadcrumb %q", got)
	}
	s.files["/x/y"] = fileAt("/x/y")
	if got := s.trail("/x/y"); got != "/x" {
		t.Errorf("breadcrumb of a file in no project %q", got)
	}
	delete(s.files, "/x/y")

	// Go to File covers it, by "folder: path".
	s.openQuick()
	label := filepath.Base(lib) + ": deep/in/theme.txt"
	i := slices.IndexFunc(s.quick.candidates(), func(file quickCandidate) bool { return file.label == label })
	if i < 0 {
		t.Fatalf("go to file: %v", s.quick.candidates())
	}
	if hits := rankQuick(s.quick.candidates(), "theme"); len(hits) == 0 || hits[0].quickCandidate != s.quick.candidates()[i] {
		t.Errorf("hits %v", hits)
	}
	query := "deep/in/theme.txt"
	s.quick.query.InsertText(query)
	result := rankQuickEntries(s.quick.candidates(), s.quick.catalog, query, false)
	s.quick.hits, s.quick.entries, s.quick.message = result.hits, result.entries, result.message
	s.quick.rankedQ = query
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if s.currentFile().path != lib+"/deep/in/theme.txt" {
		t.Errorf("went to %q", s.currentFile().path)
	}

	// Once each, whatever is asked.
	for _, p := range []string{lib, lib + "/deep", root, filepath.Join(root, "sub"), filepath.Dir(root)} {
		s.addFolder(p, "", flatte.Effects[State]{})
		if len(s.folders) != 1 || s.notice == "" {
			t.Errorf("added %s: %d folders", p, len(s.folders))
		}
	}

	// It comes back, and goes when removed; its tabs stay.
	d.Send(flatte.QuitRequest{})
	d = launch(t, root, stateAt(dir))
	s = d.State()
	if len(s.folders) != 1 || !s.folders[0].scanned || !hasRow(s, lib) {
		t.Fatalf("after a relaunch: %d folders, rows %v", len(s.folders), rowIDs(s))
	}
	tabs := len(s.activeTabs())
	pick(t, d, treeRowPrefix+lib, "Remove from Files")
	if len(s.folders) != 0 || hasRow(s, lib) || hasRow(s, rootID) || len(s.activeTabs()) != tabs {
		t.Errorf("removed: %d folders, rows %v", len(s.folders), rowIDs(s))
	}
}

// An outside file's tab can bring its whole repository into the tree.
func TestShowInFilesAddsTheRepository(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	lib := realPath(gitWorkspace(t, map[string]string{"deep/in/x.txt": "x\n", ".gitignore": "out/\n", "out/gen/y.txt": "y\n"}, nil))
	d := launch(t, root)
	d.Resize(160, 40)
	s := d.State()
	openVia(t, d, false, lib+"/deep/in/x.txt")
	pick(t, d, tabPrefix+"0", "Show in Files")
	if len(s.folders) != 1 || s.folders[0].path != lib || s.tree.CursorID() != lib+"/deep/in/x.txt" {
		t.Fatalf("%d folders, cursor %q", len(s.folders), s.tree.CursorID())
	}
	// Its ignored folders load when opened, as the workspace's do.
	pick(t, d, treeRowPrefix+lib+"/out", "Expand")
	if !hasRow(s, lib+"/out/gen") {
		t.Fatalf("rows %v", rowIDs(s))
	}
	if got := labels(s, treeRowPrefix+lib); !slices.Contains(got, "New Agent Session Here") || !slices.Contains(got, "Show Folder's Changes") {
		t.Errorf("section menu %v", got)
	}
	if !strings.Contains(frameText(d.Frame()), filepath.Base(lib)) {
		t.Error("not on screen")
	}
}

func rowIDs(s *State) (out []string) {
	for _, r := range s.tree.VisibleRows() {
		out = append(out, r.ID)
	}
	return out
}

func hasRow(s *State, id string) bool { return slices.Contains(rowIDs(s), id) }

func TestFolderPickerStartsBesideTheProject(t *testing.T) {
	t.Parallel()
	for dir, want := range map[string]string{"/a/b/proj": "/a/b", "/proj": "/", "/": "/"} {
		if got := besideProject(dir); got != want {
			t.Errorf("besideProject(%q) = %q, want %q", dir, got, want)
		}
	}
	s := &State{}
	if s.filesTitle() != "Files" {
		t.Fatal("one project is not Files")
	}
	s.folders = append(s.folders, nil)
	if s.filesTitle() != "Projects" {
		t.Fatal("two projects are not Projects")
	}
}

func TestAddFolderAddsEveryFolderChosen(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	one, two := realPath(t.TempDir()), realPath(t.TempDir())
	d := launch(t, root)
	s := d.State()
	d.Send(flatte.MenuEvent{ID: mAddFolder})
	dlg, ok := d.Dialog()
	if !ok || dlg.Open == nil || !dlg.Open.Multiple || dlg.Open.Title != "Add Folder to Workspace" || dlg.Open.Directory != filepath.Dir(realPath(s.rootAbs())) && dlg.Open.Directory != filepath.Dir(s.rootAbs()) {
		t.Fatalf("dialog = %+v", dlg.Open)
	}
	d.Answer(flatte.DialogResult{Paths: []string{one, two}})
	d.Settle()
	if len(s.folders) != 2 || s.filesTitle() != "Projects" {
		t.Fatalf("%d folders added", len(s.folders))
	}
}

func TestAWorktreeBesideItsRepositoryIsNamedByItsFolder(t *testing.T) {
	t.Parallel()
	s := &State{root: "/src/project-x"}
	wt := &folder{path: "/src/claude-project-x", origin: vcs.Origin{Linked: true, Top: "/src/claude-project-x", Repo: "project-x", Branch: "fix"}}
	other := &folder{path: "/elsewhere/tool", origin: vcs.Origin{Linked: true, Top: "/elsewhere/tool", Repo: "lib", Branch: "main"}}
	s.folders = []*folder{wt, other}
	s.nameFolders()
	if wt.name != "claude-project-x ⎇ fix" || other.name != "lib ⎇ main" {
		t.Fatalf("names %q, %q", wt.name, other.name)
	}
	// Two worktrees of one repository elsewhere are told apart too.
	twin := &folder{path: "/b/lib2", origin: vcs.Origin{Linked: true, Top: "/b/lib2", Repo: "lib", Branch: "main"}}
	s.folders = append(s.folders, twin)
	s.nameFolders()
	if other.name != "tool ⎇ main" || twin.name != "lib2 ⎇ main" {
		t.Fatalf("names %q, %q", other.name, twin.name)
	}
	// Plain folders of one name by their parent's.
	a, b := &folder{path: "/a/x"}, &folder{path: "/b/x"}
	s.folders = []*folder{a, b}
	s.nameFolders()
	if a.name != "x · a" || b.name != "x · b" {
		t.Fatalf("names %q, %q", a.name, b.name)
	}
}

func TestProjectSectionsKeepTheirExpansionAcrossRelaunch(t *testing.T) {
	dir := withState(t)
	root := restoreRoot(t, map[string]string{"main.txt": "main"})
	closed := realPath(restoreRoot(t, map[string]string{"closed.txt": "closed"}))
	open := realPath(restoreRoot(t, map[string]string{"open.txt": "open"}))
	d := launch(t, root, stateAt(dir))
	d.Send(flatte.MenuEvent{ID: mAddFolder})
	d.Answer(flatte.DialogResult{Paths: []string{closed, open}})
	d.Settle()
	for _, id := range []string{rootID, closed} {
		d.State().selectTreeID(id)
		d.Send(key(flatte.KeyLeft))
	}
	for range 2 {
		d.Send(flatte.QuitRequest{})
		d = launch(t, root, stateAt(dir))
		s := d.State()
		if !hasRow(s, closed) || !hasRow(s, rootID) || s.expanded(closed) || s.expanded(rootID) || !s.expanded(open) {
			t.Fatalf("reopened project rows %v", rowIDs(s))
		}
	}
}

func TestRestoreProjectSectionsBeforeWorkspaceScan(t *testing.T) {
	root := restoreRoot(t, map[string]string{"a.txt": "a"})
	other := realPath(restoreRoot(t, map[string]string{"b.txt": "b"}))
	for _, tc := range []struct {
		name     string
		closed   []string
		wantOpen bool
	}{
		{name: "legacy workspace", wantOpen: true},
		{name: "collapsed workspace", closed: []string{rootID}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testState(t, root)
			a := App(s)
			a.Init = func(s *State, fx flatte.Effects[State]) {
				s.applyState(restore.Workspace{Folders: []string{other}, CollapsedProjects: tc.closed}, false, fx)
			}
			d := flatest.Start(a, 160)
			defer d.Close()
			d.Settle()
			s.applyScan(workspace.Scan(root, 0))
			if s.expanded(rootID) != tc.wantOpen || !s.expanded(other) {
				t.Fatalf("rows after workspace scan %v", rowIDs(s))
			}
		})
	}
}
