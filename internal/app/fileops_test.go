package app

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"
	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/workspace"
)

func TestTreeFileOperationMenus(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	if err := os.Mkdir(filepath.Join(root, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "dir", "b.txt"), []byte("b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root)
	file := labels(d.State(), treeRowPrefix+"a.txt")
	folder := labels(d.State(), treeRowPrefix+"dir")
	rootMenu := labels(d.State(), idTreeBody)
	trash := "Move to Trash"
	if runtime.GOOS != "darwin" {
		trash = "Delete"
	}
	for _, items := range [][]string{file, folder, rootMenu} {
		for _, want := range []string{"New File…", "New Folder…"} {
			if !slices.Contains(items, want) {
				t.Errorf("menu %v lacks %q", items, want)
			}
		}
	}
	for _, want := range []string{"Rename…", "Duplicate", trash} {
		if !slices.Contains(file, want) {
			t.Errorf("file menu %v lacks %q", file, want)
		}
	}
	if slices.Contains(folder, "Duplicate") {
		t.Errorf("folder can be duplicated: %v", folder)
	}
}

func TestTreeCreateFileInlineAndOpen(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	d := launch(t, root)
	pick(t, d, treeRowPrefix+"a.txt", "New File…")
	typeText(d, "nested/new.go")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	path := filepath.Join(root, "nested", "new.go")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("new file: %v", err)
	}
	if got := tabPaths(d.State()); got != "nested/new.go" || d.State().currentFile().path != "nested/new.go" || !d.State().currentFile().ready() {
		t.Fatalf("tabs %q, showing %+v", got, d.State().currentFile())
	}
	if d.State().tabIndex("nested/new.go") < 0 || d.State().activeTabs()[d.State().tabIndex("nested/new.go")].preview {
		t.Fatal("new file was not kept in a tab")
	}
}

func TestTreeNamesPreserveLiteralBackslash(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("backslash is a path separator")
	}
	root := t.TempDir()
	d := launch(t, root)
	pick(t, d, idTreeBody, "New File…")
	const name = `a\b.txt`
	typeText(d, name)
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if _, err := os.Stat(filepath.Join(root, name)); err != nil {
		t.Fatalf("new file: %v", err)
	}
	pick(t, d, treeRowPrefix+name, "Rename…")
	typeText(d, `a\c`)
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if _, err := os.Stat(filepath.Join(root, `a\c.txt`)); err != nil {
		t.Fatalf("renamed file: %v", err)
	}
}

func TestTreeDuplicateFileOpensKeptCopy(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"report.txt": "report\n"})
	d := launch(t, root)
	pick(t, d, treeRowPrefix+"report.txt", "Duplicate")
	if b, err := os.ReadFile(filepath.Join(root, "report copy.txt")); err != nil || string(b) != "report\n" {
		t.Fatalf("duplicate contents = %q, %v", b, err)
	}
	s := d.State()
	if s.currentFile().path != "report copy.txt" || s.tabIndex(s.currentFile().path) < 0 || s.activeTabs()[s.tabIndex(s.currentFile().path)].preview {
		t.Fatalf("duplicate not opened as a kept tab: %q %v", s.currentFile().path, s.activeTabs())
	}
}

func TestTreeDuplicateSkipsAnOpenPathWithoutADiskFile(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"report.txt": "report\n"})
	d := launch(t, root)
	s := d.State()
	s.files["report copy.txt"] = &openFile{path: "report copy.txt", loading: true}
	s.setActiveTabs(append(s.activeTabs(), paneTab{path: "report copy.txt"}))
	pick(t, d, treeRowPrefix+"report.txt", "Duplicate")
	if _, err := os.Stat(filepath.Join(root, "report copy.txt")); !os.IsNotExist(err) {
		t.Fatalf("duplicate reused an open missing path: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "report copy 2.txt")); err != nil {
		t.Fatalf("duplicate did not skip open path: %v", err)
	}
	if d.State().currentFile().path != "report copy 2.txt" {
		t.Fatalf("opened %q", d.State().currentFile().path)
	}
}

func TestTreeCreateFolderSelectsAndExpands(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	d := launch(t, root)
	pick(t, d, idTreeBody, "New Folder…")
	typeText(d, "empty")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if info, err := os.Stat(filepath.Join(root, "empty")); err != nil || !info.IsDir() {
		t.Fatalf("new folder: %v, %v", info, err)
	}
	row, ok := d.State().cursorRow()
	if !ok || row.ID != "empty" {
		t.Fatalf("selected row = %+v, %v", row, ok)
	}
	if !row.Expanded {
		t.Fatalf("new folder is not expanded: %+v", row)
	}
}

func TestTreeRenameKeepsDirtyBufferTabsAndSavedPaths(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\nb\n"})
	d := launch(t, root)
	selectPath(t, d, "a.txt")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	f := d.State().currentFile().openFile
	typeText(d, "!")
	if !f.doc.Dirty() {
		t.Fatal("edit did not become dirty")
	}
	d.State().recent = []string{"a.txt", "other.txt"}
	d.State().loadFailed = map[string]bool{"a.txt": true}
	d.State().restore.views = map[string]restore.View{"a.txt": {Scroll: 1}}
	d.State().find.open = true
	d.State().find.key.path = "a.txt"
	d.Send(cmdChord('\\'))
	if len(d.State().panes) != 2 {
		t.Fatal("file did not open in two panes")
	}
	d.State().focus.Select(int(PaneTree))
	pick(t, d, treeRowPrefix+"a.txt", "Rename…")
	if d.State().treeEdit == nil || d.State().treeEdit.name.Value != "a.txt" {
		t.Fatalf("rename field = %+v", d.State().treeEdit)
	}
	typeText(d, "renamed")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	s := d.State()
	if s.files["renamed.txt"] != f || s.files["a.txt"] != nil || f.path != "renamed.txt" || !f.doc.Dirty() {
		t.Fatalf("buffer did not follow rename: path=%q dirty=%v files=%v", f.path, f.doc.Dirty(), s.files)
	}
	if s.currentFile().path != "renamed.txt" || s.panes[0].shownPath() != "renamed.txt" || s.panes[1].shownPath() != "renamed.txt" {
		t.Fatalf("pane paths: active=%q panes=%+v", s.currentFile().path, s.panes)
	}
	if s.recent[0] != "renamed.txt" || !s.loadFailed["renamed.txt"] || s.restore.views["renamed.txt"].Scroll != 1 || s.find.key.path != "renamed.txt" {
		t.Fatalf("path state not migrated: recent=%v failed=%v views=%v find=%+v", s.recent, s.loadFailed, s.restore.views, s.find.key)
	}
	if _, err := os.Stat(filepath.Join(root, "a.txt")); !os.IsNotExist(err) {
		t.Fatalf("old file still exists: %v", err)
	}
	if !s.currentFile().doc.Undo() {
		t.Fatal("undo after rename failed")
	}
	if got := s.currentFile().doc.Line(0); got != "a" {
		t.Fatalf("undo after rename = %q", got)
	}
	d.Send(cmdChord('s'))
	d.Settle()
	if b, err := os.ReadFile(filepath.Join(root, "renamed.txt")); err != nil || string(b) != "a\nb\n" {
		t.Fatalf("saved renamed file = %q, %v", b, err)
	}
}

func TestTreeRenameKeepsEditorScroll(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": numbered(100, nil)})
	d := launch(t, root)
	d.Resize(120, 24)
	openAll(t, d, "a.txt")

	s := d.State()
	s.activePane().scroll = 40
	s.activePane().posOf = "a.txt"
	s.focus.Select(int(PaneTree))
	pick(t, d, treeRowPrefix+"a.txt", "Rename…")
	typeText(d, "renamed")
	d.Send(key(flatte.KeyEnter))
	d.Settle()

	if got := d.State().activePane().scroll; got != 40 {
		t.Fatalf("scroll after rename = %d, want 40", got)
	}
}

func TestTreeRenameFolderMovesOpenDescendantsAndKeepsExpansion(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "old", "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := launch(t, root)
	selectPath(t, d, "old/a.txt")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	typeText(d, "!")
	f := d.State().currentFile().openFile
	d.State().focus.Select(int(PaneTree))
	pick(t, d, treeRowPrefix+"old", "Rename…")
	typeText(d, "new")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if d.State().files["new/a.txt"] != f || f.path != "new/a.txt" || !f.doc.Dirty() {
		t.Fatalf("descendant buffer did not follow folder: %q %v", f.path, f.doc.Dirty())
	}
	row, ok := d.State().cursorRow()
	if !ok || row.ID != "new" || !row.Expanded {
		t.Fatalf("renamed folder row = %+v, %v", row, ok)
	}
	if _, err := os.Stat(filepath.Join(root, "new", "a.txt")); err != nil {
		t.Fatalf("renamed folder contents: %v", err)
	}
}

func TestTreeInvalidCreateStaysOpenWithoutOverwriting(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"taken.txt": "keep\n"})
	d := launch(t, root)
	pick(t, d, idTreeBody, "New File…")
	typeText(d, "taken.txt")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if d.State().treeEdit == nil || d.State().treeEdit.committing || d.State().notice == "" {
		t.Fatalf("invalid create closed the field: edit=%+v notice=%q", d.State().treeEdit, d.State().notice)
	}
	if b, err := os.ReadFile(filepath.Join(root, "taken.txt")); err != nil || string(b) != "keep\n" {
		t.Fatalf("existing file changed: %q, %v", b, err)
	}
}

func TestTreeBadNamesStayInTheField(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "keep\n"})
	d := launch(t, root)
	pick(t, d, idTreeBody, "New File…")
	typeText(d, "../outside.txt")
	d.Send(key(flatte.KeyEnter))
	if d.State().treeEdit == nil || d.State().notice == "" {
		t.Fatal("escaping file name did not stay in the field")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "outside.txt")); !os.IsNotExist(err) {
		t.Fatalf("escaping name created a file: %v", err)
	}
	d.Send(key(flatte.KeyEscape))
	pick(t, d, treeRowPrefix+"a.txt", "Rename…")
	typeText(d, "bad/name")
	d.Send(key(flatte.KeyEnter))
	if d.State().treeEdit == nil || d.State().notice == "" {
		t.Fatal("rename with a separator did not stay in the field")
	}
	if b, err := os.ReadFile(filepath.Join(root, "a.txt")); err != nil || string(b) != "keep\n" {
		t.Fatalf("bad rename changed source: %q, %v", b, err)
	}
}

func TestTreeNameFieldCommitsOnOutsidePressAndCancelsOnEscape(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	d := launch(t, root)
	pick(t, d, idTreeBody, "New File…")
	typeText(d, "from-click.txt")
	d.Send(flatte.MouseEvent{Target: idTreePane, Button: flatte.MouseLeft, Action: flatte.MousePress})
	d.Settle()
	if _, err := os.Stat(filepath.Join(root, "from-click.txt")); err != nil {
		t.Fatalf("outside press did not commit: %v", err)
	}
	pick(t, d, idTreeBody, "New Folder…")
	typeText(d, "cancelled")
	d.Send(key(flatte.KeyEscape))
	if d.State().treeEdit != nil {
		t.Fatal("Escape left the name field open")
	}
	if _, err := os.Stat(filepath.Join(root, "cancelled")); !os.IsNotExist(err) {
		t.Fatalf("Escape created a folder: %v", err)
	}
}

func TestTreeF2AndCommandBackspace(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	d := launch(t, root)
	selectPath(t, d, "a.txt")
	d.Send(flatte.KeyEvent{Key: flatte.KeyF2})
	typeText(d, "renamed")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if _, err := os.Stat(filepath.Join(root, "renamed.txt")); err != nil {
		t.Fatalf("F2 rename failed: %v", err)
	}
	selectPath(t, d, "renamed.txt")
	d.Send(flatte.KeyEvent{Key: flatte.KeyBackspace, Mod: flatte.ModSuper})
	dialog, ok := d.Dialog()
	if !ok || dialog.Alert == nil || !strings.Contains(dialog.Alert.Title, "renamed.txt") {
		t.Fatalf("command-backspace alert = %+v, %v", dialog, ok)
	}
	d.Answer(flatte.DialogResult{Button: 1})
	if _, err := os.Stat(filepath.Join(root, "renamed.txt")); err != nil {
		t.Fatalf("cancelled delete changed file: %v", err)
	}
}

func TestTreeOperationsInAddedFolderSection(t *testing.T) {
	t.Parallel()
	root, outside := t.TempDir(), t.TempDir()
	state := testState(t, root)
	treeRoot, err := workspace.Scan(root, 0)
	if err != nil {
		t.Fatal(err)
	}
	state.applyScan(treeRoot, nil)
	tree, err := workspace.Scan(outside, 0)
	if err != nil {
		t.Fatal(err)
	}
	prefixPaths(tree.Root.Children, outside)
	tree.Root.Path = outside
	state.folders = []*folder{{path: outside, name: "other", entries: tree.Root, scanned: true}}
	state.rebuildTree()
	d := flatestStart(t, state)
	items := labels(d.State(), treeRowPrefix+outside)
	for _, forbidden := range []string{"Rename…", "Duplicate", treeTrashLabel()} {
		if slices.Contains(items, forbidden) {
			t.Errorf("section root offers %q: %v", forbidden, items)
		}
	}
	pick(t, d, treeRowPrefix+outside, "New File…")
	typeText(d, "created.txt")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if _, err := os.Stat(filepath.Join(outside, "created.txt")); err != nil {
		t.Fatalf("new file in added folder: %v", err)
	}
	if d.State().currentFile().path != filepath.Join(outside, "created.txt") || d.State().tabIndex(d.State().currentFile().path) < 0 {
		t.Fatalf("outside file did not open: %q, tabs=%v", d.State().currentFile().path, tabPaths(d.State()))
	}
}

func TestRenameWaitsForOldPathSaveAndKeepsDirtyBuffer(t *testing.T) {
	t.Parallel()
	root := restoreRoot(t, map[string]string{"a.txt": "a\n"})
	var writes []string
	save := func(d *deps) {
		d.savePath = func(path, content string, was workspace.Version, target workspace.FileTarget) (workspace.Saved, error) {
			writes = append(writes, path)
			return workspace.SavePath(path, content, was, target)
		}
	}
	d := launch(t, root, save)
	selectPath(t, d, "a.txt")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	typeText(d, "!")
	d.Send(cmdChord('s'))
	menu := ContextMenu(d.State(), treeRowPrefix+"a.txt")
	var rename flatte.MenuItem
	for _, item := range menu {
		if item.Label == "Rename…" {
			rename = item
			break
		}
	}
	if rename.ID == "" {
		t.Fatalf("no rename item: %v", menu)
	}
	d.Send(flatte.MenuEvent{ID: rename.ID, Target: treeRowPrefix + "a.txt"})
	typeText(d, "new")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	if len(writes) != 0 {
		t.Fatalf("a stale save wrote to %v", writes)
	}
	f := d.State().files["new.txt"]
	if f == nil || f.path != "new.txt" || !f.doc.Dirty() || f.saving {
		t.Fatalf("renamed buffer = %+v", f)
	}
	if _, err := os.Stat(filepath.Join(root, "a.txt")); !os.IsNotExist(err) {
		t.Fatalf("old path exists after rename: %v", err)
	}
}

func flatestStart(t *testing.T, state *State) *flatest.Driver[State] {
	t.Helper()
	d := flatest.Start(App(state), 160)
	t.Cleanup(d.Close)
	d.Settle()
	return d
}

func TestTreeTrashConfirmsAndClosesDirtyTabs(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "dir", "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var gotRoot, gotPath string
	trash := func(d *deps) {
		d.moveToTrash = func(r, p string) error {
			gotRoot, gotPath = r, p
			return os.RemoveAll(filepath.Join(r, filepath.FromSlash(p)))
		}
	}
	d := launch(t, root, trash)
	selectPath(t, d, "dir/a.txt")
	d.Send(key(flatte.KeyEnter))
	d.Settle()
	typeText(d, "!")
	pick(t, d, treeRowPrefix+"dir", trashLabel())
	dialog, ok := d.Dialog()
	if !ok || dialog.Alert == nil || !strings.Contains(dialog.Alert.Message, "unsaved") {
		t.Fatalf("trash alert = %+v, %v", dialog, ok)
	}
	d.Answer(flatte.DialogResult{Button: 0})
	d.Settle()
	if gotRoot != root || gotPath != "dir" {
		t.Fatalf("trash called with %q, %q", gotRoot, gotPath)
	}
	if d.State().tabIndex("dir/a.txt") >= 0 || len(d.State().files) != 0 {
		t.Fatalf("trashed tabs stayed open: tabs=%v files=%v", tabPaths(d.State()), d.State().files)
	}
	if _, err := os.Lstat(filepath.Join(root, "dir")); !os.IsNotExist(err) {
		t.Fatalf("directory remains: %v", err)
	}
}

func trashLabel() string {
	if runtime.GOOS == "darwin" {
		return "Move to Trash"
	}
	return "Delete"
}
