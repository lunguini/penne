package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"

	"github.com/lunguini/penne/internal/restore"
	"github.com/lunguini/penne/internal/workspace"
)

type workspaceListing struct {
	tree workspace.Tree
	base treeWatchBase // what the watch compares with next
}

// NewAt returns the state for a path given on the command line: a folder
// opens its own workspace, a workspace file its workspace; another file
// opens in the light editor (lightedit.go).
func NewAt(path string) *State {
	if fi, err := os.Stat(path); err == nil && !fi.IsDir() && restore.IsWorkspaceFile(path) {
		if abs, err := filepath.Abs(path); err == nil {
			if sh, err := restore.ReadShared(abs); err == nil {
				s := New(sh.Folders[0])
				s.space = space{id: abs, name: sh.Name, file: abs}
				return s
			}
		}
	}
	if fi, err := os.Stat(path); err == nil && !fi.IsDir() {
		return NewLight(path)
	}
	return New(path)
}

// projectOf is the project a file opened on its own belongs to: the
// repository it is in (the nearest folder above it with a .git), else its
// folder. A repository at the home folder (dotfiles) or above it does not
// count for a file under home: the file's folder is the project then.
func projectOf(file, home string) string {
	file, _ = filepath.Abs(file)
	dir := filepath.Dir(file)
	for d := dir; ; d = filepath.Dir(d) {
		if home != "" && d == filepath.Clean(home) {
			return dir // reached home: no repository under it
		}
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil { // a folder, or a worktree's file
			return d
		}
		if filepath.Dir(d) == d {
			return dir
		}
	}
}

// scan reads the workspace off the loop, then opens openOnScan if set. A
// newer scan (another folder opened meanwhile) supersedes an older one.
func (s *State) scan(fx flatte.Effects[State]) {
	s.cancelTreeWatch()
	root := s.root
	s.treeEpoch++
	s.loading = map[string]bool{}
	rootAbs, budget := s.rootAbs(), s.deps.scanBudget
	s.scanRunning = true
	flatte.Latest(fx, "workspace.scan",
		func(ctx context.Context) (workspaceListing, error) {
			started := time.Now()
			t, err := workspace.ScanContext(ctx, root, budget)
			if err != nil {
				return workspaceListing{}, err
			}
			base, err := watchedSince(ctx, rootAbs, t.Root, started)
			return workspaceListing{tree: t, base: base}, err
		},
		func(s *State, listing workspaceListing, err error) {
			s.scanRunning = false
			if s.root != root {
				return
			}
			s.applyScan(listing.tree, err)
			if err == nil {
				s.startProjectSymbolIndex(fx)
			}
			s.refreshQuickTree(fx) // a launcher opened before the scan landed
			if s.treeWatch.root == rootAbs {
				base := treeWatchBase{dirs: []string{rootAbs}, ready: s.treeWatch.base.ready}
				if err == nil {
					base = listing.base
				}
				s.treeWatch.base = base
			}
			s.reloadPendingDirs(fx)
			s.openScanned(fx)
			s.syncFileIndex(fx)
			s.loadWanted(fx)
		})
}

// openScanned opens openOnScan (the files Penne was started with or asked
// to open meanwhile) once the tree and the restored tabs are in place,
// beside those tabs.
func (s *State) openScanned(fx flatte.Effects[State]) {
	if len(s.openOnScan) == 0 || !s.scanned() {
		return
	}
	paths := s.openOnScan
	s.openOnScan = nil
	s.onboard.shown = false // the files asked for show; the welcome comes at a launch without any
	for _, p := range paths {
		if !isPage(p) {
			s.follow(p)
		}
		s.openTab(p, true, fx)
	}
}

// scanned reports that the workspace tree and the restored tabs are in
// place, so a file opened now stays open.
func (s *State) scanned() bool {
	return !s.scanning && !s.scanRunning && s.scanErr == nil && s.restore.started && !s.restore.pending
}

// openDialog is File ▸ Open… (files) and Open Folder… (folders).
func (s *State) openDialog(folders bool, fx flatte.Effects[State]) {
	title := "Open"
	if folders {
		title = "Open Folder"
	}
	dir, _ := filepath.Abs(s.root)
	s.chooseOpen(fx, "open.dialog", flatte.OpenDialog{Title: title, Directory: dir, Folders: folders},
		func(s *State, paths []string, err error) {
			switch {
			case err != nil:
				s.notice = "Could not show the open dialog: " + err.Error()
			case len(paths) > 0:
				s.openPath(paths[0], fx)
			}
		})
}

// openPath opens what the user chose: a file inside the workspace in the
// editor, as one elsewhere; a folder as the workspace.
func (s *State) openPath(p string, fx flatte.Effects[State]) {
	p, err := filepath.Abs(p)
	if err != nil {
		s.notice = err.Error()
		return
	}
	fi, err := os.Stat(p)
	if err != nil {
		s.notice = "Could not open " + filepath.Base(p) + ": " + err.Error()
		return
	}
	if fi.IsDir() {
		s.requestSwitch(p, nil, fx)
		return
	}
	if restore.IsWorkspaceFile(p) {
		s.openWorkspaceFile(p, fx)
		return
	}
	if rel, ok := within(s.root, p); ok {
		s.reveal(rel)
		s.openTab(rel, true, fx)
		return
	}
	s.openTab(nameIn(s.root, p), true, fx) // another folder's: beside this one's
}

// within reports p's path relative to root, when p is inside it.
func within(root, p string) (string, bool) {
	r, err := filepath.Abs(root)
	if err != nil || !pathWithin(r, p) {
		return "", false
	}
	rel, err := filepath.Rel(r, p)
	return filepath.ToSlash(rel), err == nil
}

// pathWithin reports whether child is inside parent (not parent itself),
// by their names: both absolute, or both relative to one folder. Symlinks
// are inTree's.
func pathWithin(parent, child string) bool {
	if parent == "" || child == "" {
		return false
	}
	rel, ok := workspace.Within(parent, child)
	return ok && rel != "."
}

// switchTarget is a workspace to switch to (once unsaved files are
// saved): its ID, root, and files to open in it, the last shown.
type switchTarget struct {
	id, root string
	open     []string
	space    space // the workspace's name, file and settings, as known before it loads
	awaiting bool  // saves already underway: ask again once they land
	stopBusy bool  // the user agreed to stop the commands plain shells are running
}

// folderTarget is root's own workspace, opening open in it.
func folderTarget(root string, open []string) switchTarget {
	return switchTarget{id: restore.FolderID(root), root: root, open: open}
}

// requestSwitch makes root's own workspace the one open (opening the files
// open in it, the last shown), as requestSwitchTo does.
func (s *State) requestSwitch(root string, open []string, fx flatte.Effects[State]) {
	s.requestSwitchTo(folderTarget(root, open), fx)
}

// requestSwitchTo makes t the workspace open: the one left is kept (its
// unsaved edits too) to come back as it was, else it asks about unsaved
// changes as quitting does. It is the one way into another workspace
// (Open Folder, a file of another project, the light editor's promotion,
// the switcher, the launcher, the welcome, workspace files): where a
// workspace opens (this window, or a new window tab) is decided here.
func (s *State) requestSwitchTo(t switchTarget, fx flatte.Effects[State]) {
	if s.shell != nil && s.shell.openWorkspace(s, t) {
		return // in its own window tab
	}
	if s.fileOpBusy() {
		return
	}
	if s.saveWait() != "" {
		t.awaiting = true
		s.switchAfterSave = &t
		return
	}
	if busy := s.busyPlainTerminals(); len(busy) > 0 && !t.stopBusy && !s.noFolder {
		s.confirmStopBusy(len(busy), "leaving this workspace", "Switch", func(s *State) {
			t.stopBusy = true
			s.requestSwitchTo(t, fx)
		}, nil, fx)
		return
	}
	dirty, comments, why := s.leftBehind()
	if len(dirty)+comments == 0 { // unsaved edits come back when it reopens
		s.switchTo(t, fx)
		return
	}
	if s.confirmingQuit {
		return
	}
	name := filepath.Base(t.root)
	if t.space.name != "" {
		name = t.space.name
	}
	// A question was up: an auto-save begun meanwhile lands first.
	leave := func(s *State) {
		if s.saveWait() != "" {
			s.requestSwitchTo(t, fx)
			return
		}
		s.switchTo(t, fx)
	}
	if len(dirty) == 0 {
		s.confirmLosing(comments, why, "opening "+name, "Open Anyway", func(s *State) { s.requestSwitchTo(t, fx) }, leave, func(*State) {}, fx)
		return
	}
	s.confirmingQuit = true
	s.alert(fx, "switch.confirm", flatte.AlertDialog{
		Title:   unsavedTitle(dirty, "opening "+name),
		Message: unsavedMessage(comments, why),
		Buttons: []string{"Save All", "Don't Save", "Cancel"},
	}, func(s *State, button int, err error) {
		s.confirmingQuit = false
		switch {
		case err != nil:
			s.notice = "Unsaved changes — save them (" + s.chord(mSave) + ") before opening another folder."
		case button == quitSaveAll:
			s.switchAfterSave = &t
			for _, f := range s.unsavedHere() {
				s.saveFile(f, fx)
			}
			s.continueAfterSave(fx)
		case button == quitDiscard:
			leave(s)
		}
	})
}

// switchTo makes t the workspace open: the tree, find and quick open
// start over, and t's own tabs, folders, layout, terminals and settings
// come back. The terminals of the workspace left let go of their shells,
// which keep running in zmx to come back with it (plain shells end and
// come back fresh, their history kept); a launch with no folder (or the
// light editor) hands the terminals it opened to its first workspace
// instead, and starts the services a workspace has.
func (s *State) switchTo(t switchTarget, fx flatte.Effects[State]) {
	s.endWaits(fx) // its tabs go
	root, open := t.root, t.open
	for key := range s.diffs {
		s.cancelDiffWork(key, fx)
	}
	s.stopMove()
	s.endTreeDrag("", false)
	s.leaveLanguageServers() // they were started for the old root (another window's stay)
	s.endOpinions()
	terms := true
	if s.noFolder {
		terms = len(s.terms.list) == 0
	} else {
		s.closeAllTerminals() // kept with the workspace left (keepState)
	}
	services := s.noFolder // none run until a folder opens
	s.noFolder, s.light, s.newTab = false, false, false
	s.space = space{id: t.id, name: t.space.name, file: t.space.file, settings: s.space.settings, project: s.space.project}
	if t.id == restore.FolderID(root) {
		s.space.id = ""
	}
	s.root, s.scanning, s.scanErr = root, true, nil
	s.treeEpoch++
	s.resetTreeWatch()
	s.tree = flatui.Tree{}
	s.entries = workspace.Entry{}
	s.treeFindData, s.fileList = treeFindSnapshot{}, nil
	s.dirs, s.expandable, s.ignored, s.pending, s.loading = map[string]bool{}, nil, nil, nil, nil
	s.cancelFileIndex()
	s.revealWant = ""
	s.files, s.loadFailed = map[string]*openFile{}, nil
	s.diffs = map[string]*diffView{}
	s.dropBranchReviews()
	s.changes = map[string]*changeList{}
	s.treeEdit, s.fileOp, s.emptyDirs, s.moveAsk, s.treeCut = nil, nil, nil, nil, "" // each of the folder left
	s.panes, s.pane, s.lastEditorView, s.lastEditorPath = []paneState{{viewID: s.viewBase + 1, shown: -1}}, 0, s.viewBase+1, ""
	s.splits = leafBox(0)
	if len(s.terms.list) > 0 {
		p := s.ensureTerminalLeaf()
		if p >= 0 {
			for _, tm := range s.terms.list {
				s.panes[p].tabs = append(s.panes[p].tabs, paneTab{terminal: tm})
			}
			s.panes[p].shown = min(max(s.terms.cur, 0), len(s.panes[p].tabs)-1)
		}
	} else {
		s.terms.open = false
	}
	s.setActiveTabs(nil)
	s.setCurrentFile(fileAt(""))
	s.folders = nil
	s.recent, s.jumps, s.closedTabs = nil, nil, nil
	s.navigationBack, s.navigationForward, s.navigationWatch = nil, nil, navigationWatch{}
	s.lastEdits, s.lastEditAt, s.treeShown = nil, 0, ""
	s.bookmarks = nil
	s.projectSymbols = projectSymbolIndex{generation: s.projectSymbols.generation + 1}
	quickGeneration := s.quick.generation + 1
	s.find, s.quick = findState{}, quickOpen{generation: quickGeneration}
	s.branches = branchesState{}
	s.problems = problemsState{hide: s.problems.hide, currentOnly: s.problems.currentOnly} // the filters stay
	s.closeLanguage()
	s.closeIndent()
	s.active, s.seenCursor, s.seenFile = "", "", ""
	s.reloadCleanAfterCheck = false
	s.openOnScan = slices.Clone(open)
	s.notice = ""
	s.quitAfterSave, s.leaveAfterChange, s.leaveNow, s.switchAfterSave, s.lossTold = false, "", false, nil, false
	s.restore.last, s.restore.views, s.restore.unsaved = nil, nil, nil
	s.restore.languages, s.restore.indents, s.restore.loaded = nil, nil, false
	s.restore.hidden, s.restore.rootCollapsed, s.restore.tree = nil, false, nil
	s.clipboardPaste = nil
	if s.restore.dir != "" {
		s.loadState(terms, fx)
	}
	s.focus.Select(int(PaneTree))
	if len(open) > 0 {
		s.focus.Select(int(PaneEditor))
	}
	s.scan(fx)
	s.recoverChanges(fx)
	s.gitStates, s.statusFiles, s.sections = nil, nil, nil // of the folder left
	if services {
		s.startWorkspaceServices(fx)
		return
	}
	s.followBranches(fx)
	s.readGitStatus(false, nil, fx)
}
