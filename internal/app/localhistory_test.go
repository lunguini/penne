package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/agent"
	"github.com/lunguini/penne/internal/buffer"
	"github.com/lunguini/penne/internal/localhist"
)

// kept is path's local history as labels, newest first.
func kept(t *testing.T, s *State, path string) []string {
	t.Helper()
	h, err := s.localStore().History(path)
	if err != nil {
		t.Fatal(err)
	}
	labels := make([]string, len(h))
	for i, e := range h {
		labels[i] = e.Label
	}
	return labels
}

// versionText is the text of path's version i (0: the newest).
func versionText(t *testing.T, s *State, path string, i int) string {
	t.Helper()
	h, _ := s.localStore().History(path)
	if i >= len(h) {
		t.Fatalf("%s has %d versions, not %d", path, len(h), i+1)
	}
	b, err := s.localStore().Content(h[i])
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestLocalHistoryKeepsOpenSaveAndOutsideChanges(t *testing.T) {
	t.Parallel()
	d, s, write, _ := onDiskTest(t)
	if got := kept(t, s, "a.txt"); !slices.Equal(got, []string{keptOpened}) {
		t.Fatalf("after opening: %v", got)
	}
	typeText(d, "zero ")
	d.Send(cmdKey('s'))
	d.Settle()
	if got := kept(t, s, "a.txt"); !slices.Equal(got, []string{keptSaved, keptOpened}) || versionText(t, s, "a.txt", 0) != "zero one\ntwo\n" {
		t.Fatalf("after saving: %v %q", got, versionText(t, s, "a.txt", 0))
	}
	d.Send(cmdKey('s')) // the same text again: nothing new
	d.Settle()
	write("changed by a formatter\n")
	tick(d)
	tick(d) // looked at again: the same change is kept once
	if got := kept(t, s, "a.txt"); !slices.Equal(got, []string{keptOutside, keptSaved, keptOpened}) || versionText(t, s, "a.txt", 0) != "changed by a formatter\n" {
		t.Fatalf("after an outside change: %v", got)
	}

	// A change by an agent's tools names the agent.
	abs, _ := filepath.Abs(filepath.Join(s.root, "a.txt"))
	s.agents.sessions = agent.Sessions{"s1": {ID: "s1", Name: "fix the parser", Files: []string{abs}, Last: time.Now()}}
	write("changed by an agent\n")
	tick(d)
	if got := kept(t, s, "a.txt"); got[0] != "Agent: fix the parser" {
		t.Fatalf("an agent's change: %v", got)
	}
	// Showing the disk's version keeps nothing new: it is kept already.
	press(t, d, idDiskUse)
	if got := kept(t, s, "a.txt"); len(got) != 4 {
		t.Fatalf("after showing the disk version: %v", got)
	}
}

func TestLocalHistoryShowsVersionsAndRevertsAHunk(t *testing.T) {
	t.Parallel()
	d, s, write, read := onDiskTest(t)
	write("zero\none\nTWO\n")
	tick(d)
	press(t, d, idDiskUse)
	d.Send(flatte.MenuEvent{ID: mLocalHistory})
	waitFor(t, d, "the local history", func(s *State) bool { hl := s.shownHistory(); return hl != nil && !hl.loading })
	text := frameText(d.Frame())
	for _, want := range []string{"Local History · a.txt", "2 local versions of a.txt", keptOutside, "+2 −1", keptOpened} {
		if !strings.Contains(text, want) {
			t.Fatalf("the history lacks %q:\n%s", want, text)
		}
	}
	clickText(t, d, keptOpened, 0, 160, flatte.MouseLeft, 1)
	waitFor(t, d, "the version's diff", func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.local() && dv.computed })
	text = frameText(d.Frame())
	for _, want := range []string{"a.txt · Local ", "↔ Working copy", "Revert Lines", "Revert File"} {
		if !strings.Contains(text, want) {
			t.Fatalf("the diff lacks %q:\n%s", want, text)
		}
	}
	// A double click picks the change "two" → "TWO"; Revert Lines takes
	// it back in the buffer, leaving the other change, the line added.
	x, y := textPos(t, d, "TWO", 0, 0, 160)
	d.Send(flatte.MouseEvent{X: x, Y: y, Button: flatte.MouseLeft, Action: flatte.MousePress, Clicks: 2})
	d.Settle()
	clickTarget(t, d, idStageLines)
	f := s.files["a.txt"]
	if got := f.doc.Text().FileString(); got != "zero\none\ntwo\n" || !f.doc.Dirty() {
		t.Fatalf("after reverting the hunk: %q dirty %v", got, f.doc.Dirty())
	}
	if got := kept(t, s, "a.txt"); got[0] != keptRevert {
		t.Fatalf("the text before the revert was not kept: %v", got)
	}
	openAll(t, d, "a.txt")
	d.Send(cmdKey('z')) // the revert is one undo step
	d.Settle()
	if got := f.doc.Text().FileString(); got != "zero\none\nTWO\n" {
		t.Fatalf("undo: %q", got)
	}

	// Revert File on a file no tab has writes the disk.
	d.Send(cmdKey('w'))
	d.Settle()
	if s.files["a.txt"] != nil {
		t.Fatalf("a.txt still open: %v", tabPaths(s))
	}
	pickSub(t, d, treeRowPrefix+"a.txt", "Local History", "Show History")
	waitFor(t, d, "the local history", func(s *State) bool { hl := s.shownHistory(); return hl != nil && !hl.loading })
	clickText(t, d, keptOpened, 0, 160, flatte.MouseLeft, 1)
	waitFor(t, d, "the version's diff", func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.local() && dv.computed })
	clickTarget(t, d, idStageFile)
	if got := read(); got != "one\ntwo\n" {
		t.Fatalf("the disk after Revert File: %q", got)
	}
}

func TestLocalHistoryForSelectedLines(t *testing.T) {
	t.Parallel()
	d, s, write, _ := onDiskTest(t) // one, two
	for _, text := range []string{"one\nTWO\n", "ONE\nTWO\n", "ONE\nTWO\nthree\n"} {
		write(text)
		tick(d)
	}
	press(t, d, idDiskUse)
	s.currentFile().doc.SetCursor(buffer.Pos{Line: 1}, false) // "TWO"
	d.Send(flatte.MenuEvent{ID: mLocalSelectionHistory})
	waitFor(t, d, "the lines' history", func(s *State) bool { hl := s.shownHistory(); return hl != nil && !hl.loading })
	hl := s.shownHistory()
	// Only the opened version had the line otherwise.
	if len(hl.versions) != 1 || hl.versions[0].entry.Label != keptOpened || !strings.Contains(frameText(d.Frame()), "Local History · a.txt:2–2") {
		t.Fatalf("line 2's versions: %+v\n%s", hl.versions, frameText(d.Frame()))
	}
}

func TestLocalHistoryRestoresADeletedFile(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"dir/a.txt": "kept\n", "dir/b.txt": "b\n"})
	trash := func(d *deps) {
		d.moveToTrash = func(r, p string) error { return os.RemoveAll(filepath.Join(r, filepath.FromSlash(p))) }
	}
	d := launch(t, root, trash)
	d.Resize(160, 40)
	pick(t, d, treeRowPrefix+"dir", trashLabel())
	if dialog, ok := d.Dialog(); ok {
		_ = dialog
		d.Answer(flatte.DialogResult{Button: 0})
		d.Settle()
	}
	if _, err := os.Lstat(filepath.Join(root, "dir")); !os.IsNotExist(err) {
		t.Fatalf("dir was not deleted: %v", err)
	}
	s := d.State()
	if got := kept(t, s, "dir/a.txt"); !slices.Equal(got, []string{keptDelete}) {
		t.Fatalf("before the delete: %v", got)
	}
	pickSub(t, d, treeRowPrefix+rootID, "Local History", "Show History")
	waitFor(t, d, "the deleted files", func(s *State) bool { hl := s.shownHistory(); return hl != nil && !hl.loading })
	text := frameText(d.Frame())
	for _, want := range []string{"2 deleted files under the workspace", "dir/a.txt", "dir/b.txt"} {
		if !strings.Contains(text, want) {
			t.Fatalf("the folder's history lacks %q:\n%s", want, text)
		}
	}
	clickText(t, d, "dir/a.txt", 0, 160, flatte.MouseLeft, 1)
	waitFor(t, d, "the restored file", func(s *State) bool { return s.currentFile().ready() && s.currentFile().path == "dir/a.txt" })
	if b, err := os.ReadFile(filepath.Join(root, "dir", "a.txt")); err != nil || string(b) != "kept\n" {
		t.Fatalf("restored: %q, %v", b, err)
	}
	if got := kept(t, s, "dir/a.txt"); got[0] != keptRestore {
		t.Fatalf("the restore was not kept: %v", got)
	}
}

func TestLocalHistoryMenus(t *testing.T) {
	t.Parallel()
	d, s, _, _ := onDiskTest(t)
	// The Files tree: a file's history.
	pickSub(t, d, treeRowPrefix+"b.txt", "Local History", "Show History")
	if !strings.Contains(frameText(d.Frame()), "Local History · b.txt") {
		t.Fatalf("the tree's Local History:\n%s", frameText(d.Frame()))
	}
	// The editor's menu and the Git menu.
	openAll(t, d, "a.txt")
	for _, items := range [][]flatte.MenuItem{ContextMenu(s, s.id(idEditorBody)), s.gitItems()} {
		i := slices.IndexFunc(items, func(it flatte.MenuItem) bool { return it.Label == "Local History" })
		if i < 0 || len(items[i].Items) != 2 || items[i].Items[0].ID != mLocalHistory || items[i].Items[0].Disabled {
			t.Fatalf("no Local History submenu: %+v", items)
		}
	}
}

// pickSub chooses label in the submenu menu of target's context menu.
func pickSub(t *testing.T, d *flatest.Driver[State], target, menu, label string) {
	t.Helper()
	for _, it := range ContextMenu(d.State(), target) {
		if it.Label != menu {
			continue
		}
		for _, sub := range it.Items {
			if sub.Label == label && !sub.Disabled {
				d.Send(flatte.MenuEvent{ID: sub.ID, Target: target})
				d.Settle()
				return
			}
		}
	}
	t.Fatalf("no %s ▸ %s on %q: %+v", menu, label, target, ContextMenu(d.State(), target))
}

// An agent's edit to a file no tab has: the receiver's read before the
// tool ran and the file after it are both kept, and the earlier one
// comes back with Revert File.
func TestLocalHistoryKeepsAnAgentsEditToAnUnopenedFile(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.go": "package a // after\n"})
	abs, _ := filepath.Abs(filepath.Join(root, "a.go"))
	now := time.Now()
	event := func(name string, at time.Time) agent.Event {
		return agent.Event{Name: name, At: at, Payload: map[string]any{
			"hook_event_name": name, "session_id": "s1", "cwd": root, "prompt": "tidy the package",
			"tool_name": "Edit", "tool_input": map[string]any{"file_path": abs},
		}}
	}
	pre := event("PreToolUse", now)
	pre.Prior = map[string][]byte{abs: []byte("package a // before\n")}
	d := launch(t, root, withReports(t, event("UserPromptSubmit", now.Add(-time.Second)), pre, event("PostToolUse", now.Add(time.Second))))
	d.Resize(160, 40)
	s := d.State()
	title := s.agents.sessions["s1"].Title()
	if got := kept(t, s, "a.go"); !slices.Equal(got, []string{"Agent: " + title, "Before Agent: " + title}) {
		t.Fatalf("an agent's edit kept %v", got)
	}
	if versionText(t, s, "a.go", 1) != "package a // before\n" || versionText(t, s, "a.go", 0) != "package a // after\n" {
		t.Fatal("the versions' texts")
	}
	pickSub(t, d, treeRowPrefix+"a.go", "Local History", "Show History")
	waitFor(t, d, "the local history", func(s *State) bool { hl := s.shownHistory(); return hl != nil && !hl.loading })
	clickText(t, d, "Before Agent: ", 0, 160, flatte.MouseLeft, 1)
	waitFor(t, d, "the version's diff", func(s *State) bool { dv := s.shownDiff(); return dv != nil && dv.local() && dv.computed })
	clickTarget(t, d, idStageFile)
	if got := readFile(t, root, "a.go"); got != "package a // before\n" {
		t.Fatalf("restored %q", got)
	}
}

// A source file no tab has, changed on disk, is kept when the tree watch
// sees it change.
func TestLocalHistoryKeepsChangesToUnopenedFiles(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.go": "package a\n", "b.go": "package a\n\nfunc B() {}\n"})
	d := launch(t, root)
	waitFor(t, d, "project symbols to be ready", func(s *State) bool { return s.projectSymbols.ready })
	if err := os.WriteFile(filepath.Join(root, "b.go"), []byte("package a\n\nfunc B() { /* formatted */ }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := d.State()
	waitFor(t, d, "the change kept", func(s *State) bool {
		d.Advance(treeWatchEvery)
		h, _ := s.localStore().History("b.go")
		return len(h) == 1
	})
	if got := kept(t, s, "b.go"); got[0] != keptOutside || !strings.Contains(versionText(t, s, "b.go", 0), "formatted") {
		t.Fatalf("kept %v", got)
	}
}

// A launch removes the local history of projects unused for its age.
func TestLaunchPrunesUnusedLocalHistoryStores(t *testing.T) {
	t.Parallel()
	dir := withState(t)
	stale := localhist.Dir(dir, "/a/deleted/project")
	if _, err := localhist.Open(stale, localhist.DefaultLimits, nil).Record("a.txt", []byte("a"), ""); err != nil {
		t.Fatal(err)
	}
	long := time.Now().Add(-localhist.DefaultLimits.MaxAge - time.Hour)
	if err := os.Chtimes(filepath.Join(stale, "index.jsonl"), long, long); err != nil {
		t.Fatal(err)
	}
	d := launch(t, restoreRoot(t, map[string]string{"a.txt": "a\n"}), stateAt(dir))
	d.Settle()
	if _, err := os.Stat(stale); err == nil {
		t.Fatal("the unused store is still there")
	}
}
