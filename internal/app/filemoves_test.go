package app

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatest"

	"github.com/lunguini/penne/internal/lsp"
	"github.com/lunguini/penne/internal/lsp/lsptest"
	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/testwait"
)

// renameInFiles renames the file or folder from to the name to, in the
// Files tree.
func renameInFiles(t *testing.T, d *flatest.Driver[State], from, to string) {
	t.Helper()
	s := d.State()
	s.reveal(from)
	d.Settle()
	s.focus.Select(int(PaneTree))
	s.beginTreeRename(from)
	if s.treeEdit == nil {
		t.Fatal("no rename row")
	}
	s.treeEdit.name.Value = to
	d.Send(key(flatte.KeyEnter))
	waitFor(t, d, "the file renamed", func(s *State) bool { return s.fileOp == nil && s.treeEdit == nil })
	d.Settle()
}

// A refactoring is undone in a file renamed since too, open or not.
func TestUndoARefactoringAfterAFileWasRenamed(t *testing.T) {
	t.Parallel()
	for _, open := range []bool{true, false} {
		d, root := openShop(t, false)
		s := d.State()
		renameTotal(t, d)
		if !open {
			d.Send(cmdKey('w'))
			d.Settle()
		}
		renameInFiles(t, d, "cart", "basket")
		renameInFiles(t, d, "basket/cart.go", "basket.go")
		if open {
			openAll(t, d, "basket/basket.go")
		} else {
			openAll(t, d, "api/handler.go")
		}
		s.focus.Select(int(PaneEditor))
		d.Send(flatte.MenuEvent{ID: mUndo})
		if q := answerUndo(t, d, 0); strings.Contains(q.Message, "changed since") || !strings.Contains(q.Message, "basket.go") {
			t.Errorf("open %v: asked %q", open, q.Message)
		}
		waitFor(t, d, "Undo", func(s *State) bool { return strings.HasPrefix(s.notice, "Undo") && s.shared().writing == "" })
		for _, name := range []string{"api/handler.go", "basket/basket.go", "basket/twice.go"} {
			if text := readFile(t, root, name); strings.Contains(text, "Sum") {
				t.Errorf("open %v: %s keeps Sum:\n%s", open, name, text)
			}
		}
	}
}

// A file renamed in one window is the same open file in the other.
func TestAFileRenamedInOneOfTwoWindows(t *testing.T) {
	t.Parallel()
	d, _, first, second, disk := sharedWindows(t)
	focusWindow(d, first)
	first.s.reveal("sub/x.txt")
	d.Settle()
	first.s.beginTreeRename("sub/x.txt")
	first.s.treeEdit.name.Value = "new.txt"
	d.Send(key(flatte.KeyEnter))
	waitForShell(t, d, "the file renamed", func(*Shell) bool { return first.s.fileOp == nil && first.s.treeEdit == nil })
	d.Settle()
	a, b := first.s.files["sub/new.txt"], second.s.files["new.txt"]
	if a == nil || b == nil || a.fileDoc != b.fileDoc || second.s.currentFile().openFile != b {
		t.Fatalf("first %v, second %v shows %q", a != nil, b != nil, second.s.currentFile().path)
	}
	for _, w := range []*shellWindow{first, second, first} {
		w.s.checkDisk([]*openFile{w.s.fileOf(a.fileDoc)}, w.fx)
		d.Settle()
		if a.disk != nil {
			t.Fatalf("said to be changed on disk: %+v", a.disk)
		}
	}
	focusWindow(d, second)
	typeIn(d, "B")
	d.Send(cmdKey('s'))
	waitForShell(t, d, "the save", func(*Shell) bool { return !b.doc.Dirty() && !b.saving })
	text, _ := os.ReadFile(filepath.Join(filepath.Dir(disk), "new.txt"))
	if _, err := os.Stat(disk); err == nil || !strings.Contains(string(text), "B") {
		t.Errorf("new.txt %q, the old name: %v", text, err)
	}
}

// Go Back, a file's Local History and the user's comments go on under the
// new name.
func TestWhatIsKeptOfARenamedFile(t *testing.T) {
	t.Parallel()
	d, root, _ := reviewing(t)
	s := d.State()
	draftAt(t, d, "EIGHT", "look here", key(flatte.KeyEscape))
	if err := s.localStore().Mark("a.txt", []byte("older\n"), keptSaved); err != nil {
		t.Fatal(err)
	}
	s.navigationBack = []place{{path: "a.txt", line: 2}}
	renameInFiles(t, d, "a.txt", "z.txt")
	if text := readFile(t, root, "z.txt"); text == "" {
		t.Fatal("not renamed")
	}
	if got := kept(t, s, "z.txt"); !slices.Contains(got, keptSaved) || len(kept(t, s, "a.txt")) != 0 {
		t.Errorf("Local History of z.txt: %v; of a.txt: %v", got, kept(t, s, "a.txt"))
	}
	if c := s.agents.comments[0]; c.Path != "z.txt" {
		t.Errorf("the comment stays on %q", c.Path)
	}
	s.focus.Select(int(PaneEditor))
	s.navigateBack(firstFx(s))
	waitFor(t, d, "Go Back", func(s *State) bool { return s.currentFile().path == "z.txt" && s.currentFile().ready() })
}

// movedCases tie one thing of each of pathFollowers to the path and say
// which it is tied to now.
var movedCases = map[string]struct {
	tie func(s *State, path string)
	at  func(s *State) string
}{
	"Undo of changes across files": {
		func(s *State, path string) {
			s.shared().changes = []*changeSet{{files: []*changedFile{{disk: s.diskPath(path)}}}}
		},
		func(s *State) string { return namedIn(s, s.shared().changes[0].files[0].disk) }},
	"read-only files agreed to": {
		func(s *State, path string) { s.shared().allowReadOnly(s.diskPath(path)) },
		func(s *State) string { return namedIn(s, anyKey(s.shared().readOnlyOK)) }},
	"language servers' documents": { // opened again under its new name
		func(s *State, path string) {},
		func(s *State) string { return anyKey(s.servers.docs) }},
	"open files": {
		func(s *State, path string) {},
		func(s *State) string { return s.files[anyKey(s.files)].path }},
	"tabs": {
		func(s *State, path string) { s.lastEditorPath = path },
		func(s *State) string {
			if s.lastEditorPath != s.panes[0].tabs[0].path {
				return "not one: " + s.lastEditorPath
			}
			return s.panes[0].tabs[0].path
		}},
	"recent files": {
		func(s *State, path string) { s.recent = []string{path} },
		func(s *State) string { return s.recent[0] }},
	"bookmarks": {
		func(s *State, path string) { s.bookmarks = []restore.Bookmark{{Path: path}} },
		func(s *State) string { return s.bookmarks[0].Path }},
	"Go Back": {
		func(s *State, path string) {
			s.navigationBack = []place{{path: diffTab(diffKey(path, "HEAD")), line: 1}}
		},
		func(s *State) string { return strings.TrimPrefix(s.navigationBack[0].path, diffPrefix) }},
	"places to show": {
		func(s *State, path string) { s.jumps = map[string]place{path: {path: path, line: 1}} },
		func(s *State) string { return s.jumps[anyKey(s.jumps)].path }},
	"files that did not load": {
		func(s *State, path string) { s.loadFailed = map[string]bool{path: true} },
		func(s *State) string { return anyKey(s.loadFailed) }},
	"commands that wait": {
		func(s *State, path string) { s.command.waits = map[string][]*commandWait{path: {{}}} },
		func(s *State) string { return anyKey(s.command.waits) }},
	"kept state": {
		func(s *State, path string) { s.restore.views = map[string]restore.View{path: {Line: 1}} },
		func(s *State) string { return anyKey(s.restore.views) }},
	"find": {
		func(s *State, path string) { s.find.key.path = path },
		func(s *State) string { return s.find.key.path }},
	"search results": {
		func(s *State, path string) {
			s.search.rows = []searchRow{{kind: searchFile, path: path, disk: s.diskPath(path), label: path}, {kind: searchHit, path: path}}
		},
		func(s *State) string {
			file, hit := s.search.rows[0], s.search.rows[1]
			if file.path != hit.path || file.label != file.path || file.disk != s.diskPath(file.path) {
				return "not one: " + file.label + " " + file.disk + " " + hit.path
			}
			return hit.path
		}},
	"problems": {
		func(s *State, path string) {
			s.problems.elsewhere = map[string]map[string][]lsp.Diagnostic{path: {"x": nil}}
		},
		func(s *State) string { return anyKey(s.problems.elsewhere) }},
	"diffs": {
		func(s *State, path string) { s.diffs = map[string]*diffView{path: {path: path, rev: "HEAD"}} },
		func(s *State) string { return s.diffs[anyKey(s.diffs)].path }},
	"histories": {
		func(s *State, path string) {
			s.histories = map[string]*historyList{localKey(path, 1, 2, false): {path: path, local: true}}
		},
		func(s *State) string {
			hl := s.histories[anyKey(s.histories)]
			if anyKey(s.histories) != localKey(hl.path, 1, 2, false) {
				return "not one: " + anyKey(s.histories)
			}
			return hl.path
		}},
	"merges": {
		func(s *State, path string) { s.merges = map[string]*mergeView{path: {path: path}} },
		func(s *State) string { return s.merges[anyKey(s.merges)].path }},
	"accepted changes": {
		func(s *State, path string) {
			s.agents.accepted = map[string]map[string]bool{acceptedKey("a", path): {"x": true}}
		},
		func(s *State) string { return strings.TrimPrefix(anyKey(s.agents.accepted), acceptedKey("a", "")) }},
	"comments": {
		func(s *State, path string) {
			s.agents.comments = []restore.Comment{{ID: "1", Session: "a", Path: path, Body: "look"}}
		},
		func(s *State) string { return s.agents.comments[0].Path }},
	"second opinions": {
		func(s *State, path string) {
			s.agents.opinions = []restore.Opinion{{Review: "a", Found: []restore.Mistake{{Path: path, Says: "x"}}}}
		},
		func(s *State) string { return s.agents.opinions[0].Found[0].Path }},
	"a row cut or dragged in Files": {
		tie: func(s *State, path string) { s.treeCut = path },
		at:  func(s *State) string { return s.treeCut },
	},
	"a failed commit's output": {
		func(s *State, path string) { s.commit.failedTop = onDisk(s.rootAbs(), path) },
		func(s *State) string { return namedIn(s, s.commit.failedTop) }},
	"Files": {
		func(s *State, path string) { s.emptyDirs = map[string]bool{path: true} },
		func(s *State) string { return anyKey(s.emptyDirs) }},
}

// namedIn is what s calls the file at disk.
func namedIn(s *State, disk string) string {
	if rel, ok := within(s.rootAbs(), disk); ok {
		return rel
	}
	return disk
}

func anyKey[V any](m map[string]V) string {
	for k := range m {
		return k
	}
	return ""
}

// Everything kept by a file's path has its new name after a rename of it, or
// of its folder, in Files: in that window and in one of another folder.
func TestEverythingGoesWithARenamedFile(t *testing.T) {
	t.Parallel()
	for _, fo := range pathFollowers() {
		if _, ok := movedCases[fo.name]; !ok {
			t.Errorf("no case for %q", fo.name)
		}
	}
	fake := lsptest.New()
	d, sh := launchShell(t, restoreRoot(t, map[string]string{"dir/sub/x.go": "package x\n"}), stateOff(), withLanguageServer(fake))
	root := sh.windows[""].s.rootAbs()
	openFolderIn(t, d, filepath.Join(root, "dir", "sub"))
	first, second := sh.windows[""], sh.windows[sh.order()[1]]
	openIn(t, d, first, "dir/sub/x.go")
	openIn(t, d, second, "x.go")
	d.Settle()
	fake.WaitFor(t, "textDocument/didOpen", 1) // else the first rename may come before it
	names := []string{"dir/sub/x.go", "x.go"}
	for _, step := range []struct{ from, to, first, second string }{
		{"dir/sub/x.go", "dir/sub/y.go", "dir/sub/y.go", "y.go"},
		{"dir", "new", "new/sub/y.go", filepath.Join(root, "new/sub/y.go")}, // the second's own folder goes away
	} {
		for i, w := range []*shellWindow{first, second} {
			for _, c := range movedCases {
				c.tie(w.s, names[i])
			}
		}
		from, to := filepath.Join(root, step.from), filepath.Join(root, step.to)
		if err := os.Rename(from, to); err != nil {
			t.Fatal(err)
		}
		first.s.moved(&fileMove{from: from, to: to, realFrom: from, realTo: to, files: filesUnder(to)}, first.fx)
		names = []string{step.first, step.second}
		for i, w := range []*shellWindow{first, second} {
			for name, c := range movedCases {
				if got := c.at(w.s); got != names[i] {
					t.Errorf("%s renamed, window %d: %s is at %q, not %q", step.from, i+1, name, got, names[i])
				}
			}
		}
	}
	for _, name := range []string{"dir/sub/x.go", "dir/sub/y.go", "new/sub/y.go"} { // open once under each name, and closed but for the last
		about := func(method string) (n int) {
			for _, m := range fake.Messages("textDocument/" + method) {
				if strings.Contains(string(m.Params), "/"+name) {
					n++
				}
			}
			return n
		}
		closed := 1
		if name == "new/sub/y.go" {
			closed = 0
		}
		if name == "dir/sub/y.go" && about("didOpen") == 0 { // both renames before the server was told
			closed = 0
		} else {
			testwait.Until(t, "the server told of "+name, func() bool { return about("didOpen") == 1 && about("didClose") == closed })
		}
	}
}

// pathsHeld are the fields of the app's state that hold a file's path, or are
// by path, and why each is right when the file is renamed: a pathFollower's
// name, or what else keeps it so.
var pathsHeld = map[string]string{
	"app.openFile.path":              "open files",
	"app.State.files":                "open files",
	"app.paneTab.path":               "tabs",
	"app.State.lastEditorPath":       "tabs",
	"app.State.seenFile":             "tabs",
	"app.State.followed":             "recent files",
	"restore.Bookmark.Path":          "bookmarks",
	"app.place.path":                 "Go Back",
	"app.State.jumps":                "places to show",
	"app.State.loadFailed":           "files that did not load",
	"app.commandState.waits":         "commands that wait",
	"app.restoring.languages":        "kept state",
	"app.restoring.indents":          "kept state",
	"app.restoring.unsaved":          "kept state",
	"app.restoring.views":            "kept state",
	"app.findKey.path":               "find",
	"app.searchRow.path":             "search results",
	"app.searchRow.disk":             "search results",
	"app.searchState.collapsed":      "search results",
	"app.problemsState.elsewhere":    "problems",
	"app.problemsState.folded":       "problems",
	"app.diffView.path":              "diffs",
	"app.State.diffs":                "diffs",
	"app.historyList.path":           "histories",
	"app.State.histories":            "histories",
	"app.mergeView.path":             "merges",
	"app.State.merges":               "merges",
	"app.agentState.accepted":        "accepted changes",
	"app.agentState.looks":           "accepted changes",
	"app.needleText.path":            "made anew from the list, which is read again",
	"app.finding.path":               "made anew from the list, which is read again",
	"app.findingAt.path":             "made anew from the list, which is read again",
	"app.agentState.shownNew":        "a hint: at worst the walk shows a new change once more",
	"app.State.renames":              "diffs",
	"restore.Comment.Path":           "comments",
	"restore.Mistake.Path":           "second opinions",
	"app.agentState.asking":          "by a review's ID, no path",
	"app.agentState.rounds":          "by a review's ID, no path",
	"app.languageState.docs":         "language servers' documents",
	"app.State.emptyDirs":            "Files",
	"app.folder.path":                "Files",
	"app.changedFile.disk":           "Undo of changes across files",
	"app.hub.readOnlyOK":             "read-only files agreed to",
	"app.hub.wroteAt":                "told by hub.wrote, under both names",
	"app.State.dirs":                 "made anew from the tree, which is read again",
	"app.State.expandable":           "made anew from the tree, which is read again",
	"app.State.twins":                "made anew from the tree, which is read again",
	"app.State.joined":               "made anew from the tree, which is read again",
	"app.State.ignored":              "made anew from the tree, which is read again",
	"app.State.repos":                "made anew from the tree, which is read again",
	"app.State.pending":              "made anew from the tree, which is read again",
	"app.State.loading":              "made anew from the tree, which is read again",
	"app.State.sections":             "made anew from the tree, which is read again",
	"app.State.gitStates":            "made anew from the tree, which is read again",
	"app.crumbRow.path":              "made anew from the tree, which is read again",
	"app.symbolWatch.root":           "made anew from the tree, which is read again",
	"app.commitSaves.top":            "a commit that waits for its saves, given up when the repository is another",
	"app.State.reviewed":             "a branch's files have the names its commits give them",
	"app.projectSymbolIndex.root":    "made anew from the tree, which is read again",
	"app.treeWatchState.root":        "made anew from the tree, which is read again",
	"app.State.changes":              "listed again after a rename (refreshChanges)",
	"app.changeList.dir":             "listed again after a rename (refreshChanges)",
	"app.changeItem.path":            "listed again after a rename (refreshChanges)",
	"app.changeRow.path":             "listed again after a rename (refreshChanges)",
	"app.configChange.path":          "listed again after a rename (refreshChanges)",
	"app.problem.path":               "made anew after each Handle",
	"app.completion.path":            "a popover, closed by going on",
	"app.docInfo.path":               "a popover, closed by going on",
	"app.tagLink.path":               "the text's version is another after a rename at most once: read again",
	"app.indentPicker.path":          "a popover, closed by going on",
	"app.languagePicker.path":        "a popover, closed by going on",
	"app.movePicker.root":            "a popover, closed by going on",
	"app.movePicker.stateRoot":       "a popover, closed by going on",
	"app.hub.importsUnserved":        "by language, not by path",
	"app.State.madeFile":             "only until the file just made is open",
	"app.languagePicker.root":        "a popover, closed by going on",
	"app.navigationTarget.path":      "a popover, closed by going on",
	"app.prompt.path":                "a popover, closed by going on",
	"app.quickCandidate.path":        "a popover, closed by going on",
	"app.quickEntry.symbolPath":      "a popover, closed by going on",
	"app.quickFix.path":              "a popover, closed by going on",
	"app.previewFile.path":           "made anew for the picked result, which follows",
	"app.quickPreview.path":          "a popover, closed by going on",
	"app.quickSymbolSource.openPath": "a popover, closed by going on",
	"app.quickSymbolSource.path":     "a popover, closed by going on",
	"app.renamePreviewFile.path":     "refused once its files are elsewhere",
	"app.renamePreviewState.root":    "refused once its files are elsewhere",
	"app.snippetSession.path":        "ends when the caret leaves its file",
	"app.livePictures.file":          "a cache: made again",
	"app.livePictures.root":          "a cache: made again",
	"app.State.mdImages":             "a cache: made again",
	"app.hitLine.path":               "a cache: made again",
	"app.wrapKey.path":               "a cache: made again",
	"app.treeEdit.root":              "the rename itself",
	"app.treeEdit.stateRoot":         "the rename itself",
	"app.treeOperation.stateRoot":    "the rename itself",
	"app.diffView.disk":              "lines, not a path",
	"app.treeOperation.root":         "the rename itself",
	"app.State.root":                 "the workspace's own folder or file, or Penne's",
	"app.localHistory.root":          "the workspace's own folder or file, or Penne's",
	"app.restoring.dir":              "the workspace's own folder or file, or Penne's",
	"app.serverInfo.path":            "the workspace's own folder or file, or Penne's",
	"app.settingsState.path":         "the workspace's own folder or file, or Penne's",
	"app.languagesRead.dir":          "the workspace's own folder or file, or Penne's",
	"app.space.file":                 "the workspace's own folder or file, or Penne's",
	"app.switchTarget.root":          "the workspace's own folder or file, or Penne's",
	"app.commitState.failedTop":      "a failed commit's output",
	"app.outputPage.top":             "a failed commit's output",
	"app.State.removed":              "folders that are gone, looked for again",
	"app.branchAction.top":           "a repository's top, asked of git again",
	"app.gitLog.top":                 "a repository's top, asked of git again",
	"app.State.branchesSeen":         "a repository's top, asked of git again",
	"app.hiddenProject.path":         "a project hidden by its folder: it shows again",
	"app.serviceKey.root":            "a server's folder: another starts for the new one",
	"app.terminal.dir":               "the shell's own",
	"restore.Term.Dir":               "the shell's own",
	"app.commandState.fresh":         "a file asked for that is not there yet",
	"restore.Info.File":              "as the disk has it: written anew from the state",
	"restore.Info.Root":              "as the disk has it: written anew from the state",
	"restore.ClosedTab.Path":         "as the disk has it: written anew from the state",
	"restore.Pane.Path":              "as the disk has it: written anew from the state",
	"restore.Tab.Path":               "as the disk has it: written anew from the state",
	"restore.Workspace.File":         "as the disk has it: written anew from the state",
	"restore.Workspace.Path":         "as the disk has it: written anew from the state",
	"restore.Workspace.Root":         "as the disk has it: written anew from the state",
	"restore.editorState.Path":       "as the disk has it: written anew from the state",
	"app.State.statusFiles":          "read again after a rename, a working tree at a time",
	"app.State.accepted":             "not by path",
	"app.State.commitMessages":       "not by path",
	"app.State.pointRects":           "not by path",
	"app.State.rects":                "not by path",
	"app.State.splitRects":           "not by path",
	"app.State.stripTabs":            "not by path",
	"app.hub.stores":                 "not by path",
	"app.languageState.missing":      "not by path",
	"app.languageState.vue":          "looked for again after a move (moveLanguageDocs)",
	"app.languageState.lookedFor":    "one looked for under its old name is looked for once more",
	"app.languageService.dir":        "a server's program, running already",
	"app.outlineState.collapsed":     "not by path",
	"app.problemsState.heights":      "not by path",
	"app.problemsState.linting":      "not by path",
	"app.problemsState.lintAgain":    "not by path",
}

// A new field that holds a path has to say here how it goes with a rename.
func TestNoPathIsForgotten(t *testing.T) {
	t.Parallel()
	keyed := []reflect.Type{reflect.TypeFor[State](), reflect.TypeFor[hub](), reflect.TypeFor[restoring](), reflect.TypeFor[agentState](), reflect.TypeFor[commandState](), reflect.TypeFor[problemsState](), reflect.TypeFor[searchState](), reflect.TypeFor[languageState](), reflect.TypeFor[outlineState]()}
	ends := []string{"path", "paths", "disk", "file", "files", "root", "top", "dir"}
	found, seen := map[string]bool{}, map[reflect.Type]bool{}
	var walk func(reflect.Type)
	walk = func(ty reflect.Type) {
		if seen[ty] {
			return
		}
		seen[ty] = true
		switch ty.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array:
			walk(ty.Elem())
		case reflect.Map:
			walk(ty.Key())
			walk(ty.Elem())
		case reflect.Struct:
			pkg, ours := strings.CutPrefix(ty.PkgPath(), "github.com/lunguini/penne/internal/")
			if !ours {
				return
			}
			for i := range ty.NumField() {
				f := ty.Field(i)
				walk(f.Type)
				of := f.Type
				for of.Kind() == reflect.Pointer || of.Kind() == reflect.Slice {
					of = of.Elem()
				}
				name := strings.ToLower(f.Name)
				named := of.Kind() == reflect.String && slices.ContainsFunc(ends, func(end string) bool { return strings.HasSuffix(name, end) })
				byName := of.Kind() == reflect.Map && of.Name() == "" && of.Key() == reflect.TypeFor[string]() && slices.Contains(keyed, ty)
				if (named || byName) && (pkg == "app" || pkg == "restore") {
					found[ty.String()+"."+f.Name] = true
				}
			}
		}
	}
	walk(reflect.TypeFor[State]())
	for name := range found {
		if pathsHeld[name] == "" {
			t.Errorf("%s holds a path: say in pathsHeld how it goes with a rename (a new row of pathFollowers?)", name)
		}
	}
	for name := range pathsHeld {
		if !found[name] {
			t.Errorf("%s is gone: take it out of pathsHeld", name)
		}
	}
}
