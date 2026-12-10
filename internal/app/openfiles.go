package app

import (
	"os"
	"path/filepath"

	"github.com/lunguini/flatte"

	"github.com/lunguini/penne/internal/restore"
)

// openFiles opens what the system asked Penne to open: files double-clicked
// in Finder, dropped on the Dock icon or given to `open -a Penne`, at
// launch or while it runs. Each opens as `penne <path>` would (openSystem).
func (s *State) openFiles(paths []string, fx flatte.Effects[State]) {
	for _, p := range paths {
		s.openSystem(p, fx)
	}
}

// openSystem opens one path the system handed over, where routeOpen
// says: a folder becomes the workspace (asking about unsaved changes
// first, as Open Folder does); a file of the workspace opens as a tab once
// the scan and the restored tabs are in place; a file of no open
// workspace opens in the light editor when no workspace is open, else in
// its project, or beside this workspace when leaving it would lose
// unsaved edits.
func (s *State) openSystem(p string, fx flatte.Effects[State]) {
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
	if !fi.IsDir() && restore.IsWorkspaceFile(p) {
		s.openWorkspaceFile(p, fx)
		return
	}
	switch s.routeOpen(p, fi.IsDir()) {
	case routeFolder:
		s.requestSwitch(p, nil, fx)
	case routeWorkspace:
		s.openWhenScanned(nameIn(s.root, p), fx)
	case routeLight:
		s.openLight(p, fx)
	case routeProject:
		root := projectOf(p)
		rel, _ := within(root, p)
		if rel == "" { // a path within root by its real path only
			rel = nameIn(root, p)
		}
		s.requestSwitch(root, []string{rel}, fx) // canLeave said it keeps
	case routeBeside:
		s.openTab(nameIn(s.root, p), true, fx)
	}
}

// openRoute is where a path handed to Penne opens.
type openRoute int

const (
	routeNone      openRoute = iota // nowhere: it is the workspace already
	routeFolder                     // a folder: it becomes the workspace
	routeWorkspace                  // a tab in the workspace, whose project holds it
	routeLight                      // a tab in the light editor
	routeProject                    // its project (projectOf) becomes the workspace
	routeBeside                     // a tab beside the workspace, by its absolute path
)

// routeOpen decides where abs (a folder when dir) opens. A window holds
// one workspace or the light editor, so a file of no open workspace goes
// to the light editor only while no workspace is open.
func (s *State) routeOpen(abs string, dir bool) openRoute {
	switch {
	case dir && !s.noFolder && realPath(abs) == realPath(s.rootAbs()):
		return routeNone
	case dir:
		return routeFolder
	case s.noFolder: // the light editor, or no folder yet
		return routeLight
	case !filepath.IsAbs(nameIn(s.root, abs)) || s.folderOf(abs) != nil:
		return routeWorkspace
	case s.shell != nil: // a window per workspace: the light editor's window
		return routeLight
	case s.canLeave():
		return routeProject
	}
	return routeBeside
}

// openWhenScanned opens the workspace file name as a tab now, or once the
// scan and the restored tabs land (a launch's files arrive before them).
func (s *State) openWhenScanned(name string, fx flatte.Effects[State]) {
	if !s.scanned() {
		s.openOnScan = append(s.openOnScan, name)
		return
	}
	s.reveal(name)
	s.openTab(name, true, fx)
}

// canLeave reports whether the workspace can be left now without losing
// unsaved edits: there are none, or they are kept to come back (as
// requestSwitch decides, without asking).
func (s *State) canLeave() bool {
	if s.fileOp != nil || s.savingFiles() {
		return false
	}
	return len(s.unsavedHere()) == 0 || s.keepState()
}
