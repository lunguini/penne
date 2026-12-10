package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/penne/internal/workspace"
)

func TestTreeWatchReleasesCompletedPollContext(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	s.scanning = false
	var loopCtx context.Context
	d := flatest.Start(flatte.App[State]{
		State: s,
		Init: func(s *State, fx flatte.Effects[State]) {
			loopCtx = fx.Ctx()
			s.watchTree(fx)
		},
		View: func(*State, flatte.RenderContext) flatte.Frame { return flatte.Frame{} },
	}, 80)
	defer d.Close()
	// The driver settles the poll before we inspect the loop context.
	children := reflect.ValueOf(loopCtx).Elem().FieldByName("children")
	before := children.Len()

	d.Advance(treeWatchEvery)
	if !s.treeWatch.base.set || s.treeWatch.running {
		t.Fatal("tree poll did not complete")
	}
	if got := children.Len(); got != before {
		t.Fatalf("loop context has %d children after poll, want %d", got, before)
	}
}

func TestTreeWatchKeepsTreeAndQuickOpenPosition(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range 40 {
		p := filepath.Join(root, "pkg", fmt.Sprintf("f%02d.txt", i))
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d := launch(t, root)
	d.Resize(120, 12)
	d.Advance(treeWatchEvery) // establish the first directory snapshot
	s := d.State()
	s.reveal("pkg/f20.txt")
	s.tree.Scroll(10)
	treeCursor, treeOffset := s.tree.CursorID(), s.tree.Offset()
	rows := s.tree.VisibleRows()
	treeAnchor := rows[min(treeOffset+len(s.tree.Pinned()), len(rows)-1)].ID
	if treeCursor != "pkg/f20.txt" || treeOffset == 0 {
		t.Fatalf("tree cursor=%q offset=%d", treeCursor, treeOffset)
	}
	d.Send(cmdKey('p'))
	i := slices.IndexFunc(s.quick.entries, func(entry quickEntry) bool { return entry.kind == quickEntryFile && entry.file.path == "pkg/f20.txt" })
	if i < 0 {
		t.Fatal("quick open did not list selected file")
	}
	s.quick.cursor, s.quick.top = i, max(i-5, 0)
	quickKey, quickTop, query := s.quick.entries[s.quick.cursor].key, s.quick.top, s.quick.query.Value
	if err := os.WriteFile(filepath.Join(root, "pkg", "aaa.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	d.Advance(treeWatchEvery)

	if !hasRow(s, "pkg/aaa.txt") {
		t.Fatalf("new file not listed: %v", rowIDs(s))
	}
	rows = s.tree.VisibleRows()
	newAnchor := rows[min(s.tree.Offset()+len(s.tree.Pinned()), len(rows)-1)].ID
	if s.tree.CursorID() != treeCursor || newAnchor != treeAnchor || !s.expanded("pkg") {
		t.Fatalf("tree cursor=%q offset=%d anchor=%q want %q expanded=%v", s.tree.CursorID(), s.tree.Offset(), newAnchor, treeAnchor, s.expanded("pkg"))
	}
	if s.quick.query.Value != query || s.quick.top != quickTop || s.quick.cursor >= len(s.quick.entries) || s.quick.entries[s.quick.cursor].key != quickKey {
		t.Fatalf("quick query=%q top=%d cursor=%d selected=%q", s.quick.query.Value, s.quick.top, s.quick.cursor, s.quick.entries[s.quick.cursor].key)
	}
	if pins := s.tree.Pinned(); len(pins) == 0 || pins[0].ID != "pkg" {
		t.Fatalf("sticky rows after rescan: %v", pins)
	}

	if err := os.Remove(filepath.Join(root, "pkg", "f20.txt")); err != nil {
		t.Fatal(err)
	}
	d.Advance(treeWatchEvery)
	if s.tree.CursorID() == "pkg/f20.txt" || s.tree.CursorID() != "pkg/f21.txt" {
		t.Fatalf("deleted tree selection moved to %q", s.tree.CursorID())
	}
}

func TestTreeWatchRescansWhenGitignoreChanges(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("*.tmp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "keep.tmp"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root)
	d.Advance(treeWatchEvery)
	s := d.State()
	if !s.ignored["keep.tmp"] {
		t.Fatal("fixture file was not ignored")
	}
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("# no rules\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(filepath.Join(root, ".gitignore"), future, future); err != nil {
		t.Fatal(err)
	}
	d.Advance(treeWatchEvery)
	if s.ignored["keep.tmp"] {
		t.Fatal("gitignore edit did not update ignore state")
	}
}

func TestTreeWatchKeepsExpandedFolderWhenItBecomesEmpty(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "pkg", "a.txt")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root)
	d.Advance(treeWatchEvery)
	s := d.State()
	s.reveal("pkg/a.txt")
	if !s.expanded("pkg") {
		t.Fatal("fixture folder was not expanded")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	d.Advance(treeWatchEvery)
	if !s.treeWatch.pendingExpanded["pkg"] {
		t.Fatal("empty folder lost its expansion state")
	}
	if err := os.WriteFile(filepath.Join(root, "pkg", "b.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	d.Advance(treeWatchEvery)
	if !s.expanded("pkg") || !hasRow(s, "pkg/b.txt") {
		t.Fatalf("folder did not reopen: expanded=%v rows=%v", s.expanded("pkg"), rowIDs(s))
	}
}

func TestTreeWatchTracksAddedFolders(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"root.txt": "root\n"})
	lib := realPath(t.TempDir())
	if err := os.WriteFile(filepath.Join(lib, "before.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root)
	d.Resize(160, 40)
	d.Send(flatte.MenuEvent{ID: mAddFolder})
	d.Answer(flatte.DialogResult{Paths: []string{lib}})
	d.Settle()
	if !d.State().expanded(lib) {
		t.Fatalf("added folder was not expanded after scan: %+v", d.State().tree.VisibleRows())
	}
	d.Advance(treeWatchEvery)
	if !d.State().expanded(lib) {
		t.Fatalf("added folder collapsed after first check: %+v", d.State().tree.VisibleRows())
	}
	if err := os.WriteFile(filepath.Join(lib, "after.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	d.Advance(treeWatchEvery)
	s := d.State()
	if !s.expanded(lib) {
		t.Fatalf("added folder collapsed after rescan: %+v", s.tree.VisibleRows())
	}
	if !hasRow(s, filepath.Join(lib, "after.txt")) {
		t.Fatalf("added folder did not refresh: rows=%v scanned=%v err=%v entries=%+v", rowIDs(s), s.folders[0].scanned, s.folders[0].err, s.folders[0].entries)
	}
	moved := lib + ".moved"
	if err := os.Rename(lib, moved); err != nil {
		t.Fatal(err)
	}
	d.Advance(treeWatchEvery)
	wantNotice := s.tildePath(lib) + " is gone"
	if s.notice != wantNotice || !hasRow(s, lib) {
		t.Fatalf("missing added folder: notice=%q rows=%v", s.notice, rowIDs(s))
	}
	if err := os.Rename(moved, lib); err != nil {
		t.Fatal(err)
	}
	d.Advance(treeWatchEvery)
	if s.notice == wantNotice || !hasRow(s, filepath.Join(lib, "after.txt")) {
		t.Fatalf("added folder recovery: notice=%q rows=%v", s.notice, rowIDs(s))
	}
	pick(t, d, treeRowPrefix+lib, "Remove from Files")
	if hasRow(s, filepath.Join(lib, "after.txt")) {
		t.Fatal("removed folder stayed in the tree")
	}
}

func TestTreeWatchRootDisappearanceIsReportedOnceAndRecovers(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root)
	d.Advance(treeWatchEvery)
	s := d.State()
	moved := root + ".moved"
	if err := os.Rename(root, moved); err != nil {
		t.Fatal(err)
	}
	d.Advance(treeWatchEvery)
	wantNotice := s.tildePath(root) + " is gone"
	if s.notice != wantNotice || !hasRow(s, "a.txt") {
		t.Fatalf("notice=%q rows=%v", s.notice, rowIDs(s))
	}
	d.Advance(treeWatchEvery)
	if s.notice != wantNotice {
		t.Fatalf("missing root was reported repeatedly: %q", s.notice)
	}
	if err := os.Rename(moved, root); err != nil {
		t.Fatal(err)
	}
	d.Advance(treeWatchEvery)
	if s.scanErr != nil || !hasRow(s, "a.txt") || strings.Contains(s.notice, "is gone") {
		t.Fatalf("recovery: scanErr=%v notice=%q rows=%v", s.scanErr, s.notice, rowIDs(s))
	}
}

func TestTreeWatchDoesNotRebuildAnUnchangedTree(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	d := launch(t, root)
	d.Advance(treeWatchEvery)
	s := d.State()
	revision := s.treeWatch.revision
	frame := frameText(d.Frame())
	tmp := filepath.Join(root, "save.tmp")
	if err := os.WriteFile(tmp, []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(root, "a.txt")); err != nil {
		t.Fatal(err)
	}
	d.Advance(treeWatchEvery)
	if s.treeWatch.revision != revision || frameText(d.Frame()) != frame {
		t.Fatalf("unchanged tree rebuilt: revision %d→%d", revision, s.treeWatch.revision)
	}
}

func TestTreeWatchKeepsDeletedOpenFilesInTabs(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	d := launch(t, root)
	d.Advance(treeWatchEvery)
	openAll(t, d, "a.txt")
	s := d.State()
	if err := os.Remove(filepath.Join(root, "a.txt")); err != nil {
		t.Fatal(err)
	}
	d.Advance(treeWatchEvery)
	if s.files["a.txt"] == nil || !slices.Contains(strings.Fields(tabPaths(s)), "a.txt") {
		t.Fatal("removed file's open tab was discarded")
	}
}

func TestTreeWatchSkipsBusyOrClosingState(t *testing.T) {
	t.Parallel()
	s := testState(t, t.TempDir())
	fx := flatte.Effects[State]{}
	s.treeWatch.running = true
	s.treeWatchTick(fx, time.Time{})
	if !s.treeWatch.running {
		t.Fatal("a tick changed an in-flight check")
	}
	s.treeWatch.running = false
	s.scanning = true
	s.treeWatchTick(fx, time.Time{})
	if s.treeWatch.running {
		t.Fatal("a tick ran during a workspace scan")
	}
	s.scanning = false
	s.folders = []*folder{{scanning: true}}
	s.treeWatchTick(fx, time.Time{})
	if s.treeWatch.running {
		t.Fatal("a tick ran during an added-folder scan")
	}
	s.folders = nil
	s.loading = map[string]bool{"pkg": true}
	s.treeWatchTick(fx, time.Time{})
	if s.treeWatch.running {
		t.Fatal("a tick ran during a pending-directory scan")
	}
	s.loading = nil
	s.confirmingQuit = true
	s.treeWatchTick(fx, time.Time{})
	if s.treeWatch.running {
		t.Fatal("a tick ran while closing")
	}
	s.confirmingQuit = false
	s.quitAfterSave = true
	s.treeWatchTick(fx, time.Time{})
	if s.treeWatch.running {
		t.Fatal("a tick ran during a save before quit")
	}
	if got := treeWatchDelay(3 * time.Second); got != 30*time.Second {
		t.Fatalf("slow rescan delay = %v", got)
	}
	if got := treeWatchDelay(50 * time.Millisecond); got != treeWatchEvery {
		t.Fatalf("quick rescan delay = %v", got)
	}
}

func TestTreeWatchDropsResultsForChangedWorkspaceAndRemovedFolder(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	other := t.TempDir()
	s := testState(t, root)
	s.treeWatch.root = s.rootAbs()
	s.treeWatch.generation = 1
	s.treeWatch.revision = 1
	s.treeWatch.running = true
	checkCtx, cancel := context.WithCancel(context.Background())
	s.treeWatch.cancel = cancel
	staleRoot := workspace.Tree{Root: workspace.Entry{Children: []workspace.Entry{{Path: "stale.txt"}}}}
	batch := treeWatchBatch{
		appRoot: root, generation: 1, revision: 1,
		results: []treeWatchResult{{
			target: treeWatchTarget{workspace: true, appRoot: root, root: root, generation: 1, revision: 1},
			base:   treeWatchBase{set: true}, tree: staleRoot, refresh: true,
		}},
	}
	s.root = other
	s.resetTreeWatch()
	if checkCtx.Err() == nil {
		t.Fatal("workspace switch did not cancel the tree check")
	}
	s.applyTreeWatch(batch, nil, flatte.Effects[State]{})
	if len(s.entries.Children) != 0 || s.treeWatch.running {
		t.Fatalf("stale workspace result applied: entries=%v running=%v", s.entries.Children, s.treeWatch.running)
	}

	f := &folder{path: realPath(t.TempDir()), scanned: true}
	s.root = root
	s.folders = []*folder{f}
	s.treeWatch.root = root
	s.treeWatch.generation = 3
	s.treeWatch.revision = 7
	s.treeWatch.running = true
	batch = treeWatchBatch{
		appRoot: root, generation: 3, revision: 7,
		results: []treeWatchResult{{
			target:  treeWatchTarget{appRoot: root, root: f.path, folder: f, generation: 3, revision: 7},
			base:    treeWatchBase{set: true},
			tree:    workspace.Tree{Root: workspace.Entry{Path: f.path, Dir: true, Children: []workspace.Entry{{Path: f.path + "/stale.txt"}}}},
			refresh: true,
		}},
	}
	s.folders = nil
	s.applyTreeWatch(batch, nil, flatte.Effects[State]{})
	if len(s.tree.VisibleRows()) != 0 || s.treeWatch.running || f.entries.Path != "" {
		t.Fatalf("removed folder result applied: rows=%v running=%v entries=%+v", rowIDs(s), s.treeWatch.running, f.entries)
	}
}

func visibleIDs(s *State) (ids []string) {
	for _, r := range s.tree.VisibleRows() {
		ids = append(ids, r.ID)
	}
	return
}

// What changed between the first listing and the first look is not missed,
// nor held up by the check of open files.
func TestTreeWatchSeesChangesBeforeItsFirstLook(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "a.txt"), nil, 0o644)
	d := launch(t, root)
	s := d.State()
	os.WriteFile(filepath.Join(root, "b.txt"), nil, 0o644)
	s.checking = true
	d.Advance(treeWatchEvery)
	d.Settle()
	if !slices.Contains(visibleIDs(s), "b.txt") {
		t.Fatalf("after the first look: %q", visibleIDs(s))
	}
}

// An opened ignored folder keeps its files, and follows them.
func TestTreeWatchFollowsAnOpenIgnoredFolder(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, ".gitignore"), []byte("out/\n"), 0o644)
	os.MkdirAll(filepath.Join(root, "out"), 0o755)
	os.WriteFile(filepath.Join(root, "out", "one.o"), nil, 0o644)
	d := launch(t, root)
	s := d.State()
	s.focus.Select(int(PaneTree))
	selectPath(t, d, "out")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if !slices.Contains(visibleIDs(s), "out/one.o") {
		t.Fatalf("not opened: %q", visibleIDs(s))
	}
	look := func() { d.Advance(treeWatchEvery); d.Settle(); d.Advance(treeWatchEvery); d.Settle() }
	os.WriteFile(filepath.Join(root, "new.txt"), nil, 0o644)
	look()
	if got := visibleIDs(s); !slices.Contains(got, "new.txt") || !slices.Contains(got, "out/one.o") {
		t.Fatalf("after a change beside it: %q", got)
	}
	os.WriteFile(filepath.Join(root, "out", "two.o"), nil, 0o644)
	look()
	if got := visibleIDs(s); !slices.Contains(got, "out/two.o") || len(s.loading) != 0 {
		t.Fatalf("after a change in it: %q", got)
	}
}
