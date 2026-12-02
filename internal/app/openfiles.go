package app

import (
	"context"
	"os"
	"path/filepath"

	"github.com/lunguini/flatte"
)

// openFiles opens what the system asked Penne to open: files double-clicked
// in Finder, dropped on the Dock icon or given to `open -a Penne`, at
// launch or while it runs. Each opens as `penne <path>` would (openSystem).
func (s *State) openFiles(paths []string, fx flatte.Effects[State]) {
	for _, p := range paths {
		s.openSystem(p, fx)
	}
}

// openSystem opens one path the system handed over. A folder becomes the
// workspace (asking about unsaved changes first, as Open Folder does). A
// file in the workspace opens as a tab, once the scan and the restored
// tabs are in place. A file elsewhere opens in its project (projectOf),
// unless leaving this workspace would lose unsaved edits: then it opens
// on its own beside this workspace, without a question.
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
	if fi.IsDir() {
		if s.noFolder || realPath(p) != realPath(s.rootAbs()) {
			s.requestSwitch(p, "", fx)
		}
		return
	}
	if !s.noFolder {
		if name := nameIn(s.root, p); !filepath.IsAbs(name) {
			s.openWhenScanned(name, fx)
			return
		}
	}
	root := projectOf(p)
	if s.noFolder || s.canLeave() {
		rel, _ := within(root, p)
		if rel == "" { // a path within root by its real path only
			rel = nameIn(root, p)
		}
		s.switchWorkspace(root, rel, fx)
		return
	}
	s.openTab(nameIn(s.root, p), true, fx)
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
	return len(s.dirtyFiles()) == 0 || s.keepState()
}

// askForFolder shows Open Folder for a launch with none to reopen, after
// the launch's first events: a file the system asked Penne to open with
// the launch (openFiles) opens its project instead.
func (s *State) askForFolder(fx flatte.Effects[State]) {
	flatte.Go(fx, "launch.askFolder",
		func(context.Context) (struct{}, error) { return struct{}{}, nil },
		func(s *State, _ struct{}, _ error) {
			if s.noFolder {
				s.openDialog(true, fx)
			}
		})
}
