package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui"

	"github.com/lunguini/penne/internal/workspace"
)

type workspaceListing struct {
	tree workspace.Tree
	base treeWatchBase // what the watch compares with next
}

// NewAt returns the state for a path given on the command line: a folder
// is the workspace; a file opens in the light editor (lightedit.go).
func NewAt(path string) *State {
	if fi, err := os.Stat(path); err == nil && !fi.IsDir() {
		return NewLight(path)
	}
	return New(path)
}

// projectOf is the project a file opened on its own belongs to: the
// repository it is in (the nearest folder above it with a .git), else its
// folder. A repository at the home folder (dotfiles) or above it does not
// count for a file under home: the file's folder is the project then.
func projectOf(file string) string {
	file, _ = filepath.Abs(file)
	dir := filepath.Dir(file)
	home, _ := os.UserHomeDir()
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
	rootAbs := s.rootAbs()
	s.scanRunning = true
	flatte.Latest(fx, "workspace.scan",
		func(ctx context.Context) (workspaceListing, error) {
			started := time.Now()
			t, err := workspace.ScanContext(ctx, root, 0)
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
	for _, p := range paths {
		s.reveal(p)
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
	flatte.OpenFile(fx, "open.dialog", flatte.OpenDialog{Title: title, Directory: dir, Folders: folders},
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
	rel, err := filepath.Rel(filepath.Clean(parent), filepath.Clean(child))
	return err == nil && filepath.IsLocal(rel) && rel != "."
}

// switchTarget is a workspace to switch to once unsaved files are saved.
type switchTarget struct {
	root     string
	open     []string // files to open in it, the last shown
	awaiting bool     // saves already underway: ask again once they land
}

// requestSwitch makes root the workspace (opening the files open in it,
// the last shown), first asking about unsaved changes as quitting does.
func (s *State) requestSwitch(root string, open []string, fx flatte.Effects[State]) {
	if s.fileOp != nil {
		s.notice = "A file operation is in progress"
		return
	}
	if s.savingFiles() {
		s.switchAfterSave = &switchTarget{root: root, open: open, awaiting: true}
		return
	}
	dirty := s.dirtyFiles()
	if kept := s.keepState(); len(dirty) == 0 || kept { // unsaved edits come back when it reopens
		s.switchWorkspace(root, open, fx)
		return
	}
	if s.confirmingQuit {
		return
	}
	s.confirmingQuit = true
	flatte.Alert(fx, "switch.confirm", flatte.AlertDialog{
		Title:   unsavedTitle(dirty, "opening "+filepath.Base(root)),
		Message: "Your changes will be lost if you don't save them.",
		Buttons: []string{"Save All", "Don't Save", "Cancel"},
	}, func(s *State, button int, err error) {
		s.confirmingQuit = false
		switch {
		case err != nil:
			s.notice = "Unsaved changes — save them (" + s.chord(mSave) + ") before opening another folder."
		case button == quitSaveAll:
			s.switchAfterSave = &switchTarget{root: root, open: open}
			for _, f := range s.dirtyFiles() {
				s.saveFile(f, fx)
			}
			s.continueAfterSave(fx)
		case button == quitDiscard:
			s.switchWorkspace(root, open, fx)
		}
	})
}

// switchWorkspace makes root the workspace: the tree, find and quick
// open start over; the session's tabs and added projects come back (the
// tabs of the folder left, with absolute paths); terminals keep running.
// The first folder (after none, or the light editor) starts the services
// a workspace has.
func (s *State) switchWorkspace(root string, open []string, fx flatte.Effects[State]) {
	for key := range s.diffs {
		s.cancelDiffWork(key, fx)
	}
	s.cancelLanguageServers() // they were started for the old root
	// The first folder of a launch without one restores its terminals as
	// a launch would, unless terminals were opened meanwhile.
	terms := s.noFolder && len(s.terms.list) == 0
	services := s.noFolder // none run until a folder opens
	s.noFolder, s.light = false, false
	s.root, s.scanning, s.scanErr = root, true, nil
	s.treeEpoch++
	s.resetTreeWatch()
	s.tree = flatui.Tree{}
	s.entries = workspace.Entry{}
	s.dirs, s.expandable, s.ignored, s.pending, s.loading = map[string]bool{}, nil, nil, nil, nil
	s.fileCount, s.truncated = 0, false
	s.files, s.loadFailed = map[string]*openFile{}, nil
	s.diffs = map[string]*diffView{}
	s.changes = map[string]*changeList{}
	s.treeEdit, s.fileOp, s.emptyDirs = nil, nil, nil
	s.panes, s.pane, s.lastEditorView, s.lastEditorPath = []paneState{{viewID: 1, shown: -1}}, 0, 1, ""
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
	s.setCurrentFile(&openFile{})
	s.folders = nil
	s.recent, s.jumps = nil, nil
	s.bookmarks = nil
	s.projectSymbols = projectSymbolIndex{generation: s.projectSymbols.generation + 1}
	quickGeneration := s.quick.generation + 1
	s.find, s.quick = findState{}, quickOpen{generation: quickGeneration}
	s.branches = branchesState{}
	s.problems = problemsState{hide: s.problems.hide, currentOnly: s.problems.currentOnly} // the filters stay
	s.closeLanguage()
	s.active, s.seenCursor, s.seenFile = "", "", ""
	s.reloadCleanAfterCheck = false
	s.openOnScan = slices.Clone(open)
	s.notice = ""
	s.quitAfterSave, s.switchAfterSave = false, nil
	s.restore.last, s.restore.views, s.restore.unsaved = nil, nil, nil
	s.restore.languages, s.restore.loaded = nil, false
	s.restore.hidden, s.restore.rootCollapsed = nil, false
	s.clipboardPaste = nil
	if s.restore.dir != "" {
		s.loadState(terms, fx)
	}
	s.focus.Select(int(PaneTree))
	if len(open) > 0 {
		s.focus.Select(int(PaneEditor))
	}
	s.scan(fx)
	if services {
		s.startWorkspaceServices(fx)
	}
}
