package app

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/restore"
)

// Each folder is its own workspace: its tabs, added folders and drafts
// come back with it, and another folder's launch shows none of them.
func TestAppSessionKeepsTabsFoldersAndDraftsPerWorkspace(t *testing.T) {
	t.Parallel()
	state := stateAt(withState(t))
	first := realPath(restoreRoot(t, map[string]string{"main.txt": "first main\n", "draft.txt": "first draft\n"}))
	second := realPath(restoreRoot(t, map[string]string{"main.txt": "second main\n", "draft.txt": "second draft\n"}))
	added := realPath(restoreRoot(t, map[string]string{"notes.txt": "project notes\n"}))
	main := filepath.Join(first, "main.txt")
	draft := filepath.Join(first, "draft.txt")
	notes := filepath.Join(added, "notes.txt")

	d := launch(t, first, state)
	d.Send(flatte.MenuEvent{ID: mAddFolder})
	d.Answer(flatte.DialogResult{Paths: []string{added}})
	d.Settle()
	for _, name := range []string{main, draft, notes} {
		openVia(t, d, false, name)
	}
	d.Send(flatte.MenuEvent{ID: mPrevTab})
	requireSessionFile(t, d.State(), draft, "first draft")
	typeText(d, "unsaved ")
	for range len("unsaved ") {
		d.Send(shift(flatte.KeyLeft))
	}
	d.Send(flatte.QuitRequest{})
	if !d.Quit() {
		t.Fatal("quitting with a draft did not keep the workspace")
	}

	d = launch(t, second, state)
	s := d.State()
	if s.rootAbs() != second || len(s.activeTabs()) != 0 || hasRow(s, added) {
		t.Fatalf("another folder's workspace took the first's tabs %v or folders %v", s.activeTabs(), rowIDs(s))
	}
	d.Send(flatte.QuitRequest{})
	if !d.Quit() {
		t.Fatal("quitting from the second root did not complete")
	}

	d = launch(t, first, state)
	s = d.State()
	requireSessionTabs(t, s, main, draft, notes)
	f := requireSessionFile(t, s, draft, "unsaved first draft")
	if !f.doc.Dirty() || f.doc.SelectedText() != "unsaved " {
		t.Fatalf("restored draft dirty = %v, selection = %q", f.doc.Dirty(), f.doc.SelectedText())
	}
	if !hasRow(s, added) || !hasRow(s, notes) {
		t.Fatalf("added project is missing from the tree: %v", rowIDs(s))
	}
	for name, want := range map[string]string{draft: "first draft\n", filepath.Join(second, "draft.txt"): "second draft\n"} {
		if contents, err := os.ReadFile(name); err != nil || string(contents) != want {
			t.Errorf("draft source %s = %q, %v; want %q", name, contents, err, want)
		}
	}
}

func TestAppSessionKeepsTerminalsLocalToTheirLaunchRoot(t *testing.T) {
	// Use a shell with no history integration so the fake start stays isolated.
	t.Setenv("SHELL", "/bin/sh")
	state := stateAt(withState(t))
	first, second := realPath(t.TempDir()), realPath(t.TempDir())
	runs, start := fakeStart(t)
	d := launch(t, first, state, start)
	d.Send(flatte.MenuEvent{ID: mNewTerm})
	if got := *runs; len(got) != 1 || got[0][0] != first {
		t.Fatalf("first launch started %v, want a shell in %q", got, first)
	}
	d.Send(flatte.QuitRequest{})
	if !d.Quit() {
		t.Fatal("quitting from the first root did not complete")
	}

	*runs = nil
	d = launch(t, second, state, start)
	if len(*runs) != 0 || len(d.State().terms.list) != 0 || d.State().terms.open {
		t.Fatalf("second root restored the first root's terminal: %v", *runs)
	}
	d.Send(flatte.MenuEvent{ID: mNewTerm})
	if got := *runs; len(got) != 1 || got[0][0] != second {
		t.Fatalf("second launch started %v, want a shell in %q", got, second)
	}
	d.Send(flatte.QuitRequest{})
	if !d.Quit() {
		t.Fatal("quitting from the second root did not complete")
	}

	*runs = nil
	d = launch(t, first, state, start)
	if got := *runs; len(got) != 1 || got[0][0] != first || !d.State().terms.open {
		t.Fatalf("first root reopened with terminals %v, want its own shell in %q", got, first)
	}
}

func requireSessionTabs(t *testing.T, s *State, want ...string) {
	t.Helper()
	var got []string
	for _, tab := range s.activeTabs() {
		got = append(got, realPath(onDisk(s.rootAbs(), tab.path)))
	}
	if !slices.Equal(got, want) {
		t.Fatalf("reopened tabs = %q, want %q", got, want)
	}
}

func requireSessionFile(t *testing.T, s *State, name, line string) *paneFileView {
	t.Helper()
	f := s.currentFile()
	if !f.ready() || realPath(onDisk(s.rootAbs(), f.path)) != name {
		t.Fatalf("active file = %q, ready = %v, want %q", f.path, f.ready(), name)
	}
	if got := f.doc.Line(0); got != line {
		t.Fatalf("%s first line = %q, want %q", name, got, line)
	}
	return f
}

func TestAddedProjectRemainsAddedWhenItBecomesThePrimaryTree(t *testing.T) {
	t.Parallel()
	state := stateAt(withState(t))
	first := realPath(otherProject(t))
	added := realPath(otherProject(t))
	d := launch(t, first, state)
	d.Send(flatte.MenuEvent{ID: mAddFolder})
	d.Answer(flatte.DialogResult{Paths: []string{added}})
	d.Settle()
	d.State().selectTreeID(added)
	d.Send(key(flatte.KeyLeft))
	d.Send(flatte.QuitRequest{})

	d = launch(t, added, state)
	if s := d.State(); s.folderOf(added) != nil || !hasRow(s, "other.go") {
		t.Fatalf("the primary folder should appear once: %v", rowIDs(s))
	}
	d.Send(flatte.QuitRequest{})
	d = launch(t, first, state)
	if s := d.State(); !hasRow(s, added) || s.expanded(added) {
		t.Fatalf("expected the original collapsed project after returning: %v", rowIDs(s))
	}
}

// A workspace's state file from before the session file still opens as
// that folder's workspace; another folder's shows none of it, and the old
// file stays.
func TestAppSessionMigratesAPerRootStateFile(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	state := stateAt(dir)
	first := restoreRoot(t, map[string]string{"main.txt": "main\n", "draft.txt": "on disk\n"})
	second := restoreRoot(t, map[string]string{"other.txt": "other\n"})
	legacy := restore.File(dir, first)
	data := `{"version":1,"root":` + strconv.Quote(first) + `,"panes":[{"tabs":[{"path":"main.txt"},{"path":"draft.txt"}],"shown":1}],"unsaved":{"draft.txt":"kept draft"}}`
	if err := os.WriteFile(legacy, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}

	d := launch(t, first, state)
	s := d.State()
	requireSessionTabs(t, s, realPath(filepath.Join(first, "main.txt")), realPath(filepath.Join(first, "draft.txt")))
	requireSessionFile(t, s, realPath(filepath.Join(first, "draft.txt")), "kept draft")
	d.Send(flatte.QuitRequest{})
	if !d.Quit() {
		t.Fatal("quitting with the migrated draft did not keep it")
	}
	if _, err := os.Stat(restore.StoreFile(dir)); err != nil {
		t.Fatalf("no workspaces file after the migrated launch: %v", err)
	}
	if got, err := os.ReadFile(legacy); err != nil || string(got) != data {
		t.Fatalf("the old state file changed: %q, %v", got, err)
	}

	d = launch(t, second, state)
	requireSessionTabs(t, d.State())
	d.Send(flatte.QuitRequest{})
	d = launch(t, first, state)
	requireSessionFile(t, d.State(), realPath(filepath.Join(first, "draft.txt")), "kept draft")
}

// Two windows on one workspace: one that changed nothing does not put its
// older tabs back when it quits, and the draft one window kept stays when
// the other quits with tabs of its own.
func TestAppSessionTwoWindowsKeepEachOthersChanges(t *testing.T) {
	t.Parallel()
	state := stateAt(withState(t))
	first := realPath(restoreRoot(t, map[string]string{"main.txt": "main\n", "notes.txt": "notes\n"}))
	main, notes := filepath.Join(first, "main.txt"), filepath.Join(first, "notes.txt")

	one, idle := launch(t, first, state), launch(t, first, state)
	openVia(t, one, false, main)
	one.Send(flatte.QuitRequest{})
	idle.Send(flatte.QuitRequest{})
	if !one.Quit() || !idle.Quit() {
		t.Fatal("the windows did not quit")
	}
	d := launch(t, first, state)
	requireSessionTabs(t, d.State(), main)
	d.Send(flatte.QuitRequest{})

	one, other := launch(t, first, state), launch(t, first, state)
	requireSessionFile(t, one.State(), main, "main")
	openVia(t, one, false, main) // focus its editor
	typeText(one, "edited ")
	if f := one.State().currentFile(); !f.doc.Dirty() {
		t.Fatalf("typing did not edit %s: %q", f.path, f.doc.Line(0))
	}
	one.Send(flatte.QuitRequest{})
	if !one.Quit() {
		t.Fatal("quitting with a draft did not keep the workspace")
	}
	openVia(t, other, false, notes)
	requireSessionTabs(t, other.State(), main, notes)
	other.Send(flatte.QuitRequest{})
	if !other.Quit() {
		t.Fatal("the second window did not quit")
	}

	d = launch(t, first, state)
	s := d.State()
	requireSessionTabs(t, s, main, notes)
	d.Send(flatte.MenuEvent{ID: mPrevTab})
	d.Settle()
	if f := requireSessionFile(t, s, main, "edited main"); !f.doc.Dirty() {
		t.Fatal("the first window's draft is not unsaved")
	}
}
