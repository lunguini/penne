package app

import (
	"path/filepath"
	"strings"

	"github.com/lunguini/flatte"
)

// The window is about one project at a time: the title, the branch, and
// where new terminals, agents and change lists start. It is the repository
// (or, outside one, the tree's section) last chosen: a row in Files, or a
// file shown in the editor. With a single project in the tree, that.

// project is the project the window is about, an absolute folder.
func (s *State) project() string {
	if s.active != "" {
		return s.active
	}
	return s.rootAbs()
}

// projectOf is the project holding path, as the tree and tabs name it: ok
// is false for one in no folder of the tree.
func (s *State) projectOf(path string) (dir string, ok bool) {
	top, abs := "", s.rootAbs()
	if f := s.folderOf(path); f != nil {
		top, abs = f.path, f.path
	} else if filepath.IsAbs(path) {
		return "", false
	}
	if path == rootID {
		path = ""
	}
	for p := path; p != "" && p != top; p = parentPath(p) {
		if s.repos[p] {
			if filepath.IsAbs(p) {
				return p, true
			}
			return filepath.Join(abs, filepath.FromSlash(p)), true
		}
	}
	return abs, true
}

// isProjectRow reports the tree row that is the window's project itself.
func (s *State) isProjectRow(id string) bool {
	if !s.repos[id] && !s.isSection(id) {
		return false
	}
	dir, ok := s.projectOf(id)
	return ok && dir == s.project()
}

// followProject makes the project just chosen the window's: a tree row or a
// shown file that changed since the last look.
func (s *State) followProject(fx flatte.Effects[State]) {
	if cursor := s.tree.CursorID(); cursor != s.seenCursor {
		s.seenCursor = cursor
		s.setProject(strings.TrimSuffix(cursor, placeholderSuffix))
	}
	path := s.file.path
	if key, ok := diffOf(path); ok {
		path, _ = splitDiffKey(key)
	}
	if path != s.seenFile {
		s.seenFile = path
		if path != "" && !isPage(path) {
			s.setProject(path)
		}
	}
	if s.active != "" { // its folder may have left the tree
		if _, in := within(s.rootAbs(), s.active); !in && s.folderOf(s.active) == nil {
			s.active = ""
		}
	}
	if s.branches.workspace != "" && s.branches.workspace != s.project() && !s.branchesHeld() {
		s.loadBranches(fx)
	}
}

func (s *State) setProject(path string) {
	if dir, ok := s.projectOf(path); ok {
		s.active = dir
	}
}

// branchesHeld reports a branch popover, question or command that is about
// the repository it began in: the window turns to another after it.
func (s *State) branchesHeld() bool {
	b := &s.branches
	return b.open || b.busy != nil || b.confirming != nil || b.saving || b.pending != nil || s.branchWriteActive
}
