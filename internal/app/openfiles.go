package app

import (
	"context"
	"errors"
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
	s.opening = append(s.opening, p)
	if len(s.opening) == 1 {
		s.lookNextOpen(fx)
	}
}

// lookNextOpen looks at the first path waiting in s.opening off the loop
// (a network volume can take seconds), then opens it and looks at the
// next: one at a time, so they open in the order they came.
func (s *State) lookNextOpen(fx flatte.Effects[State]) {
	p := s.opening[0]
	home, _ := s.deps.homeDir()
	flatte.Go(fx, "open.system",
		func(context.Context) (openLook, error) { return lookOpen(p, home) },
		func(s *State, l openLook, err error) {
			s.opening = s.opening[1:]
			if err != nil {
				s.notice = err.Error()
			} else {
				s.openLooked(p, l, fx)
			}
			if len(s.opening) > 0 {
				s.lookNextOpen(fx)
			}
		})
}

// openLook is what opening a path from outside needs to know of the disk.
type openLook struct {
	dir     bool
	shared  *restore.Shared // a workspace file's, its first folder checked
	project string          // a file's project (projectOf)
	absent  bool            // there is no such file (lookAsked)
}

// lookOpen reads what opening p needs; its error says so for the notice
// line.
func lookOpen(p, home string) (openLook, error) {
	fi, err := os.Stat(p)
	if err != nil {
		return openLook{}, errors.New("Could not open " + filepath.Base(p) + ": " + err.Error())
	}
	if !fi.IsDir() && restore.IsWorkspaceFile(p) {
		sh, err := readWorkspaceFile(p, home)
		return openLook{shared: &sh}, err
	}
	if fi.IsDir() {
		return openLook{dir: true}, nil
	}
	return openLook{project: projectOf(p, home)}, nil
}

// openLooked opens p, as l found it, where routeOpen says.
func (s *State) openLooked(p string, l openLook, fx flatte.Effects[State]) {
	if l.shared != nil {
		s.openSharedWorkspace(p, *l.shared, fx)
		return
	}
	switch s.routeOpen(p, l.dir) {
	case routeFolder:
		s.requestSwitch(p, nil, fx)
	case routeWorkspace:
		s.openWhenScanned(nameIn(s.root, p), fx)
	case routeLight:
		s.openLight(p, fx)
	case routeProject:
		root := l.project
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
	if !isPage(name) {
		s.reveal(name)
	}
	s.openTab(name, true, fx)
}

// canLeave reports whether the workspace can be left now without losing
// unsaved edits or comments: there are none, or they are kept to come back (as
// requestSwitch decides, without asking).
func (s *State) canLeave() bool {
	if s.fileOp != nil || s.saveWait() != "" {
		return false
	}
	dirty, comments, _ := s.leftBehind()
	return len(dirty)+comments == 0
}
