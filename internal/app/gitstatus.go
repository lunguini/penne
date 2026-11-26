package app

import (
	"context"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/lunguini/flatte"
	"github.com/lunguini/flatte/flatui/layout"
	"github.com/lunguini/penne/internal/vcs"
)

// gitStatusEvery is how often the tree's git colors are read again: a
// change made outside Penne shows within it.
const gitStatusEvery = 3 * time.Second

// readStatuses reads a working tree's statuses; tests stub it.
var readStatuses = vcs.Statuses

// watchGitStatus colors the tree by git status now and every few seconds.
func (s *State) watchGitStatus(fx flatte.Effects[State]) {
	s.loadGitStatus(fx)
	_ = flatte.Every(fx, "git.status.watch", gitStatusEvery, func(s *State, _ time.Time) { s.loadGitStatus(fx) })
}

// statusDirs are the folders whose working trees the tree shows: the
// workspace, each added folder and each repository inside them.
func (s *State) statusDirs() []string {
	root := s.rootAbs()
	dirs := []string{root}
	for _, f := range s.folders {
		dirs = append(dirs, f.path)
	}
	for id := range s.repos {
		if filepath.IsAbs(id) {
			dirs = append(dirs, id)
		} else {
			dirs = append(dirs, filepath.Join(root, filepath.FromSlash(id)))
		}
	}
	return dirs
}

// loadGitStatus reads, off the loop, each working tree's changed files and
// keeps their states by tree ID, folders taking the strongest inside.
func (s *State) loadGitStatus(fx flatte.Effects[State]) {
	root, dirs := s.root, s.statusDirs()
	flatte.Latest(fx, "git.status",
		func(ctx context.Context) (map[string]vcs.FileState, error) {
			out, seen := map[string]vcs.FileState{}, map[string]bool{}
			for _, dir := range dirs {
				top, files, err := readStatuses(ctx, dir)
				if err != nil || seen[top] {
					continue // not in a repository, or read already
				}
				seen[top] = true
				for abs, st := range files {
					out[abs] = st
				}
			}
			return out, ctx.Err()
		},
		func(s *State, files map[string]vcs.FileState, err error) {
			if err != nil || s.root != root {
				return
			}
			s.gitStates = s.treeStates(files)
		})
}

// treeStates names files' states by tree ID and gives each folder above a
// changed file the strongest state in it.
func (s *State) treeStates(files map[string]vcs.FileState) map[string]vcs.FileState {
	out := map[string]vcs.FileState{}
	mark := func(id string, st vcs.FileState) {
		if st > out[id] {
			out[id] = st
		}
	}
	for abs, st := range files {
		id := nameIn(s.root, abs)
		mark(id, st)
		for p := parentID(id); p != ""; p = parentID(p) {
			if st == vcs.FileDeleted {
				mark(p, vcs.FileModified) // a folder that lost a file has changed
			} else {
				mark(p, st)
			}
			if f := s.folderOf(p); f != nil && f.path == p {
				break // an added folder's own row is its top
			}
		}
	}
	return out
}

// parentID is the tree ID of the folder holding id, "" above the top.
func parentID(id string) string {
	if filepath.IsAbs(id) {
		d := filepath.Dir(id)
		if d == id {
			return ""
		}
		return d
	}
	if id == rootID || !strings.Contains(id, "/") {
		if id == rootID {
			return ""
		}
		return rootID
	}
	return path.Dir(id)
}

// gitColor is the color of a tree row in its git state; ok is false for an
// unchanged one.
func gitColor(st vcs.FileState) (layout.TextColor, bool) {
	switch st {
	case vcs.FileConflicted, vcs.FileDeleted:
		return layout.ColorDanger, true
	case vcs.FileModified:
		return layout.ColorWarning, true
	case vcs.FileAdded, vcs.FileUntracked:
		return layout.ColorSuccess, true
	}
	return layout.ColorDefault, false
}

// gitLetter is a changed file's letter after its name, as other editors
// show it.
func gitLetter(st vcs.FileState) string {
	switch st {
	case vcs.FileConflicted:
		return "!"
	case vcs.FileModified:
		return "M"
	case vcs.FileAdded:
		return "A"
	case vcs.FileUntracked:
		return "U"
	case vcs.FileDeleted:
		return "D"
	}
	return ""
}
